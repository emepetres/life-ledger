package server

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
	"github.com/emepetres/life-ledger/internal/expense"
	"github.com/emepetres/life-ledger/internal/store"
)

// bankView is the view model of the Bank tab.
type bankView struct {
	Chrome chromeView
	// Accounts are every Bank account, with its last correct download.
	Accounts []accountView
	// Groups is one page of the Bank transactions, newest day first.
	Groups []bankDay
	// HasRecords tells an empty page from an empty tab.
	HasRecords bool
	Pager      pagerView
}

// bankDay is the Bank transactions booked on one day. It has no total: a transfer
// between two of Javi's accounts would distort it (ADR-0017).
type bankDay struct {
	Label, Rel string // as in dayGroup
	Rows       []bankRow
}

// bankRow is a Bank transaction as shown.
type bankRow struct {
	// Title is its text or, without one, the other party.
	Title string
	// Party is the other party, as "To Jane" or "From Jane". Empty if the bank does not
	// give it, or if it is the Title.
	Party    string
	Account  string
	Amount   string
	Received bool
}

// handleBank renders the Bank tab, which only Javi can reach. It needs no provider: it
// shows what is stored.
func (s *Server) handleBank(w http.ResponseWriter, r *http.Request) {
	v, err := s.bankPage(r.Context(), requestedPage(r))
	if err != nil {
		log.Printf("loading the Bank tab: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	v.Chrome = s.chrome(r, bankPath)
	s.renderTemplate(w, http.StatusOK, "bank.html", v)
}

// bankPage loads a page of the Bank tab, or the last one with records when that is past
// the end.
func (s *Server) bankPage(ctx context.Context, page int) (bankView, error) {
	now := s.now()
	oldest, hasRecords, err := s.store.OldestBankTransactionDate(ctx)
	if err != nil {
		return bankView{}, err
	}
	last := 1
	if hasRecords {
		last = pageOf(oldest, now)
	}
	page = min(page, last)
	transactions, err := s.store.ListBankTransactionsWindow(ctx, pageWindow(false, page, now))
	if err != nil {
		return bankView{}, err
	}
	// After the transactions, so that the account of each one is there.
	accounts, err := s.store.ListBankAccounts(ctx)
	if err != nil {
		return bankView{}, err
	}

	v := bankView{HasRecords: hasRecords, Pager: buildPager(bankPath, page, last, now)}
	labels := map[int64]string{}
	for _, a := range accounts {
		labels[a.ID] = a.Label()
		v.Accounts = append(v.Accounts, accountView{Label: a.Label(), Connected: a.Connected, DownloadedAt: downloadedAt(a, now)})
	}
	v.Groups = groupBankByDay(transactions, labels, now)
	return v, nil
}

// groupBankByDay splits Bank transactions, which come newest first, by day. labels names
// each Bank account.
func groupBankByDay(transactions []bank.Transaction, labels map[int64]string, now time.Time) []bankDay {
	var days []bankDay
	var current time.Time
	for _, t := range transactions {
		if len(days) == 0 || !t.BookingDate.Equal(current) {
			current = t.BookingDate
			days = append(days, bankDay{Label: dayLabel(current, now), Rel: relativeDay(current, now)})
		}
		day := &days[len(days)-1]
		day.Rows = append(day.Rows, buildBankRow(t, labels[t.AccountID]))
	}
	return days
}

func buildBankRow(t bank.Transaction, account string) bankRow {
	row := bankRow{
		Title:    strings.TrimSpace(t.Text),
		Account:  account,
		Amount:   formatMoney(t.Amount, t.Currency),
		Received: t.Direction == bank.Credit,
	}
	prefix, name, iban := "To ", t.CreditorName, t.CreditorIBAN
	if row.Received {
		prefix, name, iban = "From ", t.DebtorName, t.DebtorIBAN
	}
	if name == "" {
		name = iban
	}
	if name != "" {
		row.Party = prefix + name
	}
	if row.Title == "" {
		row.Title, row.Party = row.Party, ""
	}
	if row.Title == "" {
		row.Title = "No description"
	}
	return row
}

// formatMoney writes euros as the other tabs do, "€12.30", and any other currency with
// its code, "12.30 USD".
func formatMoney(amount int64, currency string) string {
	text := bank.FormatAmount(amount, currency)
	if currency == "EUR" {
		return "€" + text
	}
	return text + " " + currency
}

// rejectedName is a name and a tag for a Bank account that were not saved, as Javi typed
// them, and why.
type rejectedName struct {
	accountID       int64
	name, tag, text string
}

// handleNameBankAccount saves the name and the Account tag that Javi gives a Bank
// account. A tag that cannot be is a 422 back on Settings, with what he typed. No Expense
// or Income changes (ADR-0017).
func (s *Server) handleNameBankAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	rejected := rejectedName{accountID: id, name: r.PostFormValue("name"), tag: r.PostFormValue("tag")}
	tag, ok := expense.ParseTag(rejected.tag)
	if !ok {
		rejected.text = "A tag is one word, without spaces."
		s.renderSettingsWith(w, r, http.StatusUnprocessableEntity, "", &rejected)
		return
	}
	err := s.store.NameBankAccount(r.Context(), id, strings.Join(strings.Fields(rejected.name), " "), tag)
	if errors.Is(err, store.ErrTagTaken) {
		rejected.text = "Another Bank account already has the tag @" + tag + "."
		s.renderSettingsWith(w, r, http.StatusUnprocessableEntity, "", &rejected)
		return
	}
	if respondStoreErr(w, r, "naming Bank account", id, err) {
		return
	}
	http.Redirect(w, r, settingsPath+"?"+resultParam+"="+resultNamed, http.StatusSeeOther)
}
