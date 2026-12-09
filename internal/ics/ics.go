// Package ics turns delivery appointments into an iCalendar file (RFC 5545)
// that calendar apps can import.
package ics

import (
	"strings"
	"time"

	"github.com/mauritzuph/tesla-order-cli/internal/summary"
)

// Event is one delivery appointment.
type Event struct {
	UID         string
	Start       time.Time // wall clock at the delivery center
	Duration    time.Duration
	Summary     string
	Location    string
	Description string
}

// FromSummary returns the appointment of an order; false when there is no
// appointment date yet (or only the app's text, which has no year).
func FromSummary(s summary.Summary, duration time.Duration) (Event, bool) {
	raw, _ := s.Value("delivery", "appointment").(string)
	if len(raw) < 16 {
		return Event{}, false
	}
	start, err := time.Parse("2006-01-02T15:04", raw[:16])
	if err != nil {
		return Event{}, false
	}
	title := "Tesla delivery"
	if model, _ := s.Value("order", "model").(string); model != "" {
		title += ": " + model
	}
	var location []string
	for _, key := range []string{"location", "address"} {
		if v, _ := s.Value("delivery", key).(string); v != "" {
			location = append(location, strings.ReplaceAll(v, "\n", ", "))
		}
	}
	description := []string{"Order " + s.ReferenceNumber}
	if vin, _ := s.Value("order", "vin").(string); vin != "" {
		description = append(description, "VIN: "+vin)
	}
	return Event{
		UID:         s.ReferenceNumber + "-delivery@tesla-order-cli",
		Start:       start,
		Duration:    duration,
		Summary:     title,
		Location:    strings.Join(location, ", "),
		Description: strings.Join(description, "\n"),
	}, true
}

// Calendar renders the events. Times are floating (no time zone), so the
// appointment shows at the delivery center's local time wherever it's opened.
func Calendar(events []Event, now time.Time) string {
	var b strings.Builder
	line := func(s string) { b.WriteString(fold(s) + "\r\n") }
	line("BEGIN:VCALENDAR")
	line("VERSION:2.0")
	line("PRODID:-//tesla-order-cli//EN")
	line("CALSCALE:GREGORIAN")
	for _, e := range events {
		line("BEGIN:VEVENT")
		line("UID:" + e.UID)
		line("DTSTAMP:" + now.UTC().Format("20060102T150405Z"))
		line("DTSTART:" + e.Start.Format("20060102T150405"))
		line("DTEND:" + e.Start.Add(e.Duration).Format("20060102T150405"))
		line("SUMMARY:" + escape(e.Summary))
		if e.Location != "" {
			line("LOCATION:" + escape(e.Location))
		}
		line("DESCRIPTION:" + escape(e.Description))
		line("BEGIN:VALARM")
		line("ACTION:DISPLAY")
		line("DESCRIPTION:" + escape(e.Summary))
		line("TRIGGER:-P1D")
		line("END:VALARM")
		line("END:VEVENT")
	}
	line("END:VCALENDAR")
	return b.String()
}

func escape(s string) string {
	return strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\n", `\n`).Replace(s)
}

// fold splits lines longer than 75 bytes, without breaking UTF-8 characters.
func fold(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		size := len(string(r))
		if n+size > 75 {
			b.WriteString("\r\n ")
			n = 1
		}
		b.WriteRune(r)
		n += size
	}
	return b.String()
}
