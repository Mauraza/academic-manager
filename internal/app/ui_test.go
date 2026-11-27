package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"
)

// newPlaywrightBrowser starts Playwright and launches headless Chromium, skipping
// the test when the driver or browser is not installed locally (mirroring
// testStore's TEST_DATABASE_URL skip) rather than failing.
func newPlaywrightBrowser(t *testing.T) playwright.Browser {
	t.Helper()
	pw, err := playwright.Run()
	if err != nil {
		t.Skipf("Playwright driver not installed; run `go run github.com/mxschmitt/playwright-go/cmd/playwright install --with-deps chromium`: %v", err)
	}
	t.Cleanup(func() {
		if err := pw.Stop(); err != nil {
			t.Error(err)
		}
	})
	browser, err := pw.Chromium.Launch()
	if err != nil {
		t.Skipf("Chromium not installed; run `go run github.com/mxschmitt/playwright-go/cmd/playwright install --with-deps chromium`: %v", err)
	}
	t.Cleanup(func() {
		if err := browser.Close(); err != nil {
			t.Error(err)
		}
	})
	return browser
}

// newPlaywrightPage starts a browser and opens a single page on it.
func newPlaywrightPage(t *testing.T) playwright.Page {
	t.Helper()
	return newPage(t, newPlaywrightBrowser(t))
}

// newPage opens a new isolated browser context (its own cookie jar, like a
// separate testClient) and returns a page on it.
func newPage(t *testing.T, browser playwright.Browser) playwright.Page {
	t.Helper()
	ctx, err := browser.NewContext()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ctx.Close(); err != nil {
			t.Error(err)
		}
	})
	page, err := ctx.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := page.Close(); err != nil {
			t.Error(err)
		}
	})
	return page
}

