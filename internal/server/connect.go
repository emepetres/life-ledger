package server

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
	"github.com/emepetres/life-ledger/internal/enablebanking"
)

// BankProvider is what the server needs from the provider that reads Bank accounts
// (ADR-0017). Its errors must be safe to log.
type BankProvider interface {
	Banks(ctx context.Context, country string) ([]enablebanking.Bank, error)
	StartAuthorization(ctx context.Context, a enablebanking.Authorization) (signInURL string, err error)
	Authorize(ctx context.Context, code string) (enablebanking.Session, error)
}

// WithBankProvider turns the bank features on. publicURL is the address the app is
// reached at, for the bank to send Javi back to. Without this option, Settings says
// that connecting is off.
func WithBankProvider(p BankProvider, publicURL string) Option {
	return func(s *Server) {
		s.banks = p
		s.bankReturnURL = strings.TrimSuffix(publicURL, "/") + bankReturnPath
	}
}

// bankCountry is the country whose banks are offered.
const bankCountry = "ES"

// The calls to the provider inside a web request, which is itself cut at 15 seconds.
// A connection that cannot start takes two of them: starting, and then the list of
// banks for the page that says so.
const (
	listBanksTimeout = 5 * time.Second
	startTimeout     = 8 * time.Second
	// authorizeTimeout is the longest, as a code works only once.
	authorizeTimeout = 10 * time.Second
)

// permissionMargin is how much before the bank's limit a permission ends, so that a small
// difference between the clocks does not take it past the limit.
const permissionMargin = 5 * time.Minute

// resultParam tells Settings, in its address, how what Javi did there went.
const resultParam = "result"

// The ways in which connecting a bank can end.
const (
	resultConnected   = "connected"
	resultRefused     = "refused"
	resultCancelled   = "cancelled"
	resultBankError   = "bank-error"
	resultRejected    = "rejected"
	resultNoAccounts  = "no-accounts"
	resultNotStored   = "not-stored"
	resultNotStarted  = "not-started"
	resultUnknownBank = "unknown-bank"
)

// resultNamed is that the name and the tag of a Bank account were saved.
const resultNamed = "named"

// settingsNotice is a message at the top of Settings.
type settingsNotice struct {
	Text string
	Good bool
}

// settingsNotices is the message of each result.
var settingsNotices = map[string]settingsNotice{
	resultConnected:   {Text: "The bank is connected. Its history is downloading: reload this page to see how it goes.", Good: true},
	resultRefused:     {Text: "That sign-in is no longer valid, so nothing was connected. Start again from here."},
	resultCancelled:   {Text: "You cancelled at the bank, so nothing was connected."},
	resultBankError:   {Text: "The bank reported a problem, so nothing was connected. Try again later."},
	resultRejected:    {Text: "The bank provider didn't accept the sign-in, so nothing was connected. Try again."},
	resultNoAccounts:  {Text: "The bank gave no accounts, so nothing was connected. Link your accounts first in the provider's control panel, and then connect the bank here."},
	resultNotStored:   {Text: "The connection couldn't be stored. Try again."},
	resultNotStarted:  {Text: "The sign-in couldn't start: the bank provider failed or took too long. Try again later."},
	resultUnknownBank: {Text: "Choose a bank from the list."},
	resultNamed:       {Text: "Saved.", Good: true},
}

// handleConnectBank sends Javi to sign in at the bank that the form names. Connecting
// and renewing are the same. If it cannot start, it is a 422 back on Settings.
func (s *Server) handleConnectBank(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if s.banks == nil {
		// Settings says itself that connecting is off.
		s.renderSettings(w, r, http.StatusUnprocessableEntity, "")
		return
	}
	signInURL, failure := s.startSignIn(r.Context(), r.PostFormValue("bank"), r.PostFormValue("country"))
	if failure != "" {
		s.renderSettings(w, r, http.StatusUnprocessableEntity, failure)
		return
	}
	http.Redirect(w, r, signInURL, http.StatusSeeOther)
}

