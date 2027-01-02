package server

import (
	"context"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/emepetres/life-ledger/internal/enablebanking"
)

// BankProvider is what the server needs from the provider that reads Bank accounts
// (ADR-0017). Its errors must be safe to log.
type BankProvider interface {
	Banks(ctx context.Context, country string) ([]enablebanking.Bank, error)
}

// WithBankProvider turns the bank features on. Without it, Settings says that
// connecting is off.
func WithBankProvider(p BankProvider) Option {
	return func(s *Server) { s.banks = p }
}

const (
	// bankCountry is the country whose banks are offered.
	bankCountry = "ES"
	// providerTimeout bounds a call to the provider inside a web request, which is
	// itself cut at 15 seconds.
	providerTimeout = 5 * time.Second
)

// settingsView is the view model of the Settings page.
type settingsView struct {
	Chrome chromeView
	// ConnectingOn is whether the provider is configured.
	ConnectingOn bool
	// BanksFailed is whether the provider did not give its list of banks.
	BanksFailed bool
	// Banks are the ones to choose from, by name.
	Banks []enablebanking.Bank
}

// handleSettings renders the Settings page, which only Javi can reach. It opens
// even if the provider fails or is slow, and says so.
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	v := settingsView{Chrome: chrome(r, settingsPath), ConnectingOn: s.banks != nil}
	if v.ConnectingOn {
		ctx, cancel := context.WithTimeout(r.Context(), providerTimeout)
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
	s.renderTemplate(w, http.StatusOK, "settings.html", v)
}
