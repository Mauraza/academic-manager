package app

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Mauraza/academic-manager/web"
	"golang.org/x/crypto/bcrypt"
)

type App struct {
	Config    Config
	Store     *Store
	Templates *template.Template
	Logger    *slog.Logger
	DummyHash string
	Limiter   loginLimiter
}

type Day struct {
	Number  int
	Date    string
	InMonth bool
	Today   bool
	Weekend bool
	Talks   []Talk
}

type View struct {
	Page       string
	Title      string
	User       *User
	CSRF       string
	Zone       string
	Error      string
	Fields     map[string]string
	Form       map[string]string
	Talk       Talk
	Talks      []Talk
	Option     TalkOption
	Options    []TalkOption
	Users      []User
	Days       []Day
	Month      string
	MonthLabel string
	Previous   string
	Next       string
	Status     string
	Editable   bool
	CanRSVP    bool
}

func New(c Config, store *Store, logger *slog.Logger) (*App, error) {
	funcs := template.FuncMap{
		"when": func(t *time.Time) string {
			if t == nil {
				return ""
			}
			return t.In(c.Location).Format("Mon, 2 Jan 2006 at 15:04 MST")
		},
		"clock": func(t *time.Time) string {
			if t == nil {
				return ""
			}
			return t.In(c.Location).Format("15:04")
		},
		"local": func(t *time.Time) string {
			if t == nil {
				return ""
			}
			return t.In(c.Location).Format("2006-01-02T15:04")
		},
	}
	templates, err := template.New("").Funcs(funcs).ParseFS(web.Files, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("non-account timing comparison"), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	return &App{Config: c, Store: store, Templates: templates, Logger: logger, DummyHash: string(hash),
		Limiter: loginLimiter{entries: map[string]attempt{}}}, nil
}

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", a.calendar)
	mux.HandleFunc("GET /talks", a.upcoming)
	mux.HandleFunc("GET /talks/{id}", a.detail)
	mux.HandleFunc("GET /options", a.options)
	mux.HandleFunc("GET /options/new", a.editOption)
	mux.HandleFunc("POST /options", a.saveOption)
	mux.HandleFunc("GET /options/{id}/edit", a.editOption)
	mux.HandleFunc("POST /options/{id}/edit", a.saveOption)
	mux.HandleFunc("GET /talks/{id}/edit", a.edit)
	mux.HandleFunc("POST /talks/{id}/edit", a.save)
	mux.HandleFunc("POST /talks/{id}/status", a.transition)
	mux.HandleFunc("POST /talks/{id}/schedule", a.schedule)
	mux.HandleFunc("POST /talks/{id}/rsvp", a.rsvp)
	mux.HandleFunc("GET /organizer/accounts", a.accounts)
	mux.HandleFunc("POST /organizer/accounts", a.accounts)
	mux.HandleFunc("GET /organizer/talks/{id}/attendees", a.attendees)
	mux.HandleFunc("GET /login", a.login)
	mux.HandleFunc("POST /login", a.login)
	mux.HandleFunc("POST /logout", a.logout)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := a.Store.DB.Ping(r.Context()); err != nil {
			a.Logger.Error("database health check failed", "error", err)
			http.Error(w, "Database unavailable.", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "ok")
	})
	assets, err := fs.Sub(web.Files, "static")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(assets))))
	return a.security(mux)
}

func userID(r *http.Request) int64 {
	if u := state(r).User; u != nil {
		return u.ID
	}
	return 0
}

func (a *App) render(w http.ResponseWriter, r *http.Request, status int, v View) {
	v.User, v.CSRF, v.Zone = state(r).User, state(r).CSRF, a.Config.Location.String()
	var output bytes.Buffer
	name := "layout"
	if v.Page == "calendar" {
		w.Header().Set("Vary", "HX-Request")
		if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-History-Restore-Request") != "true" {
			name = "calendar"
		}
	}
	if err := a.Templates.ExecuteTemplate(&output, name, v); err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if _, err := w.Write(output.Bytes()); err != nil {
		a.Logger.Error("write response failed", "error", err)
	}
}

func (a *App) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrOptionNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, ErrConflict):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		a.Logger.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		http.Error(w, "An unexpected error occurred. Please try again.", http.StatusInternalServerError)
	}
}

func (a *App) id(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		http.Error(w, "Invalid ID.", http.StatusBadRequest)
		return 0, false
	}
	return id, true
}

