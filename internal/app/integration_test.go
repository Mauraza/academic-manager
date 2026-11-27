package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const testPassword = "test-only-passphrase"

func testStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to an isolated database whose name ends in _test")
	}
	ctx := context.Background()
	root, err := OpenStore(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.DB.Close)
	var database string
	if err := root.DB.QueryRow(ctx, "SELECT current_database()").Scan(&database); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(database, "_test") {
		t.Fatal("integration tests require a database whose name ends in _test")
	}
	schema := fmt.Sprintf("academic_test_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := root.DB.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := root.DB.Exec(ctx, "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	store := &Store{DB: db}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrations must be idempotent: %v", err)
	}
	return store
}

func createTestUser(t *testing.T, s *Store, name, role string) User {
	t.Helper()
	u, err := s.CreateUser(context.Background(), strings.ToLower(name)+"@example.test", name, testPassword, role)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func createTestTalk(t *testing.T, s *Store, proposer User, title string) int64 {
	t.Helper()
	id, err := s.SaveTalk(context.Background(), proposer, Talk{Title: title, Abstract: "Research across disciplines.", Speaker: "Guest Speaker"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func futureWeekday(zone *time.Location) time.Time {
	now := time.Now().In(zone)
	start := time.Date(now.Year(), now.Month(), now.Day()+1, 10, 0, 0, 0, zone)
	for start.Weekday() == time.Saturday || start.Weekday() == time.Sunday {
		start = start.AddDate(0, 0, 1)
	}
	return start
}

func TestTalkLifecycleAndAttendance(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	organizer := createTestUser(t, s, "Organizer", "organizer")
	owner := createTestUser(t, s, "Owner", "speaker")
	other := createTestUser(t, s, "Other", "speaker")
	id := createTestTalk(t, s, owner, "A test talk")
	if err := s.Transition(ctx, other, id, "withdrawn", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("another user withdrew a proposal: %v", err)
	}
	if err := s.Transition(ctx, owner, id, "approved", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("speaker approved a proposal: %v", err)
	}
	start := futureWeekday(time.UTC)
	end := start.Add(time.Hour)
	if err := s.Schedule(ctx, organizer, id, start, end, "Hall A", time.UTC); !errors.Is(err, ErrConflict) {
		t.Fatalf("scheduled before approval: %v", err)
	}
	if err := s.RSVP(ctx, owner.ID, id, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("RSVP to pending proposal: %v", err)
	}
	if err := s.Transition(ctx, organizer, id, "approved", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Schedule(ctx, organizer, id, start, start, "Hall A", time.UTC); err == nil {
		t.Fatal("invalid end time accepted")
	}
	if err := s.Schedule(ctx, organizer, id, start, end, "Hall A", time.UTC); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Go(func() { errs <- s.RSVP(ctx, owner.ID, id, true) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	talk, err := s.Talk(ctx, id, owner.ID)
	if err != nil || talk.Count != 1 || !talk.Going {
		t.Fatalf("duplicate/concurrent RSVP: %+v, %v", talk, err)
	}
	if err := s.Schedule(ctx, organizer, id, start.Add(time.Hour), end.Add(time.Hour), "Hall B", time.UTC); err != nil {
		t.Fatal(err)
	}
	talk, err = s.Talk(ctx, id, owner.ID)
	if err != nil || talk.Count != 1 || talk.Location != "Hall B" {
		t.Fatalf("rescheduling lost attendance: %+v, %v", talk, err)
	}
	if err := s.Transition(ctx, organizer, id, "canceled", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.RSVP(ctx, other.ID, id, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("canceled talk accepted RSVP: %v", err)
	}
	talk, err = s.Talk(ctx, id, owner.ID)
	if err != nil || talk.Count != 1 {
		t.Fatalf("cancellation lost RSVPs: %+v, %v", talk, err)
	}
	for i := 0; i < 2; i++ {
		if err := s.RSVP(ctx, owner.ID, id, false); err != nil {
			t.Fatal(err)
		}
	}
	talk, err = s.Talk(ctx, id, owner.ID)
	if err != nil || talk.Count != 0 {
		t.Fatalf("withdrawal did not persist: %+v, %v", talk, err)
	}
	rejected := createTestTalk(t, s, owner, "Rejected talk")
	if err := s.Transition(ctx, organizer, rejected, "rejected", ""); err == nil {
		t.Fatal("empty rejection reason accepted")
	}
	if err := s.Transition(ctx, organizer, rejected, "rejected", "Outside the series scope."); err != nil {
		t.Fatal(err)
	}
	if err := s.Transition(ctx, organizer, rejected, "approved", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("reopened rejected proposal: %v", err)
	}
	withdrawn := createTestTalk(t, s, owner, "Withdrawn talk")
	if err := s.Transition(ctx, owner, withdrawn, "withdrawn", ""); err != nil {
		t.Fatal(err)
	}
	past := createTestTalk(t, s, owner, "Past talk")
	if _, err := s.DB.Exec(ctx, "UPDATE talks SET status='scheduled',starts_at=now()-interval '2 hours',ends_at=now()-interval '1 hour',location='Hall A' WHERE id=$1", past); err != nil {
		t.Fatal(err)
	}
	if err := s.RSVP(ctx, owner.ID, past, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("past talk accepted RSVP: %v", err)
	}
	if _, err := s.DB.Exec(ctx, "UPDATE talks SET ends_at=now() WHERE id=$1", withdrawn); err == nil {
		t.Fatal("database accepted a partially specified schedule")
	}
}

func TestRSVPCancellationRace(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	organizer := createTestUser(t, s, "Organizer", "organizer")
	attendee := createTestUser(t, s, "Speaker", "speaker")
	for i := 0; i < 6; i++ {
		id := createTestTalk(t, s, attendee, fmt.Sprintf("Race %d", i))
		if err := s.Transition(ctx, organizer, id, "approved", ""); err != nil {
			t.Fatal(err)
		}
		start := futureWeekday(time.UTC)
		if err := s.Schedule(ctx, organizer, id, start, start.Add(time.Hour), "Hall", time.UTC); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		join := make(chan error, 1)
		cancel := make(chan error, 1)
		wg.Go(func() { join <- s.RSVP(ctx, attendee.ID, id, true) })
		wg.Go(func() { cancel <- s.Transition(ctx, organizer, id, "canceled", "") })
		wg.Wait()
		if err := <-cancel; err != nil {
			t.Fatal(err)
		}
		if err := <-join; err != nil && !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
		talk, err := s.Talk(ctx, id, attendee.ID)
		if err != nil || talk.Status != "canceled" || talk.Count > 1 {
			t.Fatalf("inconsistent race result: %+v, %v", talk, err)
		}
		if err := s.RSVP(ctx, attendee.ID, id, true); !errors.Is(err, ErrConflict) {
			t.Fatalf("post-cancellation join succeeded: %v", err)
		}
	}
}

type testClient struct {
	t      *testing.T
	client *http.Client
	base   string
}

func newTestClient(t *testing.T, base string) testClient {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return testClient{t: t, base: base, client: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c testClient) request(method, path string, values url.Values, expected int) string {
	c.t.Helper()
	var body io.Reader
	if values != nil {
		body = strings.NewReader(values.Encode())
	}
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		c.t.Fatal(err)
	}
	if values != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	content, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	if resp.StatusCode != expected {
		c.t.Fatalf("%s %s: status %d, want %d: %s", method, path, resp.StatusCode, expected, content)
	}
	return string(content)
}

func (c testClient) post(path string, values url.Values, expected int) string {
	c.t.Helper()
	base, err := url.Parse(c.base)
	if err != nil {
		c.t.Fatal(err)
	}
	for _, cookie := range c.client.Jar.Cookies(base) {
		if cookie.Name == "academic-csrf" {
			values.Set("csrf", cookie.Value)
		}
	}
	return c.request(http.MethodPost, path, values, expected)
}

func (c testClient) login(email string) {
	c.t.Helper()
	c.request("GET", "/login", nil, http.StatusOK)
	c.post("/login", url.Values{"email": {email}, "password": {testPassword}}, http.StatusSeeOther)
}

func TestHTTPWorkflowPrivacyAndSessions(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	organizer := createTestUser(t, s, "Organizer", "organizer")
	attendee := createTestUser(t, s, "PrivateSpeaker", "speaker")
	loc, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatal(err)
	}
	id := createTestTalk(t, s, attendee, "<script>Campus ideas</script>")
	if err := s.Transition(ctx, organizer, id, "approved", ""); err != nil {
		t.Fatal(err)
	}
	start := futureWeekday(loc)
	end := start.Add(time.Hour)
	if err := s.Schedule(ctx, organizer, id, start, end, "Hall A", loc); err != nil {
		t.Fatal(err)
	}
	config := Config{Location: loc, Secret: []byte("a-test-only-secret-at-least-32-bytes")}
	application, err := New(config, s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(application.Handler())
	defer server.Close()
	public := newTestClient(t, server.URL)
	student := newTestClient(t, server.URL)
	admin := newTestClient(t, server.URL)
	public.request("GET", "/", nil, 200)
	public.request("GET", "/proposals", nil, 404)
	public.request("GET", "/my-attendance", nil, 404)
	public.request("GET", "/?month=bad", nil, 400)
	public.request("POST", "/options", url.Values{"title": {"no csrf"}}, 403)
	public.post("/proposals", url.Values{"title": {"anonymous"}}, 404)
	student.login(attendee.Email)
	admin.login(organizer.Email)
	student.request("GET", "/my-attendance", nil, 404)
	body := student.request("GET", "/options", nil, 200)
	if strings.Contains(body, "My attendance") || strings.Contains(body, "/my-attendance") {
		t.Fatal("removed attendance page remains in navigation")
	}
	student.request("GET", "/organizer/accounts", nil, 403)
	admin.post("/organizer/accounts", url.Values{"email": {"new@example.test"}, "name": {"New account"}, "password": {testPassword}, "role": {"speaker"}}, 303)
	admin.post("/organizer/accounts", url.Values{"email": {"new@example.test"}, "name": {"Duplicate"}, "password": {testPassword}, "role": {"speaker"}}, 400)
	admin.post("/organizer/accounts", url.Values{"email": {"student@example.test"}, "name": {"Student"}, "password": {testPassword}, "role": {"attendee"}}, 400)
	path := fmt.Sprintf("/talks/%d", id)
	public.request("GET", path, nil, 200)
	body = student.request("GET", path, nil, 200)
	if strings.Contains(body, "<script>Campus ideas</script>") || !strings.Contains(body, "&lt;script&gt;Campus ideas&lt;/script&gt;") {
		t.Fatal("talk title was not HTML-escaped")
	}
	student.post(path+"/status", url.Values{"status": {"approved"}}, 403)
	for _, status := range []string{"approved", "rejected", "withdrawn"} {
		admin.post(path+"/status", url.Values{"status": {status}}, 400)
	}
	student.post(path+"/edit", url.Values{"title": {"Changed"}, "abstract": {"Abstract"}, "speaker": {"Guest"}}, 403)
	admin.post(path+"/schedule", url.Values{"start": {"2027-03-28T02:30"}, "end": {"2027-03-28T04:00"}, "location": {"Hall"}}, 400)
	saturday := start
	for saturday.Weekday() != time.Saturday {
		saturday = saturday.AddDate(0, 0, 1)
	}
	for _, interval := range [][2]time.Time{
		{saturday, saturday.Add(time.Hour)},
		{saturday.AddDate(0, 0, 1), saturday.AddDate(0, 0, 1).Add(time.Hour)},
		{saturday.AddDate(0, 0, -1), saturday.AddDate(0, 0, 2)},
	} {
		body := admin.post(path+"/schedule", url.Values{"start": {interval[0].Format("2006-01-02T15:04")},
			"end": {interval[1].Format("2006-01-02T15:04")}, "location": {"Hall A"}}, 400)
		if !strings.Contains(body, "Saturdays and Sundays are unavailable") {
			t.Fatal("weekend rejection lacks visible field feedback")
		}
	}
	talk, err := s.Talk(ctx, id, organizer.ID)
	if err != nil || talk.Status != "scheduled" || talk.Start == nil || !talk.Start.Equal(start) {
		t.Fatalf("rejected weekend rescheduling changed the talk: %+v, %v", talk, err)
	}
	admin.post(path+"/schedule", url.Values{"start": {start.Format("2006-01-02T15:04")}, "end": {end.Format("2006-01-02T15:04")}, "location": {"Hall A"}}, 303)
	admin.post(path+"/schedule", url.Values{"start": {saturday.Format("2006-01-02T15:04")},
		"end": {saturday.Add(time.Hour).Format("2006-01-02T15:04")}, "location": {"Weekend hall"}}, 400)
	talk, err = s.Talk(ctx, id, organizer.ID)
	if err != nil || !talk.Start.Equal(start) || talk.Location != "Hall A" {
		t.Fatalf("rejected rescheduling changed the existing schedule: %+v, %v", talk, err)
	}
	public.post(path+"/rsvp", url.Values{"action": {"join"}}, 401)
	student.post(path+"/rsvp", url.Values{"action": {"join"}}, 303)
	student.post(path+"/rsvp", url.Values{"action": {"join"}}, 303)
	for _, page := range []string{path, "/talks", "/?month=" + start.Format("2006-01")} {
		body := public.request("GET", page, nil, 200)
		if strings.Contains(body, attendee.Name) || strings.Contains(body, attendee.Email) {
			t.Fatalf("public page %s leaked attendee identity", page)
		}
	}
	body = public.request("GET", path, nil, 200)
	if !strings.Contains(body, start.Format("15:04")) || !strings.Contains(body, "<strong>1</strong>") {
		t.Fatal("public time/count missing")
	}
	student.request("GET", fmt.Sprintf("/organizer/talks/%d/attendees", id), nil, 403)
	body = admin.request("GET", fmt.Sprintf("/organizer/talks/%d/attendees", id), nil, 200)
	if !strings.Contains(body, attendee.Name) || !strings.Contains(body, attendee.Email) {
		t.Fatal("organizer cannot see attendee list")
	}
	req, err := http.NewRequest("GET", server.URL+"/?month="+start.Format("2006-01"), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("HX-Request", "true")
	resp, err := public.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	partial, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || strings.Contains(string(partial), "<html") || !strings.Contains(string(partial), "calendar-grid") {
		t.Fatalf("invalid HTMX fragment: %v", err)
	}
	server.Close()
	restarted := httptest.NewServer(application.Handler())
	defer restarted.Close()
	public = newTestClient(t, restarted.URL)
	student = newTestClient(t, restarted.URL)
	admin = newTestClient(t, restarted.URL)
	student.login(attendee.Email)
	admin.login(organizer.Email)
	body = public.request("GET", path, nil, 200)
	if !strings.Contains(body, "<strong>1</strong>") {
		t.Fatal("attendance did not persist across server restart")
	}
	admin.post(path+"/edit", url.Values{"title": {"A full-length Unicode abstract"},
		"abstract": {strings.Repeat("\u754c", 10000)}, "speaker": {"Guest"}}, 303)
	admin.post(path+"/status", url.Values{"status": {"canceled"}}, 303)
	student.post(path+"/rsvp", url.Values{"action": {"join"}}, 409)
	body = public.request("GET", "/?month="+start.Format("2006-01"), nil, 200)
	if !strings.Contains(body, "Canceled") {
		t.Fatal("canceled talk disappeared from calendar")
	}
	student.post(path+"/rsvp", url.Values{"action": {"withdraw"}}, 303)
	if err := s.ResetPassword(ctx, attendee.Email, "replacement-test-passphrase"); err != nil {
		t.Fatal(err)
	}
	student.request("GET", "/options", nil, 303)
	admin.post("/logout", url.Values{}, 303)
	admin.request("GET", "/organizer/accounts", nil, 303)
}

func TestLoginRateLimiting(t *testing.T) {
	s := testStore(t)
	user := createTestUser(t, s, "Limited", "speaker")
	other := createTestUser(t, s, "OtherLimited", "speaker")
	config := Config{Location: time.UTC, Secret: []byte("a-test-only-secret-at-least-32-bytes")}
	application, err := New(config, s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(application.Handler())
	defer server.Close()

	blocked := func(c testClient, email string) {
		t.Helper()
		base, err := url.Parse(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		values := url.Values{"email": {email}, "password": {testPassword}}
		for _, cookie := range c.client.Jar.Cookies(base) {
			if cookie.Name == "academic-csrf" {
				values.Set("csrf", cookie.Value)
			}
		}
		req, err := http.NewRequest(http.MethodPost, server.URL+"/login", strings.NewReader(values.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := c.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("status %d, want 429: %s", resp.StatusCode, body)
		}
		if resp.Header.Get("Retry-After") != "900" {
			t.Fatalf("missing Retry-After header: %q", resp.Header.Get("Retry-After"))
		}
		if !strings.Contains(string(body), "Too many sign-in attempts") {
			t.Fatalf("unexpected body: %s", body)
		}
	}

	client := newTestClient(t, server.URL)
	client.request("GET", "/login", nil, http.StatusOK)
	// Attempt 1: the limiter must not block a legitimate first login.
	client.post("/login", url.Values{"email": {user.Email}, "password": {testPassword}}, http.StatusSeeOther)
	// Attempts 2-10: wrong-password logins still consume the same per-IP budget.
	for i := 0; i < 9; i++ {
		client.post("/login", url.Values{"email": {user.Email}, "password": {"wrong-password"}}, http.StatusUnauthorized)
	}
	// Attempt 11 is blocked even with the correct password: the limiter runs before credential checks.
	blocked(client, user.Email)
	client.request("GET", "/login", nil, http.StatusOK)

	// The limiter keys on IP, not account: an unrelated account sharing the same
	// process/IP is blocked by the first client's exhausted budget.
	shared := newTestClient(t, server.URL)
	shared.request("GET", "/login", nil, http.StatusOK)
	blocked(shared, other.Email)
}

func TestDatabaseUnavailableResponses(t *testing.T) {
	s := testStore(t)
	application, err := New(Config{Location: time.UTC, Secret: []byte("a-test-only-secret-at-least-32-bytes")},
		s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(application.Handler())
	defer server.Close()
	client := newTestClient(t, server.URL)
	client.request("GET", "/healthz", nil, http.StatusOK)
	s.DB.Close()
	client.request("GET", "/healthz", nil, http.StatusServiceUnavailable)
	client.request("GET", "/", nil, http.StatusInternalServerError)
}

func TestSpeakerMigrationPreservesAccountAndRSVP(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	speaker := createTestUser(t, s, "Speaker", "speaker")
	organizer := createTestUser(t, s, "Organizer", "organizer")
	id := createTestTalk(t, s, speaker, "Migrated proposal")
	if err := s.Transition(ctx, organizer, id, "approved", ""); err != nil {
		t.Fatal(err)
	}
	start := futureWeekday(time.UTC)
	if err := s.Schedule(ctx, organizer, id, start, start.Add(time.Hour), "Hall", time.UTC); err != nil {
		t.Fatal(err)
	}
	if err := s.RSVP(ctx, speaker.ID, id, true); err != nil {
		t.Fatal(err)
	}
	const session = "test-only-migration-session"
	if _, err := s.DB.Exec(ctx, "INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')",
		tokenHash(session), speaker.ID); err != nil {
		t.Fatal(err)
	}
	var originalHash string
	if err := s.DB.QueryRow(ctx, "SELECT password_hash FROM users WHERE id=$1", speaker.ID).Scan(&originalHash); err != nil {
		t.Fatal(err)
	}

	// Reconstruct the pre-migration role constraint and data inside this isolated test schema.
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `ALTER TABLE users DROP CONSTRAINT users_role_check;
		UPDATE users SET role='attendee' WHERE role='speaker';
		ALTER TABLE users ADD CONSTRAINT users_role_check CHECK (role IN ('attendee','organizer'));
		DELETE FROM schema_migrations WHERE version='002_speaker_accounts.sql';`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var role, hash string
	if err := s.DB.QueryRow(ctx, "SELECT role,password_hash FROM users WHERE id=$1", speaker.ID).Scan(&role, &hash); err != nil {
		t.Fatal(err)
	}
	if role != "speaker" || hash != originalHash {
		t.Fatal("migration did not preserve the account credentials and convert its role")
	}
	talk, err := s.Talk(ctx, id, speaker.ID)
	if err != nil || talk.ProposerID != speaker.ID || !talk.Going || talk.Count != 1 || talk.Status != "scheduled" {
		t.Fatalf("migration changed the proposal or RSVP: %+v, %v", talk, err)
	}
	application, err := New(Config{Location: time.UTC, Secret: []byte("test-only-migration-secret-at-least-32-bytes")},
		s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(application.Handler())
	defer server.Close()
	client := newTestClient(t, server.URL)
	base, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client.client.Jar.SetCookies(base, []*http.Cookie{{Name: "academic-session", Value: session}})
	client.request("GET", "/options", nil, http.StatusOK)
	client.login(speaker.Email)
	client.request("GET", "/options", nil, http.StatusOK)
}

func TestTalkOptionsAndRemovedTopicRequests(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	speaker := createTestUser(t, s, "Speaker", "speaker")
	other := createTestUser(t, s, "Other", "speaker")
	organizer := createTestUser(t, s, "Organizer", "organizer")
	application, err := New(Config{Location: time.UTC, Secret: []byte("test-only-options-secret-at-least-32-bytes")},
		s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(application.Handler())
	defer server.Close()
	public := newTestClient(t, server.URL)
	owner := newTestClient(t, server.URL)
	another := newTestClient(t, server.URL)
	admin := newTestClient(t, server.URL)
	public.request("GET", "/login", nil, 200)
	public.request("GET", "/options", nil, 303)
	public.post("/options", url.Values{"title": {"Anonymous"}, "description": {"Not allowed"}}, 401)
	owner.login(speaker.Email)
	another.login(other.Email)
	admin.login(organizer.Email)
	owner.post("/options", url.Values{"title": {"Research"}, "description": {" "}}, 400)
	owner.post("/options", url.Values{"title": {"<script>Research</script>"}, "description": {"Talks across disciplines."}}, 303)
	options, err := s.Options(ctx)
	if err != nil || len(options) != 1 || options[0].OwnerID != speaker.ID {
		t.Fatalf("option did not persist with its owner: %+v, %v", options, err)
	}
	id := options[0].ID
	edit := fmt.Sprintf("/options/%d/edit", id)
	body := owner.request("GET", "/options", nil, 200)
	if !strings.Contains(body, "&lt;script&gt;Research&lt;/script&gt;") || strings.Contains(body, "<script>Research</script>") {
		t.Fatal("option title is not safely escaped")
	}
	if !strings.Contains(body, "Talks across disciplines.") {
		t.Fatal("options page lacks descriptions")
	}
	if strings.Contains(body, "/proposals") || strings.Contains(body, "Request another topic") {
		t.Fatal("removed topic-request controls remain")
	}
	another.request("GET", edit, nil, 403)
	another.post(edit, url.Values{"title": {"Unauthorized"}, "description": {"Changed"}}, 403)
	owner.post(edit, url.Values{"title": {"Research"}, "description": {"Updated by speaker."}}, 303)
	admin.post(edit, url.Values{"title": {"Research"}, "description": {"Updated by organizer."}}, 303)
	option, err := s.Option(ctx, id)
	if err != nil || option.Description != "Updated by organizer." || option.OwnerID != speaker.ID {
		t.Fatalf("editing changed ownership or failed to persist: %+v, %v", option, err)
	}
	admin.post("/options", url.Values{"title": {"Organizer topic"}, "description": {"Another informational option."}}, 303)
	owner.request("GET", "/options/999999/edit", nil, 404)
	owner.request("GET", "/options/invalid/edit", nil, 400)
	var count int
	if err := s.DB.QueryRow(ctx, "SELECT count(*) FROM talks").Scan(&count); err != nil || count != 0 {
		t.Fatalf("informational options created scheduled talks or review requests: %d, %v", count, err)
	}
	body = public.request("GET", "/talks", nil, 200)
	if strings.Contains(body, "Organizer topic") {
		t.Fatal("informational option appeared as a scheduled public talk")
	}
	for _, client := range []testClient{public, owner, admin} {
		client.request("GET", "/proposals", nil, 404)
		client.request("GET", "/proposals/new", nil, 404)
		client.post("/proposals", url.Values{"title": {"A different topic"}, "abstract": {"Description"}, "speaker": {speaker.Name}}, 404)
	}
	for _, status := range []string{"pending", "approved", "rejected", "withdrawn"} {
		legacy := createTestTalk(t, s, speaker, "Historical topic request")
		if status != "pending" {
			actor := organizer
			if status == "withdrawn" {
				actor = speaker
			}
			if err := s.Transition(ctx, actor, legacy, status, "Historical reason"); err != nil {
				t.Fatal(err)
			}
		}
		before, err := s.Talk(ctx, legacy, speaker.ID)
		if err != nil {
			t.Fatal(err)
		}
		path := fmt.Sprintf("/talks/%d", legacy)
		for _, client := range []testClient{public, owner, admin} {
			client.request("GET", path, nil, 404)
		}
		for _, client := range []testClient{owner, admin} {
			client.request("GET", path+"/edit", nil, 404)
			client.post(path+"/edit", url.Values{"title": {"Changed"}, "abstract": {"Description"}, "speaker": {speaker.Name}}, 404)
			client.post(path+"/rsvp", url.Values{"action": {"join"}}, 404)
			client.post(path+"/rsvp", url.Values{"action": {"withdraw"}}, 404)
		}
		for _, action := range []string{"approved", "rejected", "withdrawn"} {
			admin.post(path+"/status", url.Values{"status": {action}}, 404)
		}
		admin.request("GET", fmt.Sprintf("/organizer/talks/%d/attendees", legacy), nil, 404)
		start := futureWeekday(time.UTC)
		admin.post(path+"/schedule", url.Values{"start": {start.Format("2006-01-02T15:04")},
			"end": {start.Add(time.Hour).Format("2006-01-02T15:04")}, "location": {"Hall"}}, 404)
		after, err := s.Talk(ctx, legacy, speaker.ID)
		if err != nil || after != before {
			t.Fatalf("historical request data was changed: before %+v, after %+v, error %v", before, after, err)
		}
	}
}
