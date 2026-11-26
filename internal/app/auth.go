package app

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
)

type requestKey struct{}

type requestState struct {
	User *User
	CSRF string
}

func state(r *http.Request) requestState {
	return r.Context().Value(requestKey{}).(requestState)
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Store) CreateUser(ctx context.Context, email, name, password, role string) (User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	name = strings.TrimSpace(name)
	if err := ValidateAccount(email, name, password, role); err != nil {
		return User{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return User{}, err
	}
	var u User
	err = s.DB.QueryRow(ctx, "INSERT INTO users(email,name,password_hash,role) VALUES($1,$2,$3,$4) RETURNING id,email,name,role",
		email, name, string(hash), role).Scan(&u.ID, &u.Email, &u.Name, &u.Role)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return u, &ValidationError{Fields: map[string]string{"email": "An account with this email already exists."}}
	}
	return u, err
}

func (s *Store) ResetPassword(ctx context.Context, email, password string) error {
	if len(password) < 12 || len(password) > 72 {
		return &ValidationError{Fields: map[string]string{"password": "Use 12-72 bytes for the password."}}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id int64
	err = tx.QueryRow(ctx, "UPDATE users SET password_hash=$2 WHERE email=$1 RETURNING id", strings.ToLower(strings.TrimSpace(email)), string(hash)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return &ValidationError{Fields: map[string]string{"email": "Account not found."}}
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1", id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (a *App) cookieName(kind string) string {
	if a.Config.Secure {
		return "__Host-academic-" + kind
	}
	return "academic-" + kind
}

func (a *App) cookie(w http.ResponseWriter, kind, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: a.cookieName(kind), Value: value, Path: "/", HttpOnly: true,
		Secure: a.Config.Secure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge,
	})
}

func (a *App) signedCSRF() (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, a.Config.Secret)
	mac.Write([]byte(token))
	return token + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (a *App) validCSRF(value string) bool {
	token, signature, ok := strings.Cut(value, ".")
	if !ok || len(token) != 43 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, a.Config.Secret)
	mac.Write([]byte(token))
	return hmac.Equal(raw, mac.Sum(nil))
}

func (a *App) security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("Cache-Control", "no-store")
		if a.Config.Secure {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
		r.Body = http.MaxBytesReader(w, r.Body, 128*1024)
		s := requestState{}
		if cookie, err := r.Cookie(a.cookieName("session")); err == nil {
			var u User
			err = a.Store.DB.QueryRow(ctx, `SELECT u.id,u.email,u.name,u.role FROM sessions s
				JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.expires_at>now()`, tokenHash(cookie.Value)).
				Scan(&u.ID, &u.Email, &u.Name, &u.Role)
			if err == nil {
				s.User = &u
			} else if !errors.Is(err, pgx.ErrNoRows) {
				a.fail(w, r, err)
				return
			} else {
				a.cookie(w, "session", "", -1)
			}
		}
		cookie, err := r.Cookie(a.cookieName("csrf"))
		if err == nil && a.validCSRF(cookie.Value) {
			s.CSRF = cookie.Value
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if err := r.ParseForm(); err != nil {
				http.Error(w, "Invalid or oversized form.", http.StatusBadRequest)
				return
			}
			if s.CSRF == "" || subtle.ConstantTimeCompare([]byte(r.FormValue("csrf")), []byte(s.CSRF)) != 1 {
				http.Error(w, "Invalid CSRF token. Reload the page and try again.", http.StatusForbidden)
				return
			}
		}
		if s.CSRF == "" {
			s.CSRF, err = a.signedCSRF()
			if err != nil {
				a.fail(w, r, err)
				return
			}
			a.cookie(w, "csrf", s.CSRF, 12*60*60)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, requestKey{}, s)))
	})
}

func (a *App) requireUser(w http.ResponseWriter, r *http.Request) *User {
	u := state(r).User
	if u == nil {
		if r.Method == http.MethodGet {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
		} else {
			http.Error(w, "Sign in to perform this action.", http.StatusUnauthorized)
		}
	}
	return u
}

