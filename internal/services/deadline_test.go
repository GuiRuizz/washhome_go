package services

import (
	"testing"
	"time"
)

func TestScheduledRespondBy(t *testing.T) {
	sp, _ := time.LoadLocation("America/Sao_Paulo") // UTC-3
	at := func(day, hour, min int) time.Time { return time.Date(2026, 12, day, hour, min, 0, 0, sp) }
	now := at(14, 10, 0)

	cases := []struct {
		name      string
		now, when time.Time
		loc       *time.Location
		want      time.Duration
	}{
		{"same day", now, at(14, 15, 0), sp, time.Hour},
		{"2 days ahead, last minute of the day", now, at(16, 23, 59), sp, time.Hour},
		{"3 days ahead, first minute of the day", now, at(17, 0, 0), sp, 24 * time.Hour},
		{"under 48h but 3 calendar days", at(14, 23, 0), at(17, 8, 0), sp, 24 * time.Hour},
		{"over 48h but 2 calendar days", at(14, 0, 30), at(16, 23, 0), sp, time.Hour},
		// 22:30 in São Paulo is already the 15th in UTC: the customer's zone decides.
		{"customer zone counts 3 days", at(14, 22, 30), at(17, 10, 0), sp, 24 * time.Hour},
		{"same instants in UTC count 2 days", at(14, 22, 30), at(17, 10, 0), time.UTC, time.Hour},
		{"capped at the booked time", now, at(14, 10, 20), sp, 20 * time.Minute},
	}
	for _, c := range cases {
		got := ScheduledRespondBy(c.now, c.when, c.loc)
		if d := got.Sub(c.now); d != c.want {
			t.Errorf("%s: deadline in %v, want %v", c.name, d, c.want)
		}
		if got.Location() != time.UTC {
			t.Errorf("%s: deadline not stored in UTC", c.name)
		}
	}
}
