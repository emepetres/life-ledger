package download_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
	"github.com/emepetres/life-ledger/internal/download"
	"github.com/emepetres/life-ledger/internal/enablebanking"
	"github.com/emepetres/life-ledger/internal/store"
)

// clockedProvider notes when it is read, and fails on the days in failing.
type clockedProvider struct {
	now     func() time.Time
	failing string
	reads   []string
}

func (p *clockedProvider) Transactions(context.Context, string, time.Time, enablebanking.Strategy) ([]bank.Transaction, int, error) {
	now := p.now()
	p.reads = append(p.reads, now.Format("02 Jan 15:04"))
	if now.Format(time.DateOnly) == p.failing {
		return nil, 0, errors.New("made-up failure")
	}
	return nil, 0, nil
}

// The app runs for days on a simulated clock, in a machine whose zone is not Madrid's.
func TestTheScheduleWakesUpByItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Simulated time starts in 2000. This is the evening before the clocks go back.
		offset := time.Date(2026, 10, 24, 20, 0, 30, 0, time.UTC).Sub(time.Now())
		now := func() time.Time { return time.Now().Add(offset).UTC() }

		st, err := store.Open(filepath.Join(t.TempDir(), "expenses.db"), store.WithClock(now))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		if err := st.SaveBankConnection(t.Context(),
			bank.Connection{Bank: "Made-up Bank", Country: "ES", SessionID: "s", ValidUntil: now().AddDate(1, 0, 0)},
			[]bank.Account{{IdentificationHash: "h1", UID: "u1", Currency: "EUR"}}); err != nil {
			t.Fatal(err)
		}

		p := &clockedProvider{now: now, failing: "2026-10-26"}
		d := download.New(st, p, now)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { d.Run(ctx); close(done) }()
		time.Sleep(72 * time.Hour) // simulated
		cancel()
		<-done

		// It started after 06:00 without that day's download, so the first is at once.
		want := []string{"24 Oct 20:00", "25 Oct 05:00", "26 Oct 05:00", "26 Oct 07:00", "26 Oct 09:00", "27 Oct 05:00"}
		if !slices.Equal(p.reads, want) {
			t.Errorf("read at %q UTC, want %q", p.reads, want)
		}
	})
}

func TestMissedDaysAreThoseOfMadridAndTodayCountsFromSix(t *testing.T) {
	for name, tc := range map[string]struct {
		since, now string
		want       int
	}{
		"the same day":                      {"2026-07-21T10:00:00Z", "2026-07-21T20:00:00Z", 0},
		"the same day, before 06:00":        {"2026-07-21T01:00:00Z", "2026-07-21T02:00:00Z", 0},
		"the third day, before 06:00":       {"2026-07-21T10:00:00Z", "2026-07-24T03:59:59Z", 2},
		"the third day, at 06:00":           {"2026-07-21T10:00:00Z", "2026-07-24T04:00:00Z", 3},
		"already the next day in Madrid":    {"2026-07-21T22:30:00Z", "2026-07-24T04:00:00Z", 2},
		"over the change to winter time":    {"2026-10-23T10:00:00Z", "2026-10-26T05:00:00Z", 3},
		"winter, one hour before 06:00":     {"2026-10-23T10:00:00Z", "2026-10-26T04:00:00Z", 2},
		"in a machine in another time zone": {"2026-07-21T10:00:00Z", "2026-07-23T21:00:00-07:00", 3},
	} {
		t.Run(name, func(t *testing.T) {
			since, err := time.Parse(time.RFC3339, tc.since)
			if err != nil {
				t.Fatal(err)
			}
			now, err := time.Parse(time.RFC3339, tc.now)
			if err != nil {
				t.Fatal(err)
			}
			if got := download.MissedDays(since, now); got != tc.want {
				t.Errorf("MissedDays = %d, want %d", got, tc.want)
			}
		})
	}
}
