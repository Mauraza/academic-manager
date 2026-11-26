package app

import (
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

type ValidationError struct {
	Fields map[string]string
}

func (e *ValidationError) Error() string { return "Please correct the highlighted fields." }

func ValidateTalk(t Talk) error {
	fields := map[string]string{}
	for _, field := range []struct {
		name  string
		value string
		max   int
	}{
		{"title", t.Title, 200}, {"abstract", t.Abstract, 10000}, {"speaker", t.Speaker, 120},
	} {
		if strings.TrimSpace(field.value) == "" || utf8.RuneCountInString(field.value) > field.max {
			fields[field.name] = fmt.Sprintf("Required; maximum %d characters.", field.max)
		}
	}
	if utf8.RuneCountInString(t.Affiliation) > 200 {
		fields["affiliation"] = "Maximum 200 characters."
	}
	if len(fields) > 0 {
		return &ValidationError{Fields: fields}
	}
	return nil
}

func ValidateAccount(email, name, password, role string) error {
	fields := map[string]string{}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 254 {
		fields["email"] = "Enter a valid email address."
	}
	if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 120 {
		fields["name"] = "Required; maximum 120 characters."
	}
	if len(password) < 12 || len(password) > 72 {
		fields["password"] = "Use 12-72 bytes for the password."
	}
	if role != "speaker" && role != "organizer" {
		fields["role"] = "Choose speaker or organizer."
	}
	if len(fields) > 0 {
		return &ValidationError{Fields: fields}
	}
	return nil
}

func ParseLocalTime(value string, loc *time.Location) (time.Time, error) {
	const layout = "2006-01-02T15:04"
	wall, err := time.Parse(layout, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("enter a date and time in YYYY-MM-DDTHH:MM format")
	}
	guess := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), 0, 0, loc)
	// Collect nearby offsets to detect both missing and repeated daylight-saving times.
	offsets := map[int]bool{}
	for h := -48; h <= 48; h++ {
		_, offset := guess.Add(time.Duration(h) * time.Hour).Zone()
		offsets[offset] = true
	}
	var matches []time.Time
	for offset := range offsets {
		candidate := wall.Add(-time.Duration(offset) * time.Second)
		if candidate.In(loc).Format(layout) == value {
			matches = append(matches, candidate)
		}
	}
	if len(matches) != 1 {
		return time.Time{}, fmt.Errorf("this local time is missing or ambiguous in %s; choose a time outside the clock change", loc)
	}
	return matches[0], nil
}

func validateWeekdays(start, end time.Time, zone *time.Location) error {
	local := start.In(zone)
	date := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, zone)
	// Treat the end as exclusive: ending at Saturday midnight occupies no weekend time.
	for date.Before(end) {
		if date.Weekday() == time.Saturday || date.Weekday() == time.Sunday {
			field := "end"
			if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday {
				field = "start"
			}
			return &ValidationError{Fields: map[string]string{
				field: "Talks must take place entirely Monday-Friday in " + zone.String() + "; Saturdays and Sundays are unavailable.",
			}}
		}
		date = date.AddDate(0, 0, 1)
	}
	return nil
}
