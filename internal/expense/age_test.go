package expense_test

import (
	"testing"
	"time"

	"github.com/emepetres/life-ledger/internal/expense"
)

// TestAgeInDays pins that age counts calendar days, not elapsed 24-hour spans:
// today is 0 and yesterday is 1 whatever the clock, zone or DST change.
func TestAgeInDays(t *testing.T) {
	madrid, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatalf("load Europe/Madrid: %v", err)
	}
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		date, now time.Time
		want      int
	}{
		{"today", now, now, 0},
		{"later today", time.Date(2026, 12, 30, 23, 59, 0, 0, time.UTC), now, 0},
		{"yesterday", day(2026, 12, 29), now, 1},
		{"two minutes ago, across midnight", time.Date(2026, 12, 29, 23, 59, 0, 0, time.UTC), time.Date(2026, 12, 30, 0, 1, 0, 0, time.UTC), 1},
		{"three days ago", day(2026, 12, 27), now, 3},
		{"stored UTC date, today in Madrid", day(2026, 12, 30), time.Date(2026, 12, 30, 0, 30, 0, 0, madrid), 0},
		{"across the 23-hour DST day", time.Date(2026, 3, 29, 0, 0, 0, 0, madrid), time.Date(2026, 3, 30, 0, 0, 0, 0, madrid), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := expense.AgeInDays(tt.date, tt.now); got != tt.want {
				t.Errorf("AgeInDays(%v, %v) = %d, want %d", tt.date, tt.now, got, tt.want)
			}
		})
	}
}
