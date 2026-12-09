package ics

import (
	"strings"
	"testing"
	"time"

	"github.com/mauritzuph/tesla-order-cli/internal/summary"
)

func booked(appointment any) summary.Summary {
	return summary.Summarize(map[string]any{
		"order": map[string]any{"referenceNumber": "RN1", "vin": "LRW3E7EK0TC123456"},
		"details": map[string]any{"tasks": map[string]any{
			"scheduling":         map[string]any{"deliveryAddressString": "Berlin Schönefeld\nExample Street 1\nSchönefeld, 12529"},
			"deliveryAcceptance": map[string]any{"appointmentDate": appointment, "location": "Berlin Schönefeld", "model": "Model 3"},
		}},
	})
}

func TestCalendar(t *testing.T) {
	e, ok := FromSummary(booked("2026-12-22T10:00:00"), 90*time.Minute)
	if !ok {
		t.Fatal("no event")
	}
	got := Calendar([]Event{e}, time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	for _, want := range []string{
		"BEGIN:VCALENDAR\r\nVERSION:2.0\r\n",
		"UID:RN1-delivery@tesla-order-cli\r\n",
		"DTSTAMP:20261209T100000Z\r\n",
		"DTSTART:20261222T100000\r\n",
		"DTEND:20261222T113000\r\n",
		"SUMMARY:Tesla delivery: Model 3\r\n",
		`LOCATION:Berlin Schönefeld\, Example Street 1\, Schönefeld\, 12529` + "\r\n",
		`DESCRIPTION:Order RN1\nVIN: LRW3E7EK0TC123456` + "\r\n",
		"TRIGGER:-P1D\r\n",
		"END:VCALENDAR\r\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}

func TestNoAppointmentDate(t *testing.T) {
	for _, v := range []any{nil, "Tuesday 22 December at 10:00"} {
		if _, ok := FromSummary(booked(v), time.Hour); ok {
			t.Errorf("%v: got an event", v)
		}
	}
}

func TestFoldKeepsCharactersWhole(t *testing.T) {
	long := "LOCATION:" + strings.Repeat("ö", 50)
	folded := fold(long)
	for _, l := range strings.Split(folded, "\r\n") {
		if len(l) > 75 || !strings.ContainsRune(l, 'ö') {
			t.Errorf("bad line %q", l)
		}
	}
	if strings.ReplaceAll(folded, "\r\n ", "") != long {
		t.Errorf("unfolded differs: %q", folded)
	}
}