func (a *App) calendar(w http.ResponseWriter, r *http.Request) {
	now := time.Now().In(a.Config.Location)
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, a.Config.Location)
	if value := r.URL.Query().Get("month"); value != "" {
		var err error
		start, err = time.ParseInLocation("2006-01", value, a.Config.Location)
		if err != nil || start.Year() < 1900 || start.Year() > 9998 {
			http.Error(w, "Invalid month. Use YYYY-MM between 1900 and 9998.", http.StatusBadRequest)
			return
		}
	}
	weekday := (int(start.Weekday()) + 6) % 7
	gridStart := start.AddDate(0, 0, -weekday)
	gridEnd := gridStart.AddDate(0, 0, 42)
	talks, err := a.Store.ListTalks(r.Context(), userID(r), gridStart, gridEnd)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	byDate := map[string][]Talk{}
	for _, talk := range talks {
		date := talk.Start.In(a.Config.Location).Format("2006-01-02")
		byDate[date] = append(byDate[date], talk)
	}
	v := View{Page: "calendar", Title: "Talk calendar", Month: start.Format("2006-01"),
		MonthLabel: start.Format("January 2006"), Previous: start.AddDate(0, -1, 0).Format("2006-01"),
		Next: start.AddDate(0, 1, 0).Format("2006-01")}
	for i := 0; i < 42; i++ {
		date := gridStart.AddDate(0, 0, i)
		key := date.Format("2006-01-02")
		v.Days = append(v.Days, Day{Number: date.Day(), Date: key, InMonth: date.Month() == start.Month(),
			Today: key == now.Format("2006-01-02"), Weekend: date.Weekday() == time.Saturday || date.Weekday() == time.Sunday,
			Talks: byDate[key]})
	}
	a.render(w, r, http.StatusOK, v)
}

func (a *App) upcoming(w http.ResponseWriter, r *http.Request) {
	talks, err := a.Store.ListTalks(r.Context(), userID(r), time.Now(), time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, View{Page: "list", Title: "Upcoming talks", Talks: talks})
}

func (a *App) talkForView(w http.ResponseWriter, r *http.Request) (Talk, bool) {
	id, ok := a.id(w, r)
	if !ok {
		return Talk{}, false
	}
	t, err := a.Store.Talk(r.Context(), id, userID(r))
	if err != nil {
		a.fail(w, r, err)
		return Talk{}, false
	}
	if t.Status != "scheduled" && t.Status != "canceled" {
		a.fail(w, r, ErrNotFound)
		return Talk{}, false
	}
	return t, true
}

func (a *App) detailView(t Talk, u *User) View {
	v := View{Page: "detail", Title: t.Title, Talk: t}
	if u != nil {
		v.Editable = CanEdit(*u, t) == nil
		v.CanRSVP = t.Status == "scheduled" && t.Start != nil && t.Start.After(time.Now())
	}
	return v
}

func (a *App) detail(w http.ResponseWriter, r *http.Request) {
	t, ok := a.talkForView(w, r)
	if !ok {
		return
	}
	a.render(w, r, http.StatusOK, a.detailView(t, state(r).User))
}

func talkForm(t Talk) map[string]string {
	return map[string]string{"title": t.Title, "abstract": t.Abstract, "speaker": t.Speaker, "affiliation": t.Affiliation}
}

