package server

import (
	"context"
	"log"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
	"github.com/emepetres/life-ledger/internal/download"
	"github.com/emepetres/life-ledger/internal/expense"
)

const (
	// warnBeforeDays is how many days before a Bank connection ends Javi is told.
	warnBeforeDays = 15
	// warnMissedDays is how many days in a row without a correct download he is told of.
	warnMissedDays = 3
)

// bankDateLayout is how the days of a Bank connection are written.
const bankDateLayout = "2 Jan 2006"

// bankWarning is the banner about a bank that needs Javi, with what it takes to renew it.
type bankWarning struct {
	Bank, Country string
	Text          string
}

// bankWarnings has a banner for each bank that needs Javi, and none when the bank
// features are off. If they cannot be read it logs why, and the page goes on without.
func (s *Server) bankWarnings(ctx context.Context) []bankWarning {
	if s.banks == nil {
		return nil
	}
	// Asked before reading the connections: a download that ends meanwhile is in them.
	running := s.running()
	connections, err := s.store.ListBankConnections(ctx)
	if err != nil {
		log.Printf("loading the bank banners: %v", err)
		return nil
	}
	downloading := map[int64]bool{} // by Bank connection
	if len(running) > 0 {
		accounts, err := s.store.ListBankAccounts(ctx)
		if err != nil {
			log.Printf("loading the bank banners: %v", err)
			return nil
		}
		for _, a := range accounts {
			if running[a.ID] {
				downloading[a.ConnectionID] = true
			}
		}
	}
	now := s.now()
	var warnings []bankWarning
	for _, c := range connections {
		if text := warningText(c, downloading[c.ID], now); text != "" {
			warnings = append(warnings, bankWarning{Bank: c.Bank, Country: c.Country, Text: text})
		}
	}
	return warnings
}

// warningText says everything that is wrong with a bank at now, or "". While it is
// downloading, as just after renewing, the missing days may be on their way, so they are
// not a problem yet.
func warningText(c bank.Connection, downloading bool, now time.Time) string {
	day := endDate(c, now)
	if c.HasEnded(now) {
		// Without a connection there are no downloads either: that goes without saying.
		if day == "" {
			return "The connection to " + c.Bank + " has ended."
		}
		return "The connection to " + c.Bank + " ended on " + day + "."
	}

	var ending, missed string
	left := expense.CalendarDay(c.ValidUntil.In(now.Location())).Sub(expense.CalendarDay(now))
	switch {
	case left == 0:
		ending = "The connection to " + c.Bank + " ends today, " + day + "."
	case left <= warnBeforeDays*24*time.Hour:
		ending = "The connection to " + c.Bank + " ends on " + day + "."
	}
	if since := c.NotDownloadedSince; !downloading && !since.IsZero() && download.MissedDays(since, now) >= warnMissedDays {
		missed = " has had no complete download since " + since.In(now.Location()).Format(bankDateLayout) + "."
	}
	switch {
	case missed == "":
		return ending
	case ending == "":
		return c.Bank + missed
	}
	return ending + " It" + missed
}
