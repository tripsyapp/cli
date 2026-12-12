package cli

import (
	"strings"
	"testing"
)

func TestUndatedTripFormatting(t *testing.T) {
	row := map[string]any{"name": "Later", "has_dates": false, "starts_at": "2027-01-01", "ends_at": "2027-01-03"}
	for _, got := range []string{
		formatObjects("Trips", []any{row}, "name", "starts_at", "ends_at"),
		formatObject("Trip", row, "name", "starts_at", "ends_at"),
		formatFullObject("Trip", row),
	} {
		if strings.Contains(got, "2027") || !strings.Contains(got, "Later") {
			t.Errorf("unexpected display %q", got)
		}
	}
	if row["starts_at"] != "2027-01-01" {
		t.Fatal("source data changed")
	}
}

func TestItemDatesUseLocalZones(t *testing.T) {
	row := map[string]any{"departure_at": "2026-06-03T01:00:00Z", "departure_timezone": "America/New_York", "arrival_at": "2026-06-03T09:00:00Z", "arrival_timezone": "Europe/Rome"}
	got := formatObjects("Travel", []any{row}, "departure_at", "arrival_at")
	if !strings.Contains(got, "2026-06-02T21:00:00-04:00") || !strings.Contains(got, "2026-06-03T11:00:00+02:00") {
		t.Fatal(got)
	}
	for _, tt := range []struct{ raw, zone, want string }{
		{"2026-01-01T12:00:00Z", "Europe/Rome", "2026-01-01T13:00:00+01:00"},
		{"2026-06-01T12:00:00Z", "Europe/Rome", "2026-06-01T14:00:00+02:00"},
		{"2026-06-01", "Europe/Rome", "2026-06-01"},
		{"2026-06-01T12:00:00Z", "Invalid/Zone", "2026-06-01T12:00:00Z"},
	} {
		got := formatFullObject("Item", map[string]any{"starts_at": tt.raw, "timezone": tt.zone})
		if !strings.Contains(got, tt.want) {
			t.Error(got)
		}
	}
}