func (a *App) edit(w http.ResponseWriter, r *http.Request) {
	u := a.requireUser(w, r)
	if u == nil {
		return
	}
	t, ok := a.talkForView(w, r)
	if !ok {
		return
	}
	if err := CanEdit(*u, t); err != nil {
		a.fail(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, View{Page: "edit", Title: "Edit talk", Talk: t, Form: talkForm(t)})
}

func (a *App) save(w http.ResponseWriter, r *http.Request) {
	u := a.requireUser(w, r)
	if u == nil {
		return
	}
	existing, ok := a.talkForView(w, r)
	if !ok {
		return
	}
	t := Talk{ID: existing.ID, Title: strings.TrimSpace(r.FormValue("title")), Abstract: strings.TrimSpace(r.FormValue("abstract")),
		Speaker: strings.TrimSpace(r.FormValue("speaker")), Affiliation: strings.TrimSpace(r.FormValue("affiliation"))}
	id, err := a.Store.SaveTalk(r.Context(), *u, t)
	var validation *ValidationError
	if errors.As(err, &validation) {
		a.render(w, r, http.StatusBadRequest, View{Page: "edit", Title: "Edit talk", Talk: t,
			Form: talkForm(t), Error: err.Error(), Fields: validation.Fields})
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/talks/%d", id), http.StatusSeeOther)
}

func (a *App) transition(w http.ResponseWriter, r *http.Request) {
	u := a.requireOrganizer(w, r)
	if u == nil {
		return
	}
	t, ok := a.talkForView(w, r)
	if !ok {
		return
	}
	if r.FormValue("status") != "canceled" {
		http.Error(w, "Only cancellation is supported.", http.StatusBadRequest)
		return
	}
	err := a.Store.Transition(r.Context(), *u, t.ID, "canceled", "")
	a.actionResult(w, r, t.ID, err)
}

func (a *App) actionResult(w http.ResponseWriter, r *http.Request, id int64, err error) {
	var validation *ValidationError
	if errors.As(err, &validation) {
		t, loadErr := a.Store.Talk(r.Context(), id, userID(r))
		if loadErr != nil {
			a.fail(w, r, loadErr)
			return
		}
		v := a.detailView(t, state(r).User)
		v.Error, v.Fields = err.Error(), validation.Fields
		v.Form = map[string]string{"start": r.FormValue("start"), "end": r.FormValue("end"),
			"location": r.FormValue("location"), "reason": r.FormValue("reason")}
		a.render(w, r, http.StatusBadRequest, v)
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/talks/%d", id), http.StatusSeeOther)
}

func (a *App) schedule(w http.ResponseWriter, r *http.Request) {
	u := a.requireOrganizer(w, r)
	if u == nil {
		return
	}
	t, ok := a.talkForView(w, r)
	if !ok {
		return
	}
	id := t.ID
	fields := map[string]string{}
	start, err := ParseLocalTime(r.FormValue("start"), a.Config.Location)
	if err != nil {
		fields["start"] = err.Error()
	}
	end, err := ParseLocalTime(r.FormValue("end"), a.Config.Location)
	if err != nil {
		fields["end"] = err.Error()
	}
	if len(fields) > 0 {
		a.actionResult(w, r, id, &ValidationError{Fields: fields})
		return
	}
	a.actionResult(w, r, id, a.Store.Schedule(r.Context(), *u, id, start, end, strings.TrimSpace(r.FormValue("location")), a.Config.Location))
}

func (a *App) rsvp(w http.ResponseWriter, r *http.Request) {
	u := a.requireUser(w, r)
	if u == nil {
		return
	}
	t, ok := a.talkForView(w, r)
	if !ok {
		return
	}
	action := r.FormValue("action")
	if action != "join" && action != "withdraw" {
		http.Error(w, "Invalid attendance action.", http.StatusBadRequest)
		return
	}
	a.actionResult(w, r, t.ID, a.Store.RSVP(r.Context(), u.ID, t.ID, action == "join"))
}

func (a *App) attendees(w http.ResponseWriter, r *http.Request) {
	if a.requireOrganizer(w, r) == nil {
		return
	}
	t, ok := a.talkForView(w, r)
	if !ok {
		return
	}
	users, err := a.Store.Attendees(r.Context(), t.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, View{Page: "attendees", Title: "Attendees", Talk: t, Users: users})
}

func (a *App) accounts(w http.ResponseWriter, r *http.Request) {
	if a.requireOrganizer(w, r) == nil {
		return
	}
	v := View{Page: "accounts", Title: "Create an account"}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		_, err := a.Store.CreateUser(r.Context(), r.FormValue("email"), r.FormValue("name"), r.FormValue("password"), r.FormValue("role"))
		var validation *ValidationError
		if errors.As(err, &validation) {
			status = http.StatusBadRequest
			v.Error, v.Fields = err.Error(), validation.Fields
			v.Form = map[string]string{"name": r.FormValue("name"), "email": r.FormValue("email"), "role": r.FormValue("role")}
		} else if err != nil {
			a.fail(w, r, err)
			return
		} else {
			http.Redirect(w, r, "/organizer/accounts?created=1", http.StatusSeeOther)
			return
		}
	}
	if r.URL.Query().Get("created") == "1" {
		v.Status = "Account created. Share the credentials through an approved secure channel."
	}
	a.render(w, r, status, v)
}
