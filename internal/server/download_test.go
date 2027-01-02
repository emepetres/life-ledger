package server_test

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
)

// payment is a made-up booked transaction of the provider, paid by the account.
func payment(reference, date, amount, text string) string {
	return fmt.Sprintf(`{"entry_reference":%q,"status":"BOOK","booking_date":%q,"credit_debit_indicator":"DBIT",
		"transaction_amount":{"amount":%q,"currency":"EUR"},"remittance_information":[%q]}`, reference, date, amount, text)
}

// fullTransaction has every field that the provider can give.
const fullTransaction = `{
	"entry_reference": "ref-1", "merchant_category_code": "5511",
	"transaction_amount": {"currency": "EUR", "amount": "90071992547409.93"},
	"creditor": {"name": "Jane Invented Doe", "postal_address": null},
	"creditor_account": {"iban": "ES00 0000 0000 0000 0000 1234"},
	"debtor": {"name": "Acme & Sons <Invented>"}, "debtor_account": {"iban": "FI0000000000000000"},
	"bank_transaction_code": {"description": "Transfer", "code": "12", "sub_code": "32"},
	"credit_debit_indicator": "CRDT", "status": "BOOK",
	"booking_date": "2026-01-03", "value_date": "2026-01-02", "transaction_date": "2026-01-01",
	"balance_after_transaction": {"currency": "EUR", "amount": "777.77"},
	"reference_number": "RF00INVENTED", "remittance_information": ["First line", "Second line"],
	"exchange_rate": {"unit_currency": "EUR", "exchange_rate": "1.0850", "extra": {"closingBalance": "777.77", "n": 1.10}},
	"note": null}`

// account is the stored Bank account of a.
func (b *bankFixture) account(t *testing.T, a fakeAccount) bank.Account {
	t.Helper()
	accounts, err := b.st.ListBankAccounts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range accounts {
		if got.IdentificationHash == a.hash {
			return got
		}
	}
	t.Fatalf("the Bank account %s is not stored", a.hash)
	return bank.Account{}
}