// startSignIn asks the provider for the address to sign in at a bank, for as long as
// the bank allows. If it cannot, it returns the result to show.
func (s *Server) startSignIn(ctx context.Context, name, country string) (signInURL, failure string) {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	banks, err := s.banks.Banks(ctx, country)
	if err != nil {
		log.Printf("listing the banks to connect one: %v", err)
		return "", resultNotStarted
	}
	i := slices.IndexFunc(banks, func(b enablebanking.Bank) bool { return b.Name == name && b.Country == country })
	if i < 0 {
		return "", resultUnknownBank
	}

	now := s.now()
	state := s.signIns.add(signIn{bank: name, country: country, startedAt: now})
	signInURL, err = s.banks.StartAuthorization(ctx, enablebanking.Authorization{
		Bank:       name,
		Country:    country,
		ValidUntil: now.Add(time.Duration(banks[i].MaxConsentSeconds)*time.Second - permissionMargin),
		State:      state,
		ReturnURL:  s.bankReturnURL,
	})
	if err != nil {
		log.Printf("starting a sign-in at a bank: %v", err)
		if isNoAccounts(err) {
			return "", resultNoAccounts
		}
		return "", resultNotStarted
	}
	return signInURL, ""
}

// handleBankReturn is where the bank sends Javi back. Whatever happens, it goes on to
// Settings, so that the code does not stay in the address.
func (s *Server) handleBankReturn(w http.ResponseWriter, r *http.Request) {
	result := s.finishSignIn(r.Context(), r.URL.Query())
	http.Redirect(w, r, settingsPath+"?"+resultParam+"="+result, http.StatusSeeOther)
}

// finishSignIn stores the Bank connection that Javi comes back with, and returns how it
// went. It logs nothing of what the bank sends.
func (s *Server) finishSignIn(ctx context.Context, query url.Values) (result string) {
	// The state goes first: without one that the app made, nothing else counts.
	started, ok := s.signIns.take(query.Get("state"), s.now())
	if !ok || s.banks == nil {
		log.Printf("refused a return from a bank: its state is unknown, used or too old")
		return resultRefused
	}
	code := query.Get("code")
	switch {
	case query.Get("error") == "access_denied":
		return resultCancelled
	case query.Get("error") != "" || code == "":
		log.Printf("a bank sent Javi back with an error")
		return resultBankError
	}

	// Go on even if Javi closes the page: the code works only once.
	ctx = context.WithoutCancel(ctx)
	authorizeCtx, cancel := context.WithTimeout(ctx, authorizeTimeout)
	defer cancel()
	session, err := s.banks.Authorize(authorizeCtx, code)
	if err != nil {
		log.Printf("finishing a sign-in at a bank: %v", err)
		if isNoAccounts(err) {
			return resultNoAccounts
		}
		return resultRejected
	}
	if len(session.Accounts) == 0 {
		return resultNoAccounts
	}

	connection := bank.Connection{
		Bank:       started.bank,
		Country:    started.country,
		SessionID:  session.ID,
		ValidUntil: session.ValidUntil,
	}
	var accounts []bank.Account
	for _, a := range session.Accounts {
		accounts = append(accounts, bank.Account{
			IdentificationHash: a.IdentificationHash,
			UID:                a.UID,
			IBAN:               a.IBAN,
			Currency:           a.Currency,
		})
	}
	if err := s.store.SaveBankConnection(ctx, connection, accounts); err != nil {
		log.Printf("storing a bank connection: %v", err)
		return resultNotStored
	}
	s.downloadAfterSignIn(ctx, session)
	return resultConnected
}

// isNoAccounts reports whether the provider failed because no account is linked in its
// control panel.
func isNoAccounts(err error) bool {
	var e *enablebanking.Error
	return errors.As(err, &e) && e.Code == enablebanking.CodeNoAccounts
}

// signInLife is how long Javi has to sign in at the bank and come back.
const signInLife = 30 * time.Minute

// signIn is a sign-in that was started at a bank.
type signIn struct {
	bank, country string
	startedAt     time.Time
}

func (i signIn) tooOld(now time.Time) bool { return now.Sub(i.startedAt) > signInLife }

// signIns remembers, by their random state, the sign-ins that were started, so that
// only a return that the app asked for is accepted, and only once. They are only in
// memory: after a restart, Javi starts again. The zero value is ready to use.
type signIns struct {
	mu      sync.Mutex
	byState map[string]signIn
}

// add remembers i, forgets the ones too old by then, and returns the new state.
func (p *signIns) add(i signIn) (state string) {
	state = rand.Text()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.byState == nil {
		p.byState = map[string]signIn{}
	}
	for st, old := range p.byState {
		if old.tooOld(i.startedAt) {
			delete(p.byState, st)
		}
	}
	p.byState[state] = i
	return state
}

// take returns the sign-in of state and forgets it. It is not ok if the state is
// unknown, was used, or is too old.
func (p *signIns) take(state string, now time.Time) (i signIn, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i, ok = p.byState[state]
	delete(p.byState, state)
	return i, ok && !i.tooOld(now)
}
