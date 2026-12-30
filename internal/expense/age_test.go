package expense

import (
	"testing"
	"time"
)

func TestAgeInDays(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	if got := AgeInDays(now.AddDate(0, 0, -3), now); got < 3 {
		t.Errorf("AgeInDays = %d, want at least 3", got)
	}
}