func (b *bankFixture) transactions(t *testing.T, a fakeAccount) []bank.Transaction {
	t.Helper()
	list, err := b.st.ListBankTransactions(t.Context(), b.account(t, a).ID)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// wantReferences checks which Bank transactions of a are stored, by date.
func (b *bankFixture) wantReferences(t *testing.T, a fakeAccount, want ...string) {
	t.Helper()
	var got []string
	for _, tx := range b.transactions(t, a) {
		got = append(got, tx.Reference)
	}
	if !slices.Equal(got, want) {
		t.Errorf("stored Bank transactions of %s: %q, want %q", a.hash, got, want)
	}
}

func (b *bankFixture) wantCovered(t *testing.T, a fakeAccount, want string) {
	t.Helper()
	got := ""
	if day := b.account(t, a).CoveredUntil; !day.IsZero() {
		got = day.Format("2006-01-02")
	}
	if got != want {
		t.Errorf("%s is covered until %q, want %q", a.hash, got, want)
	}
}

// download connects or renews Invented Bank and waits for its downloads.
func (b *bankFixture) download(t *testing.T, accounts ...fakeAccount) {
	t.Helper()
	wantIn(t, b.connect(t, "Invented Bank", accounts...), msgConnected)
	b.downloads.Wait()
}

// accountRow is the part of Settings about a.
func (b *bankFixture) accountRow(t *testing.T, a fakeAccount) string {
	t.Helper()
	_, page := getAs(t, b.javi, b.ts, "/settings")
	label := b.account(t, a).Label()
	_, row, ok := strings.Cut(page, "<span>"+label+"</span>")
	if !ok {
		t.Fatalf("Settings does not show %s; got:\n%s", label, page)
	}
	row, _, _ = strings.Cut(row, "</li>")
	return row
}

func (b *bankFixture) retry(t *testing.T, a fakeAccount) {
	t.Helper()
	resp, _ := do(t, b.javi, http.MethodPost, b.ts, fmt.Sprintf("/settings/bank/accounts/%d/retry", b.account(t, a).ID), url.Values{})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/settings" {
		t.Errorf("retrying: status %d to %q, want 303 to /settings", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// failing answers the page of a from fromPage on with an error.
func failing(a fakeAccount, fromPage int) func(http.ResponseWriter, *http.Request, string, int) bool {
	return func(w http.ResponseWriter, _ *http.Request, hash string, page int) bool {
		if hash != a.hash || page < fromPage {
			return false
		}
		fakeError(w, http.StatusBadGateway, "ASPSP_TIMEOUT")
		return true
	}
}

func TestConnectingAnswersAtOnceAndTheHistoryComesLater(t *testing.T) {
	b := newBankFixture(t)
	release := make(chan struct{})
	b.f.onPage = func(http.ResponseWriter, *http.Request, string, int) bool { <-release; return false }
	b.f.transactions = map[string][]string{everyday.hash: {payment("r1", "2026-02-01", "1.00", "coffee")}}

	page := b.connect(t, "Invented Bank", everyday)
	wantIn(t, page, msgConnected, "Downloading…")
	wantOut(t, page, "Download failed", "Retry", "Downloaded")
	b.wantReferences(t, everyday)

	close(release)
	b.downloads.Wait()
	b.wantReferences(t, everyday, "r1")
	row := b.accountRow(t, everyday)
	wantIn(t, row, "Downloaded 21 Jul 2026, 10:00")
	wantOut(t, row, "Downloading", "failed", "Retry", "missing")
}

func TestADownloadStoresEveryFieldButTheBalances(t *testing.T) {
	b := newBankFixture(t)
	b.f.transactions = map[string][]string{everyday.hash: {fullTransaction}}
	b.download(t, everyday)

	got := b.transactions(t, everyday)
	if len(got) != 1 {
		t.Fatalf("stored %d Bank transactions, want 1", len(got))
	}
	day := func(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }
	raw := got[0].Raw
	got[0].Raw = ""
	want := bank.Transaction{
		ID: got[0].ID, AccountID: b.account(t, everyday).ID,
		Reference: "ref-1", BookingDate: day(3), ValueDate: day(2), TransactionDate: day(1),
		Amount: 9007199254740993, Currency: "EUR", Direction: bank.Credit, Text: "First line\nSecond line",
		CreditorName: "Jane Invented Doe", CreditorIBAN: "ES0000000000000000001234",
		DebtorName: "Acme & Sons <Invented>", DebtorIBAN: "FI0000000000000000",
		BankCode: "12-32", ReferenceNumber: "RF00INVENTED", ExchangeRate: "1.0850",
	}
	if got[0] != want {
		t.Errorf("stored %+v\nwant   %+v", got[0], want)
	}
	wantIn(t, raw, `"merchant_category_code":"5511"`, `"note":null`, "Acme & Sons <Invented>", "1.10", "90071992547409.93")
	wantOut(t, strings.ToLower(raw), "balance", "777.77")
}

func TestOnlyBookedTransactionsFromTheFirstOf2026AreStored(t *testing.T) {
	b := newBankFixture(t)
	status := func(tx, s string) string { return strings.Replace(tx, `"BOOK"`, `"`+s+`"`, 1) }
	b.f.onPage = nil
	b.f.transactions = map[string][]string{everyday.hash: {
		payment("first-day", "2026-01-01", "1.00", "a"),
		status(payment("pending", "2026-03-01", "1.00", "b"), "PDNG"),
		strings.Replace(payment("no-date", "", "1.00", "c"), `"booking_date":""`, `"booking_date":null`, 1),
		payment("last", "2026-07-21", "1.00", "d"),
	}}
	logged := captureLog(t)
	b.download(t, everyday)
	b.wantReferences(t, everyday, "first-day", "last")
	// The one without a date is not lost in silence.
	wantIn(t, logged.String(), "1 left out")
	if reads := b.f.takeReads(); !slices.Equal(reads, []fakeRead{{everyday.hash, "2026-01-01", "default"}}) {
		t.Errorf("asked for %+v, want once from 1 January 2026", reads)
	}

	// A bank that gives more than it was asked for.
	b = newBankFixture(t)
	b.f.onPage = func(w http.ResponseWriter, _ *http.Request, _ string, _ int) bool {
		fmt.Fprintf(w, `{"transactions":[%s,%s]}`, payment("old", "2025-12-31", "1.00", "a"), payment("new", "2026-01-01", "1.00", "b"))
		return true
	}
	b.download(t, everyday)
	b.wantReferences(t, everyday, "new")
}

// The fake sends an empty page before each page with transactions.
func TestAFailedPageStoresNothingOfThatAccountOnly(t *testing.T) {
	b := newBankFixture(t)
	var history []string
	for i := range 5 {
		history = append(history, payment(fmt.Sprint("r", i), fmt.Sprintf("2026-02-0%d", i+1), "1.00", "coffee"))
	}
	b.f.transactions = map[string][]string{everyday.hash: history, savings.hash: history}
	b.f.onPage = failing(everyday, 4)
	b.download(t, everyday, savings)

	b.wantReferences(t, everyday)
	b.wantCovered(t, everyday, "")
	b.wantReferences(t, savings, "r0", "r1", "r2", "r3", "r4")
	b.wantCovered(t, savings, "2026-07-21")
	row := b.accountRow(t, everyday)
	wantIn(t, row, "Download failed", "Retry")
	wantOut(t, row, "Downloaded", "Downloading")
	wantOut(t, b.accountRow(t, savings), "failed", "Retry")

	b.f.set(func() { b.f.onPage = nil })
	b.retry(t, everyday)
	b.downloads.Wait()
	b.wantReferences(t, everyday, "r0", "r1", "r2", "r3", "r4")
	wantOut(t, b.accountRow(t, everyday), "failed", "Retry")

	// Only the first download is retried by hand.
	b.f.takeReads()
	b.retry(t, everyday)
	b.downloads.Wait()
	if reads := b.f.takeReads(); len(reads) != 0 {
		t.Errorf("a download that ended well was retried: %+v", reads)
	}
	if resp, _ := do(t, b.javi, http.MethodPost, b.ts, "/settings/bank/accounts/999/retry", url.Values{}); resp.StatusCode != http.StatusNotFound {
		t.Errorf("retrying an unknown account: status %d, want 404", resp.StatusCode)
	}
}

func TestAnAccountAlreadyCoveredAsksFromAWeekBeforeItsCoveredDay(t *testing.T) {
	b := newBankFixture(t)
	old := payment("r1", "2026-01-10", "1.00", "coffee")
	b.f.transactions = map[string][]string{everyday.hash: {old}}
	b.download(t, everyday)
	b.wantCovered(t, everyday, "2026-07-21")
	b.f.takeReads()

	// It has had no Bank transactions since January.
	b.clk.t = b.clk.t.AddDate(0, 0, 30)
	late := payment("r2", "2026-07-15", "2.00", "late")
	b.f.set(func() {
		b.f.transactions[everyday.hash] = []string{old, late, payment("r3", "2026-08-01", "3.00", "rent")}
	})
	b.download(t, everyday)
	if reads := b.f.takeReads(); !slices.Equal(reads, []fakeRead{{everyday.hash, "2026-07-14", "default"}}) {
		t.Errorf("asked for %+v, want once from 14 July", reads)
	}
	b.wantReferences(t, everyday, "r1", "r2", "r3")
	b.wantCovered(t, everyday, "2026-08-20")
	wantIn(t, b.accountRow(t, everyday), "Downloaded 20 Aug 2026, 10:00")

	// The covered day minus 7 never goes before the history.
	b = newBankFixture(t)
	b.clk.t = time.Date(2026, 1, 3, 10, 0, 0, 0, time.UTC)
	b.download(t, everyday)
	b.download(t, everyday)
	if reads := b.f.takeReads(); len(reads) != 2 || reads[1].from != "2026-01-01" {
		t.Errorf("asked for %+v, want from 1 January both times", reads)
	}
}

func TestReadingTheSameDaysAgainStoresNothingTwice(t *testing.T) {
	b := newBankFixture(t)
	coffee := payment("", "2026-07-20", "1.00", "coffee")
	b.f.transactions = map[string][]string{everyday.hash: {coffee, coffee, payment("r1", "2026-07-20", "5.00", "rent")}}
	b.download(t, everyday)
	b.download(t, everyday)
	b.wantReferences(t, everyday, "", "", "r1")

	// The bank corrects one: both stay, and the log says so without what they hold.
	logged := captureLog(t)
	b.f.set(func() {
		b.f.transactions[everyday.hash] = []string{coffee, coffee, payment("r1", "2026-07-20", "5.50", "rent")}
	})
	b.download(t, everyday)
	b.wantReferences(t, everyday, "", "", "r1", "r1")
	wantIn(t, logged.String(), "1 kept in doubt")
	wantOut(t, logged.String(), "r1", "rent", "5.5", "550")
}

func TestABankThatGivesOnlyTheLast90DaysLeavesAGapUntilRenewing(t *testing.T) {
	b := newBankFixture(t)
	all := []string{payment("r1", "2026-02-01", "1.00", "a"), payment("r2", "2026-06-01", "2.00", "b"), payment("r3", "2026-07-01", "3.00", "c")}
	b.f.transactions = map[string][]string{everyday.hash: all}
	b.f.limit = "2026-04-22"
	b.download(t, everyday)
	b.wantReferences(t, everyday, "r2", "r3")
	b.wantCovered(t, everyday, "")
	row := b.accountRow(t, everyday)
	wantIn(t, row, "Downloaded 21 Jul 2026", "Older days are missing")
	wantOut(t, row, "failed")

	// Just after signing in again, the bank gives it all.
	b.f.set(func() { b.f.limit = "" })
	b.download(t, everyday)
	b.wantReferences(t, everyday, "r1", "r2", "r3")
	b.wantCovered(t, everyday, "2026-07-21")
	wantOut(t, b.accountRow(t, everyday), "Older days are missing")

	// Months without the app leave a gap after the covered day.
	b.clk.t = b.clk.t.AddDate(0, 0, 200)
	b.f.set(func() {
		b.f.limit = "2026-11-08"
		b.f.transactions[everyday.hash] = append(all, payment("r4", "2026-08-15", "4.00", "d"), payment("r5", "2026-12-01", "5.00", "e"))
	})
	b.download(t, everyday)
	b.wantReferences(t, everyday, "r1", "r2", "r3", "r5")
	b.wantCovered(t, everyday, "2026-07-21")
	wantIn(t, b.accountRow(t, everyday), "Older days are missing")
	b.f.set(func() { b.f.limit = "" })
	b.download(t, everyday)
	b.wantReferences(t, everyday, "r1", "r2", "r3", "r4", "r5")
	b.wantCovered(t, everyday, "2027-02-06")
}

// The bank gives less than asked for, but what it gives reaches the covered day, so
// nothing is missing.
func TestAShorterPeriodThatReachesTheCoveredDayLeavesNoGap(t *testing.T) {
	b := newBankFixture(t)
	b.download(t, everyday)
	b.clk.t = b.clk.t.AddDate(0, 0, 88)
	b.f.set(func() {
		b.f.limit = "2026-07-19"
		b.f.transactions = map[string][]string{everyday.hash: {payment("r1", "2026-07-20", "1.00", "a")}}
	})
	b.download(t, everyday)
	b.wantReferences(t, everyday, "r1")
	b.wantCovered(t, everyday, "2026-10-17")
}

// Asking for days before an account was opened can be a general error.
func TestAnAccountOpenedAfterTheFirstOf2026IsDownloaded(t *testing.T) {
	b := newBankFixture(t)
	b.f.transactions = map[string][]string{everyday.hash: {payment("r1", "2026-05-01", "1.00", "a")}}
	b.f.onPage = func(w http.ResponseWriter, r *http.Request, _ string, _ int) bool {
		if r.URL.Query().Get("strategy") == "longest" {
			return false
		}
		fakeError(w, http.StatusBadRequest, "ASPSP_ERROR")
		return true
	}
	b.download(t, everyday)
	b.wantReferences(t, everyday, "r1")
	b.wantCovered(t, everyday, "")
}

func TestTheSameBankAccountIsNeverDownloadedTwiceAtOnce(t *testing.T) {
	b := newBankFixture(t)
	var now, most, total atomic.Int32
	entered, release := make(chan struct{}, 10), make(chan struct{})
	b.f.onPage = func(http.ResponseWriter, *http.Request, string, int) bool {
		most.Store(max(most.Load(), now.Add(1)))
		total.Add(1)
		entered <- struct{}{}
		<-release
		now.Add(-1)
		return false
	}
	b.f.oneSession = true
	b.connect(t, "Invented Bank", everyday)
	<-entered
	// Renewing ends the session of the download that is running, so it goes again with
	// the new one. Retrying meanwhile adds nothing.
	b.connect(t, "Invented Bank", everyday)
	b.retry(t, everyday)
	wantIn(t, b.accountRow(t, everyday), "Downloading…")
	close(release)
	b.downloads.Wait()
	if most.Load() != 1 || total.Load() != 2 {
		t.Errorf("%d downloads at once and %d in all, want 1 and 2", most.Load(), total.Load())
	}
	wantIn(t, b.accountRow(t, everyday), "Downloaded 21 Jul 2026")
	_, page := getAs(t, b.javi, b.ts, "/settings")
	wantIn(t, page, "Connected until")
}

// Stopping the app cuts a download at once and leaves nothing of it. After the restart
// it does not look as running, and can be retried.
func TestADownloadCutByARestartStoresNothingAndCanBeRetried(t *testing.T) {
	b := newBankFixture(t)
	b.f.transactions = map[string][]string{everyday.hash: {
		payment("r1", "2026-02-01", "1.00", "a"), payment("r2", "2026-02-02", "1.00", "b"), payment("r3", "2026-02-03", "1.00", "c")}}
	entered := make(chan struct{})
	b.f.onPage = func(_ http.ResponseWriter, r *http.Request, _ string, page int) bool {
		if page < 4 {
			return false
		}
		close(entered)
		<-r.Context().Done()
		return true
	}
	b.connect(t, "Invented Bank", everyday)
	<-entered
	start := time.Now()
	b.restart(t)
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("stopping took %v", took)
	}
	b.wantReferences(t, everyday)
	b.wantCovered(t, everyday, "")
	row := b.accountRow(t, everyday)
	wantIn(t, row, "Download failed", "Retry")
	wantOut(t, row, "Downloading")

	b.f.set(func() { b.f.onPage = nil })
	b.retry(t, everyday)
	b.downloads.Wait()
	b.wantReferences(t, everyday, "r1", "r2", "r3")
}

// Javi withdrew the permission at the bank: only signing in again helps.
func TestADownloadRefusedByTheBankEndsTheConnection(t *testing.T) {
	for _, code := range []string{"REVOKED_SESSION", "EXPIRED_SESSION", "CLOSED_SESSION", "SESSION_DOES_NOT_EXIST", "WRONG_SESSION_STATUS"} {
		t.Run(code, func(t *testing.T) {
			b := newBankFixture(t)
			b.f.onPage = func(w http.ResponseWriter, _ *http.Request, _ string, _ int) bool {
				fakeError(w, http.StatusUnauthorized, code)
				return true
			}
			b.download(t, everyday)
			row := b.accountRow(t, everyday)
			wantIn(t, row, "Download failed")
			wantOut(t, row, "Retry")
			_, page := getAs(t, b.javi, b.ts, "/settings")
			wantIn(t, page, "Ended")
			wantOut(t, page, "Connected until")
		})
	}
}

func TestDownloadsLogNoBankData(t *testing.T) {
	secrets := []string{"ref-1", "Jane", "Invented", "Acme", "First line", "0000000000001234", "FI00", "RF00", "9007199254740", "777.77",
		everyday.hash, "uid-", "session-", "code-of-", "key/"}
	quoted := strings.Join(secrets, " ")
	good := strings.ReplaceAll(fullTransaction, "\n", "")
	for name, tc := range map[string]struct {
		answer  func(w http.ResponseWriter)
		wantLog string
	}{
		"correct": {nil, "1 new"},
		"error": {func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprintf(w, `{"error":"ASPSP_RATE_LIMIT_EXCEEDED","message":%q,"detail":%q}`, quoted, quoted)
		}, "429 ASPSP_RATE_LIMIT_EXCEEDED"},
		"hangs up": {func(http.ResponseWriter) { panic(http.ErrAbortHandler) }, "calling the provider"},
		"not JSON": {func(w http.ResponseWriter) { fmt.Fprint(w, quoted) }, "unreadable"},
		"unreadable amount": {func(w http.ResponseWriter) {
			fmt.Fprintf(w, `{"transactions":[%s]}`, strings.Replace(good, "409.93", "409.9Jane", 1))
		}, "unreadable amount"},
		"unknown direction": {func(w http.ResponseWriter) {
			fmt.Fprintf(w, `{"transactions":[%s]}`, strings.Replace(good, "CRDT", "Jane", 1))
		}, "direction"},
		"a field of no kind": {func(w http.ResponseWriter) {
			fmt.Fprintf(w, `{"transactions":[%s]}`, strings.Replace(good, `"ref-1"`, `{"Jane":"ref-1"}`, 1))
		}, "unreadable transaction"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBankFixture(t)
			b.f.transactions = map[string][]string{everyday.hash: {fullTransaction}}
			b.f.onPage = func(w http.ResponseWriter, _ *http.Request, _ string, page int) bool {
				if tc.answer == nil || page == 1 {
					return false
				}
				tc.answer(w)
				return true
			}
			logged := captureLog(t)
			b.download(t, everyday)
			wantIn(t, logged.String(), tc.wantLog)
			wantOut(t, logged.String(), secrets...)
			if tc.answer != nil {
				wantIn(t, b.accountRow(t, everyday), "Download failed")
			}
		})
	}
}

// A Bank transaction is neither an Expense nor an Income.
func TestBankTransactionsChangeNoTotals(t *testing.T) {
	b := newBankFixture(t)
	do(t, b.javi, http.MethodPost, b.ts, "/add", url.Values{"raw": {"9 desayuno"}})
	addShared(t, b.javi, b.ts, "30 cena")
	_, home := getAs(t, b.javi, b.ts, "/")
	_, shared := getAs(t, b.javi, b.ts, "/shared")

	b.f.transactions = map[string][]string{everyday.hash: {payment("r1", "2026-07-21", "500.00", "rent")}}
	b.download(t, everyday)
	b.wantReferences(t, everyday, "r1")
	if _, after := getAs(t, b.javi, b.ts, "/"); after != home {
		t.Errorf("Expenses changed:\n%s\nwas\n%s", after, home)
	}
	if _, after := getAs(t, b.javi, b.ts, "/shared"); after != shared {
		t.Errorf("Shared changed:\n%s\nwas\n%s", after, shared)
	}
}
