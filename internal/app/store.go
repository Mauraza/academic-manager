package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Mauraza/academic-manager/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrForbidden = errors.New("you do not have permission to perform this action")
	ErrConflict  = errors.New("this action is no longer available; reload the page")
	ErrNotFound  = errors.New("talk not found")
)

type User struct {
	ID    int64
	Email string
	Name  string
	Role  string
}

type Talk struct {
	ID              int64
	Title           string
	Abstract        string
	Speaker         string
	Affiliation     string
	ProposerID      int64
	Proposer        string
	Status          string
	RejectionReason string
	Start           *time.Time
	End             *time.Time
	Location        string
	Count           int
	Going           bool
}

type Store struct {
	DB *pgxpool.Pool
}

func OpenStore(ctx context.Context, url string) (*Store, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database configuration: %w", err)
	}
	config.MaxConns = 10
	config.ConnConfig.ConnectTimeout = 5 * time.Second
	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := db.Ping(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	return &Store{DB: db}, nil
}

func (s *Store) Migrate(ctx context.Context) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(710462901)"); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations (version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())"); err != nil {
		return err
	}
	entries, err := migrations.Files.ReadDir(".")
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)", entry.Name()).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		sql, err := migrations.Files.ReadFile(entry.Name())
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			return fmt.Errorf("migration %s: %w", entry.Name(), err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations(version) VALUES($1)", entry.Name()); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

const talkColumns = `t.id,t.title,t.abstract,t.speaker,t.affiliation,t.proposer_id,u.name,t.status,
	t.rejection_reason,t.starts_at,t.ends_at,t.location,
	(SELECT count(*) FROM rsvps r WHERE r.talk_id=t.id),
	EXISTS(SELECT 1 FROM rsvps r WHERE r.talk_id=t.id AND r.user_id=$1)`

func scanTalk(row pgx.Row) (Talk, error) {
	var t Talk
	err := row.Scan(&t.ID, &t.Title, &t.Abstract, &t.Speaker, &t.Affiliation, &t.ProposerID, &t.Proposer,
		&t.Status, &t.RejectionReason, &t.Start, &t.End, &t.Location, &t.Count, &t.Going)
	return t, err
}

func (s *Store) Talk(ctx context.Context, id, userID int64) (Talk, error) {
	t, err := scanTalk(s.DB.QueryRow(ctx, "SELECT "+talkColumns+" FROM talks t JOIN users u ON u.id=t.proposer_id WHERE t.id=$2", userID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

func (s *Store) ListTalks(ctx context.Context, userID int64, start, end time.Time) ([]Talk, error) {
	where := "t.status IN ('scheduled','canceled') AND t.starts_at >= $2 AND t.starts_at < $3"
	args := []any{userID, start, end}
	rows, err := s.DB.Query(ctx, "SELECT "+talkColumns+" FROM talks t JOIN users u ON u.id=t.proposer_id WHERE "+where+" ORDER BY t.starts_at NULLS LAST,t.created_at DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var talks []Talk
	for rows.Next() {
		t, err := scanTalk(rows)
		if err != nil {
			return nil, err
		}
		talks = append(talks, t)
	}
	return talks, rows.Err()
}

func (s *Store) lockedTalk(ctx context.Context, tx pgx.Tx, id int64) (Talk, error) {
	var t Talk
	err := tx.QueryRow(ctx, "SELECT id,proposer_id,status,starts_at FROM talks WHERE id=$1 FOR UPDATE", id).Scan(&t.ID, &t.ProposerID, &t.Status, &t.Start)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

func (s *Store) Transition(ctx context.Context, user User, id int64, target, reason string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	t, err := s.lockedTalk(ctx, tx, id)
	if err != nil {
		return err
	}
	if target == "withdrawn" {
		if t.ProposerID != user.ID {
			return ErrForbidden
		}
	} else if user.Role != "organizer" {
		return ErrForbidden
	}
	valid := t.Status == "pending" && (target == "approved" || target == "rejected" || target == "withdrawn") ||
		t.Status == "scheduled" && target == "canceled"
	if !valid {
		return ErrConflict
	}
	if target == "rejected" && (strings.TrimSpace(reason) == "" || utf8.RuneCountInString(reason) > 2000) {
		return &ValidationError{Fields: map[string]string{"reason": "Rejection reason must contain 1-2000 characters."}}
	}
	if target != "rejected" {
		reason = ""
	}
	_, err = tx.Exec(ctx, "UPDATE talks SET status=$2,rejection_reason=$3,updated_at=now() WHERE id=$1", id, target, reason)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) SaveTalk(ctx context.Context, user User, talk Talk) (int64, error) {
	if err := ValidateTalk(talk); err != nil {
		return 0, err
	}
	if talk.ID == 0 {
		var id int64
		err := s.DB.QueryRow(ctx, "INSERT INTO talks(title,abstract,speaker,affiliation,proposer_id) VALUES($1,$2,$3,$4,$5) RETURNING id",
			talk.Title, talk.Abstract, talk.Speaker, talk.Affiliation, user.ID).Scan(&id)
		return id, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	existing, err := s.lockedTalk(ctx, tx, talk.ID)
	if err != nil {
		return 0, err
	}
	if err := CanEdit(user, existing); err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, "UPDATE talks SET title=$2,abstract=$3,speaker=$4,affiliation=$5,updated_at=now() WHERE id=$1",
		talk.ID, talk.Title, talk.Abstract, talk.Speaker, talk.Affiliation)
	if err != nil {
		return 0, err
	}
	return talk.ID, tx.Commit(ctx)
}

func CanEdit(user User, t Talk) error {
	if t.Status == "pending" && t.ProposerID == user.ID ||
		user.Role == "organizer" && (t.Status == "approved" || t.Status == "scheduled") {
		return nil
	}
	return ErrForbidden
}

func (s *Store) Schedule(ctx context.Context, user User, id int64, start, end time.Time, location string, zone *time.Location) error {
	if user.Role != "organizer" {
		return ErrForbidden
	}
	now := time.Now()
	if !start.After(now) || !end.After(start) || strings.TrimSpace(location) == "" || utf8.RuneCountInString(location) > 200 {
		fields := map[string]string{}
		if !start.After(now) {
			fields["start"] = "Choose a future start time."
		}
		if !end.After(start) {
			fields["end"] = "End time must be after the start time."
		}
		if strings.TrimSpace(location) == "" || utf8.RuneCountInString(location) > 200 {
			fields["location"] = "Location must contain 1-200 characters."
		}
		return &ValidationError{Fields: fields}
	}
	if err := validateWeekdays(start, end, zone); err != nil {
		return err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	t, err := s.lockedTalk(ctx, tx, id)
	if err != nil {
		return err
	}
	if t.Status != "approved" && t.Status != "scheduled" {
		return ErrConflict
	}
	_, err = tx.Exec(ctx, "UPDATE talks SET status='scheduled',starts_at=$2,ends_at=$3,location=$4,updated_at=now() WHERE id=$1", id, start, end, location)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) RSVP(ctx context.Context, userID, talkID int64, going bool) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	t, err := s.lockedTalk(ctx, tx, talkID)
	if err != nil {
		return err
	}
	if going {
		if t.Status != "scheduled" || t.Start == nil || !t.Start.After(time.Now()) {
			return ErrConflict
		}
		_, err = tx.Exec(ctx, "INSERT INTO rsvps(user_id,talk_id) VALUES($1,$2) ON CONFLICT DO NOTHING", userID, talkID)
	} else {
		_, err = tx.Exec(ctx, "DELETE FROM rsvps WHERE user_id=$1 AND talk_id=$2", userID, talkID)
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) Attendees(ctx context.Context, id int64) ([]User, error) {
	rows, err := s.DB.Query(ctx, "SELECT u.id,u.email,u.name,u.role FROM users u JOIN rsvps r ON r.user_id=u.id WHERE r.talk_id=$1 ORDER BY u.name,u.id", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var users []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.Role); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}
