package app

import (
	"errors"
	"testing"
	"time"
)

func TestParseLocalTime(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		value string
		want  string
	}{
		{"2027-02-15T10:00", "2027-02-15T09:00:00Z"},
		{"2027-07-15T10:00", "2027-07-15T08:00:00Z"},
		{"2027-03-28T02:30", ""},
		{"2027-10-31T02:30", ""},
		{"not-a-date", ""},
	} {
		t.Run(tc.value, func(t *testing.T) {
			got, err := ParseLocalTime(tc.value, loc)
			if tc.want == "" {
				if err == nil {
					t.Fatal("expected a missing, ambiguous, or malformed time to fail")
				}
			} else if err != nil || got.UTC().Format(time.RFC3339) != tc.want {
				t.Fatalf("got %v, %v; want %s", got, err, tc.want)
			}
		})
	}
}

func TestProposalValidation(t *testing.T) {
	err := ValidateTalk(Talk{Title: " ", Abstract: "An abstract", Speaker: ""})
	var validation *ValidationError
	if !errors.As(err, &validation) || validation.Fields["title"] == "" || validation.Fields["speaker"] == "" {
		t.Fatalf("missing field feedback: %v", err)
	}
}

func TestEditPermissions(t *testing.T) {
	owner := User{ID: 1, Role: "speaker"}
	organizer := User{ID: 2, Role: "organizer"}
	for _, tc := range []struct {
		user   User
		status string
		allow  bool
	}{
		{owner, "pending", true}, {organizer, "pending", false},
		{owner, "approved", false}, {organizer, "approved", true},
		{organizer, "scheduled", true}, {organizer, "canceled", false},
	} {
		err := CanEdit(tc.user, Talk{ProposerID: owner.ID, Status: tc.status})
		if (err == nil) != tc.allow {
			t.Errorf("role %s, status %s: %v", tc.user.Role, tc.status, err)
		}
	}
}

func TestWeekdayScheduling(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start string
		end   string
		zone  string
		field string
	}{
		{"weekday", "2027-02-15T09:00:00Z", "2027-02-15T10:00:00Z", "UTC", ""},
		{"Saturday", "2027-02-20T09:00:00Z", "2027-02-20T10:00:00Z", "UTC", "start"},
		{"Sunday", "2027-02-21T09:00:00Z", "2027-02-21T10:00:00Z", "UTC", "start"},
		{"Friday into Saturday", "2027-02-19T23:00:00Z", "2027-02-20T00:01:00Z", "UTC", "end"},
		{"exclusive end", "2027-02-19T23:00:00Z", "2027-02-20T00:00:00Z", "UTC", ""},
		{"weekend between weekdays", "2027-02-19T10:00:00Z", "2027-02-22T11:00:00Z", "UTC", "end"},
		{"UTC Friday is local Saturday", "2027-02-19T23:00:00Z", "2027-02-20T00:00:00Z", "Europe/Madrid", "start"},
		{"UTC Saturday is local Friday", "2027-02-20T01:00:00Z", "2027-02-20T02:00:00Z", "America/New_York", ""},
		{"spring clock change weekend", "2027-03-26T12:00:00Z", "2027-03-29T12:00:00Z", "Europe/Madrid", "end"},
		{"autumn clock change weekend", "2027-10-29T12:00:00Z", "2027-11-01T12:00:00Z", "Europe/Madrid", "end"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, err := time.Parse(time.RFC3339, tc.start)
			if err != nil {
				t.Fatal(err)
			}
			end, err := time.Parse(time.RFC3339, tc.end)
			if err != nil {
				t.Fatal(err)
			}
			zone, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			err = validateWeekdays(start, end, zone)
			if tc.field == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				var validation *ValidationError
				if !errors.As(err, &validation) || validation.Fields[tc.field] == "" {
					t.Fatalf("expected weekend feedback for %s, got %v", tc.field, err)
				}
			}
		})
	}
}
