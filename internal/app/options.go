package app

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

var ErrOptionNotFound = errors.New("talk option not found")

type TalkOption struct {
	ID          int64
	Title       string
	Description string
	OwnerID     int64
}

func validateOption(o TalkOption) error {
	fields := map[string]string{}
	if strings.TrimSpace(o.Title) == "" || utf8.RuneCountInString(o.Title) > 200 {
		fields["title"] = "Required; maximum 200 characters."
	}
	if strings.TrimSpace(o.Description) == "" || utf8.RuneCountInString(o.Description) > 10000 {
		fields["description"] = "Required; maximum 10000 characters."
	}
	if len(fields) > 0 {
		return &ValidationError{Fields: fields}
	}
	return nil
}

func (s *Store) Options(ctx context.Context) ([]TalkOption, error) {
	rows, err := s.DB.Query(ctx, "SELECT id,title,description,owner_id FROM talk_options ORDER BY created_at DESC,id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var options []TalkOption
	for rows.Next() {
		var o TalkOption
		if err := rows.Scan(&o.ID, &o.Title, &o.Description, &o.OwnerID); err != nil {
			return nil, err
		}
		options = append(options, o)
	}
	return options, rows.Err()
}

func (s *Store) Option(ctx context.Context, id int64) (TalkOption, error) {
	var o TalkOption
	err := s.DB.QueryRow(ctx, "SELECT id,title,description,owner_id FROM talk_options WHERE id=$1", id).
		Scan(&o.ID, &o.Title, &o.Description, &o.OwnerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, ErrOptionNotFound
	}
	return o, err
}

func (s *Store) SaveOption(ctx context.Context, user User, o TalkOption) (int64, error) {
	if user.Role != "speaker" && user.Role != "organizer" {
		return 0, ErrForbidden
	}
	if err := validateOption(o); err != nil {
		return 0, err
	}
	if o.ID == 0 {
		var id int64
		err := s.DB.QueryRow(ctx, "INSERT INTO talk_options(title,description,owner_id) VALUES($1,$2,$3) RETURNING id",
			o.Title, o.Description, user.ID).Scan(&id)
		return id, err
	}
	existing, err := s.Option(ctx, o.ID)
	if err != nil {
		return 0, err
	}
	if existing.OwnerID != user.ID && user.Role != "organizer" {
		return 0, ErrForbidden
	}
	result, err := s.DB.Exec(ctx, "UPDATE talk_options SET title=$2,description=$3,updated_at=now() WHERE id=$1",
		o.ID, o.Title, o.Description)
	if err != nil {
		return 0, err
	}
	if result.RowsAffected() == 0 {
		return 0, ErrOptionNotFound
	}
	return o.ID, nil
}

func (a *App) options(w http.ResponseWriter, r *http.Request) {
	if a.requireUser(w, r) == nil {
		return
	}
	options, err := a.Store.Options(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, View{Page: "options", Title: "Talk options", Options: options})
}

func (a *App) editOption(w http.ResponseWriter, r *http.Request) {
	u := a.requireUser(w, r)
	if u == nil {
		return
	}
	var o TalkOption
	if r.PathValue("id") != "" {
		id, ok := a.id(w, r)
		if !ok {
			return
		}
		var err error
		o, err = a.Store.Option(r.Context(), id)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		if o.OwnerID != u.ID && u.Role != "organizer" {
			a.fail(w, r, ErrForbidden)
			return
		}
	}
	a.render(w, r, http.StatusOK, View{Page: "edit-option", Title: "Talk option", Option: o,
		Form: map[string]string{"title": o.Title, "description": o.Description}})
}

func (a *App) saveOption(w http.ResponseWriter, r *http.Request) {
	u := a.requireUser(w, r)
	if u == nil {
		return
	}
	o := TalkOption{Title: strings.TrimSpace(r.FormValue("title")), Description: strings.TrimSpace(r.FormValue("description"))}
	if r.PathValue("id") != "" {
		id, ok := a.id(w, r)
		if !ok {
			return
		}
		o.ID = id
	}
	_, err := a.Store.SaveOption(r.Context(), *u, o)
	var validation *ValidationError
	if errors.As(err, &validation) {
		a.render(w, r, http.StatusBadRequest, View{Page: "edit-option", Title: "Talk option", Option: o,
			Form: map[string]string{"title": o.Title, "description": o.Description}, Fields: validation.Fields, Error: err.Error()})
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/options", http.StatusSeeOther)
}
