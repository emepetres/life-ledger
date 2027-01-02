package server

import (
	"context"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
	"github.com/emepetres/life-ledger/internal/enablebanking"
)

// settingsView is the view model of the Settings page.
type settingsView struct {
	Chrome chromeView
	// Notice says how what Javi just did went, such as connecting a bank.
	Notice *settingsNotice
	// Connections are the Bank connections, by bank, each with its Bank accounts.
	Connections []connectionView
	// ConnectingOn is whether the provider is configured.
	ConnectingOn bool
	// BanksFailed is whether the provider did not give its list of banks.
	BanksFailed bool
	// Banks are the ones to choose from, by name, all of them in Country.
	Banks   []enablebanking.Bank
	Country string
}

// connectionView is a Bank connection in Settings.
type connectionView struct {
	ID            int64
	Bank, Country string
	Ended         bool
	// EndDate is the day it ends or ended. Empty if it ended before its time, on a day
	// that is not known.
	EndDate  string
	Accounts []accountView
}

// handleSettings renders the Settings page, which only Javi can reach.
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	s.renderSettings(w, r, http.StatusOK, r.URL.Query().Get(resultParam))
}

// renderSettings renders the Settings page with the notice of result, if it has one.
// It opens even if the provider fails or is slow, and says so.
func (s *Server) renderSettings(w http.ResponseWriter, r *http.Request, status int, result string) {
	s.renderSettingsWith(w, r, status, result, nil)
}

// renderSettingsWith is renderSettings with a name and a tag that were not saved, unless
// rejected is nil, back in the form of their Bank account. If there is no such account it
// is a 404.
func (s *Server) renderSettingsWith(w http.ResponseWriter, r *http.Request, status int, result string, rejected *rejectedName) {
	v := settingsView{Chrome: s.chrome(r, settingsPath), ConnectingOn: s.banks != nil, Country: bankCountry}
	if n, ok := settingsNotices[result]; ok {
		v.Notice = &n
	}
	var err error
	if v.Connections, err = s.connectionViews(r.Context()); err != nil {
		log.Printf("loading the bank connections: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if rejected != nil && !v.reject(*rejected) {
		http.NotFound(w, r)
		return
	}
	if v.ConnectingOn {
		ctx, cancel := context.WithTimeout(r.Context(), listBanksTimeout)
		defer cancel()
		banks, err := s.banks.Banks(ctx, bankCountry)
		if err != nil {
			log.Printf("listing the banks: %v", err)
			v.BanksFailed = true
		}
		slices.SortFunc(banks, func(a, b enablebanking.Bank) int {
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
		v.Banks = banks
	}
	s.renderTemplate(w, status, "settings.html", v)
}

// reject puts n in the form of its Bank account, and reports whether there is one.
func (v *settingsView) reject(n rejectedName) bool {
	for _, c := range v.Connections {
		for i := range c.Accounts {
			if a := &c.Accounts[i]; a.ID == n.accountID {
				a.Name, a.Tag, a.NameError = n.name, n.tag, n.text
				return true
			}
		}
	}
	return false
}

// connectionViews is every Bank connection with its Bank accounts.
func (s *Server) connectionViews(ctx context.Context) ([]connectionView, error) {
	connections, err := s.store.ListBankConnections(ctx)
	if err != nil {
		return nil, err
	}
	// Asked before and after reading the accounts: one that ends or starts meanwhile
	// would look as interrupted.
	before := s.running()
	accounts, err := s.store.ListBankAccounts(ctx)
	if err != nil {
		return nil, err
	}
	after := s.running()
	now := s.now()
	var views []connectionView
	for _, c := range connections {
		v := connectionView{ID: c.ID, Bank: c.Bank, Country: c.Country, Ended: c.HasEnded(now), EndDate: endDate(c, now)}
		for _, a := range accounts {
			if a.ConnectionID == c.ID {
				v.Accounts = append(v.Accounts, s.accountView(a, before[a.ID] || after[a.ID], v.Ended, now))
			}
		}
		views = append(views, v)
	}
	return views, nil
}

// endDate is the day c ends or ended, in the time zone of now. It is "" if it ended
// before its time, on a day that is not known.
func endDate(c bank.Connection, now time.Time) string {
	if c.HasEnded(now) && now.Before(c.ValidUntil) {
		return ""
	}
	return c.ValidUntil.In(now.Location()).Format(bankDateLayout)
}