// loginUI signs in through the real login form and waits for the Sign out
// button to confirm the session actually took effect.
func loginUI(t *testing.T, page playwright.Page, baseURL, email string) {
	t.Helper()
	if _, err := page.Goto(baseURL + "/login"); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByLabel("Email").Fill(email); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByLabel("Password").Fill(testPassword); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByRole(*playwright.AriaRoleButton, playwright.PageGetByRoleOptions{Name: "Sign in"}).Click(); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByRole(*playwright.AriaRoleButton, playwright.PageGetByRoleOptions{Name: "Sign out"}).WaitFor(); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserCalendarLoginAndRSVP(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	organizer := createTestUser(t, s, "Organizer", "organizer")
	proposer := createTestUser(t, s, "Proposer", "speaker")
	attendee := createTestUser(t, s, "Attendee", "speaker")
	id := createTestTalk(t, s, proposer, "Browser Test Talk")
	if err := s.Transition(ctx, organizer, id, "approved", ""); err != nil {
		t.Fatal(err)
	}
	start := futureWeekday(time.UTC)
	if err := s.Schedule(ctx, organizer, id, start, start.Add(time.Hour), "Hall A", time.UTC); err != nil {
		t.Fatal(err)
	}

	config := Config{Location: time.UTC, Secret: []byte("a-test-only-secret-at-least-32-bytes")}
	application, err := New(config, s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(application.Handler())
	defer server.Close()

	page := newPlaywrightPage(t)

	// Anonymous calendar browsing + real htmx-driven month navigation.
	if _, err := page.Goto(server.URL + "/"); err != nil {
		t.Fatal(err)
	}
	nextLabel := time.Now().UTC().AddDate(0, 1, 0).Format("January 2006")
	if err := page.GetByRole(*playwright.AriaRoleLink, playwright.PageGetByRoleOptions{Name: "Next month"}).Click(); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByRole(*playwright.AriaRoleHeading, playwright.PageGetByRoleOptions{Name: nextLabel}).WaitFor(); err != nil {
		t.Fatal(err)
	}

	// Sign in via the real login form, as a different account than the proposer.
	loginUI(t, page, server.URL, attendee.Email)

	// RSVP to the scheduled talk via a real button click, then withdraw.
	if _, err := page.Goto(fmt.Sprintf("%s/talks/%d", server.URL, id)); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByRole(*playwright.AriaRoleButton, playwright.PageGetByRoleOptions{Name: "I'll be there"}).Click(); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByText("You're on the attendee list.").WaitFor(); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByRole(*playwright.AriaRoleButton, playwright.PageGetByRoleOptions{Name: "Cancel my RSVP"}).Click(); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByRole(*playwright.AriaRoleButton, playwright.PageGetByRoleOptions{Name: "I'll be there"}).WaitFor(); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserOrganizerCreatesAccount(t *testing.T) {
	s := testStore(t)
	organizer := createTestUser(t, s, "Organizer", "organizer")

	config := Config{Location: time.UTC, Secret: []byte("a-test-only-secret-at-least-32-bytes")}
	application, err := New(config, s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(application.Handler())
	defer server.Close()

	browser := newPlaywrightBrowser(t)
	page := newPage(t, browser)
	loginUI(t, page, server.URL, organizer.Email)

	// Create a new speaker account through the real form.
	if _, err := page.Goto(server.URL + "/organizer/accounts"); err != nil {
		t.Fatal(err)
	}
	const newEmail = "newspeaker@example.test"
	if err := page.GetByLabel("Display name").Fill("New Speaker"); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByLabel("Email").Fill(newEmail); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByLabel("Initial password").Fill(testPassword); err != nil {
		t.Fatal(err)
	}
	if _, err := page.GetByLabel("Role").SelectOption(playwright.SelectOptionValues{Values: &[]string{"speaker"}}); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByRole(*playwright.AriaRoleButton, playwright.PageGetByRoleOptions{Name: "Create account"}).Click(); err != nil {
		t.Fatal(err)
	}
	status := page.GetByRole(*playwright.AriaRoleStatus)
	if err := status.WaitFor(); err != nil {
		t.Fatal(err)
	}
	if text, err := status.TextContent(); err != nil || !strings.Contains(text, "Account created.") {
		t.Fatalf("unexpected status text %q: %v", text, err)
	}

	// Prove the new account actually works end to end by signing in with it.
	newAccountPage := newPage(t, browser)
	loginUI(t, newAccountPage, server.URL, newEmail)
}

func TestBrowserRescheduleAndCancelTalk(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	organizer := createTestUser(t, s, "Organizer", "organizer")
	proposer := createTestUser(t, s, "Proposer", "speaker")
	id := createTestTalk(t, s, proposer, "Reschedule Test Talk")
	if err := s.Transition(ctx, organizer, id, "approved", ""); err != nil {
		t.Fatal(err)
	}
	// There is no UI form for the first scheduling of a talk (only for
	// rescheduling an already-scheduled one), so schedule it via the Store.
	start := futureWeekday(time.UTC)
	if err := s.Schedule(ctx, organizer, id, start, start.Add(time.Hour), "Hall A", time.UTC); err != nil {
		t.Fatal(err)
	}

	config := Config{Location: time.UTC, Secret: []byte("a-test-only-secret-at-least-32-bytes")}
	application, err := New(config, s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(application.Handler())
	defer server.Close()

	page := newPlaywrightPage(t)
	loginUI(t, page, server.URL, organizer.Email)

	if _, err := page.Goto(fmt.Sprintf("%s/talks/%d", server.URL, id)); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByRole(*playwright.AriaRoleHeading, playwright.PageGetByRoleOptions{Name: "Reschedule talk"}).WaitFor(); err != nil {
		t.Fatal(err)
	}

	// Reschedule to a new (still weekday) date and a new location.
	newStart := start.AddDate(0, 0, 7)
	newEnd := newStart.Add(time.Hour)
	if err := page.GetByLabel("Start").Fill(newStart.Format("2006-01-02T15:04")); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByLabel("End").Fill(newEnd.Format("2006-01-02T15:04")); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByLabel("Location").Fill("Hall B"); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByRole(*playwright.AriaRoleButton, playwright.PageGetByRoleOptions{Name: "Save schedule"}).Click(); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByText("Hall B").WaitFor(); err != nil {
		t.Fatal(err)
	}

	// Cancel the talk and confirm the canceled notice renders.
	if err := page.GetByRole(*playwright.AriaRoleButton, playwright.PageGetByRoleOptions{Name: "Cancel this talk"}).Click(); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByText("This talk has been canceled.").WaitFor(); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserTalkOptionAddAndEdit(t *testing.T) {
	s := testStore(t)
	speaker := createTestUser(t, s, "Speaker", "speaker")

	config := Config{Location: time.UTC, Secret: []byte("a-test-only-secret-at-least-32-bytes")}
	application, err := New(config, s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(application.Handler())
	defer server.Close()

	page := newPlaywrightPage(t)
	loginUI(t, page, server.URL, speaker.Email)

	// Add a talk option through the real form.
	if _, err := page.Goto(server.URL + "/options/new"); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByLabel("Title").Fill("Browser Option"); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByLabel("Description").Fill("A talk option added via the browser."); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByRole(*playwright.AriaRoleButton, playwright.PageGetByRoleOptions{Name: "Add option"}).Click(); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByText("Browser Option").WaitFor(); err != nil {
		t.Fatal(err)
	}

	// Edit it and confirm the update is reflected in the catalog.
	if err := page.GetByRole(*playwright.AriaRoleLink, playwright.PageGetByRoleOptions{Name: "Edit option"}).Click(); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByLabel("Title").Fill("Browser Option (Updated)"); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByRole(*playwright.AriaRoleButton, playwright.PageGetByRoleOptions{Name: "Save changes"}).Click(); err != nil {
		t.Fatal(err)
	}
	if err := page.GetByText("Browser Option (Updated)").WaitFor(); err != nil {
		t.Fatal(err)
	}
	if count, err := page.GetByText("Browser Option", playwright.PageGetByTextOptions{Exact: playwright.Bool(true)}).Count(); err != nil || count != 0 {
		t.Fatalf("stale option title still present: count=%d, err=%v", count, err)
	}
}

func TestBrowserAttendeePrivacyOnPublicPages(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	organizer := createTestUser(t, s, "Organizer", "organizer")
	proposer := createTestUser(t, s, "Proposer", "speaker")
	attendee := createTestUser(t, s, "PrivateAttendee", "speaker")
	id := createTestTalk(t, s, proposer, "Privacy Test Talk")
	if err := s.Transition(ctx, organizer, id, "approved", ""); err != nil {
		t.Fatal(err)
	}
	start := futureWeekday(time.UTC)
	if err := s.Schedule(ctx, organizer, id, start, start.Add(time.Hour), "Hall A", time.UTC); err != nil {
		t.Fatal(err)
	}
	if err := s.RSVP(ctx, attendee.ID, id, true); err != nil {
		t.Fatal(err)
	}

	config := Config{Location: time.UTC, Secret: []byte("a-test-only-secret-at-least-32-bytes")}
	application, err := New(config, s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(application.Handler())
	defer server.Close()

	browser := newPlaywrightBrowser(t)
	anon := newPage(t, browser)
	org := newPage(t, browser)
	loginUI(t, org, server.URL, organizer.Email)

	for _, path := range []string{"/", fmt.Sprintf("/talks/%d", id)} {
		if _, err := anon.Goto(server.URL + path); err != nil {
			t.Fatal(err)
		}
		content, err := anon.Content()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(content, attendee.Name) || strings.Contains(content, attendee.Email) {
			t.Fatalf("public page %s leaked attendee identity", path)
		}
	}

	// Anonymous visitors are redirected to sign in for the organizer-only page.
	if _, err := anon.Goto(fmt.Sprintf("%s/organizer/talks/%d/attendees", server.URL, id)); err != nil {
		t.Fatal(err)
	}
	if got, want := anon.URL(), server.URL+"/login"; got != want {
		t.Fatalf("anonymous attendee list access: URL = %q, want %q", got, want)
	}

	// The organizer can see the attendee's identity on the private page.
	if _, err := org.Goto(fmt.Sprintf("%s/organizer/talks/%d/attendees", server.URL, id)); err != nil {
		t.Fatal(err)
	}
	content, err := org.Content()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, attendee.Name) || !strings.Contains(content, attendee.Email) {
		t.Fatal("organizer cannot see attendee identity")
	}
}