func (a *App) requireOrganizer(w http.ResponseWriter, r *http.Request) *User {
	u := a.requireUser(w, r)
	if u != nil && u.Role != "organizer" {
		http.Error(w, ErrForbidden.Error(), http.StatusForbidden)
		return nil
	}
	return u
}

type attempt struct {
	Count int
	Until time.Time
}

type loginLimiter struct {
	mu      sync.Mutex
	entries map[string]attempt
}

func (l *loginLimiter) allow(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for key, entry := range l.entries {
		if now.After(entry.Until) {
			delete(l.entries, key)
		}
	}
	entry, exists := l.entries[host]
	if !exists {
		if len(l.entries) >= 10000 {
			return false
		}
		entry.Until = now.Add(15 * time.Minute)
	}
	if entry.Count >= 10 {
		return false
	}
	entry.Count++
	l.entries[host] = entry
	return true
}

func (a *App) login(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		a.render(w, r, http.StatusOK, View{Page: "login", Title: "Sign in"})
		return
	}
	if !a.Limiter.allow(r.RemoteAddr) {
		w.Header().Set("Retry-After", "900")
		http.Error(w, "Too many sign-in attempts. Try again in 15 minutes.", http.StatusTooManyRequests)
		return
	}
	email := strings.ToLower(strings.TrimSpace(r.FormValue("email")))
	var u User
	var hash string
	err := a.Store.DB.QueryRow(r.Context(), "SELECT id,email,name,role,password_hash FROM users WHERE email=$1", email).
		Scan(&u.ID, &u.Email, &u.Name, &u.Role, &hash)
	found := err == nil
	if errors.Is(err, pgx.ErrNoRows) {
		hash = a.DummyHash
	} else if err != nil {
		a.fail(w, r, err)
		return
	}
	password := r.FormValue("password")
	check := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	if check != nil && !errors.Is(check, bcrypt.ErrMismatchedHashAndPassword) && !errors.Is(check, bcrypt.ErrPasswordTooLong) {
		a.fail(w, r, check)
		return
	}
	if !found || check != nil || len(password) > 72 {
		a.render(w, r, http.StatusUnauthorized, View{Page: "login", Title: "Sign in", Error: "Email or password is incorrect.", Form: map[string]string{"email": email}})
		return
	}
	token, err := randomToken()
	if err != nil {
		a.fail(w, r, err)
		return
	}
	tx, err := a.Store.DB.Begin(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	defer tx.Rollback(r.Context())
	// Lock the account so password resets cannot race with creating a session.
	var currentHash string
	if err := tx.QueryRow(r.Context(), "SELECT password_hash FROM users WHERE id=$1 FOR UPDATE", u.ID).Scan(&currentHash); err != nil {
		a.fail(w, r, err)
		return
	}
	if currentHash != hash {
		a.render(w, r, http.StatusUnauthorized, View{Page: "login", Title: "Sign in", Error: "Credentials changed. Please sign in again."})
		return
	}
	if old, err := r.Cookie(a.cookieName("session")); err == nil {
		if _, err := tx.Exec(r.Context(), "DELETE FROM sessions WHERE token_hash=$1", tokenHash(old.Value)); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	if _, err := tx.Exec(r.Context(), "DELETE FROM sessions WHERE expires_at<=now()"); err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := tx.Exec(r.Context(), "INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,now()+interval '12 hours')", tokenHash(token), u.ID); err != nil {
		a.fail(w, r, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		a.fail(w, r, err)
		return
	}
	a.cookie(w, "session", token, 12*60*60)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	if a.requireUser(w, r) == nil {
		return
	}
	if cookie, err := r.Cookie(a.cookieName("session")); err == nil {
		if _, err := a.Store.DB.Exec(r.Context(), "DELETE FROM sessions WHERE token_hash=$1", tokenHash(cookie.Value)); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	a.cookie(w, "session", "", -1)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
