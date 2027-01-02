package server_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
	"github.com/emepetres/life-ledger/internal/store"
)

// bankTab is the app without the provider's configuration, over two banks that were
// connected before, and Javi signed in. Carla is as(t, b.ts, carlaPassword).
type bankTab struct {
	ts   *httptest.Server
	st   *store.Store
	javi *http.Client
	// ids are the Bank accounts, by their hash: "one", "two" and "gone", which the bank
	// no longer gives.
	ids map[string]int64
}

func newBankTab(t *testing.T) *bankTab {
	t.Helper()
	ts, st := newTwoUserServer(t)
	b := &bankTab{ts: ts, st: st, javi: as(t, ts, javiPassword), ids: map[string]int64{}}
	connect := func(name string, accounts ...bank.Account) {
		c := bank.Connection{Bank: name, Country: "ES", SessionID: "s", ValidUntil: testToday.AddDate(0, 6, 0)}
		if err := st.SaveBankConnection(t.Context(), c, accounts); err != nil {
			t.Fatal(err)
		}
	}
	one := bank.Account{IdentificationHash: "one", UID: "u1", IBAN: "ES0000000000000000001234", Currency: "EUR"}
	connect("Invented Bank", one, bank.Account{IdentificationHash: "gone", UID: "u3", IBAN: "ES0000000000000000009999", Currency: "EUR"})
	connect("Invented Bank", one)
	connect("Made-up Savings", bank.Account{IdentificationHash: "two", UID: "u2", IBAN: "ES0000000000000000005678", Currency: "EUR"})
	for _, a := range b.accounts(t) {
		b.ids[a.IdentificationHash] = a.ID
	}
	return b
}

func (b *bankTab) accounts(t *testing.T) []bank.Account {
	t.Helper()
	list, err := b.st.ListBankAccounts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// spent is a made-up Bank transaction of 12.30 EUR.
func spent(ago int, text string) bank.Transaction {
	return bank.Transaction{BookingDate: daysAgo(ago), Amount: 1230, Currency: "EUR", Direction: bank.Debit, Text: text, Raw: "{}"}
}

// store is a correct download of account, at ten today.
func (b *bankTab) store(t *testing.T, account string, list ...bank.Transaction) {
	t.Helper()
	d := store.BankDownload{AccountID: b.ids[account], At: testToday.Add(10 * time.Hour), CoveredUntil: testToday, Transactions: list}
	if _, _, err := b.st.SaveBankDownload(t.Context(), d); err != nil {
		t.Fatal(err)
	}
}

func (b *bankTab) page(t *testing.T, path string) string {
	t.Helper()
	resp, body := getAs(t, b.javi, b.ts, path)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status %d, want 200", path, resp.StatusCode)
	}
	return body
}

// row is the row of the list whose title is title.
func (b *bankTab) row(t *testing.T, title string) string {
	t.Helper()
	for _, row := range strings.Split(b.page(t, "/bank"), `<div class="row`)[1:] {
		if strings.Contains(row, `<div class="d">`+title+`</div>`) {
			return row
		}
	}
	t.Fatalf("the Bank tab has no row %q", title)
	return ""
}

func (b *bankTab) name(t *testing.T, account, name, tag string) (*http.Response, string) {
	t.Helper()
	return do(t, b.javi, http.MethodPost, b.ts, fmt.Sprintf("/settings/bank/accounts/%d", b.ids[account]), url.Values{"name": {name}, "tag": {tag}})
}

func (b *bankTab) mustName(t *testing.T, account, name, tag string) {
	t.Helper()
	resp, body := b.name(t, account, name, tag)
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/settings") {
		t.Fatalf("naming %s %q, %q: status %d to %q, want 303 to Settings; got:\n%s", account, name, tag, resp.StatusCode, resp.Header.Get("Location"), body)
	}
}

func TestBankTabListsEveryBankAccountByDay(t *testing.T) {
	b := newBankTab(t)
	b.store(t, "gone", spent(1, "from-gone"), spent(0, "gone-today"))
	b.store(t, "one", spent(2, "from-one"), spent(0, "one-today"))
	b.store(t, "two", spent(1, "from-two"))

	page := b.page(t, "/bank")
	wantIn(t, page, "<title>Bank · Life Ledger</title>", `<a href="/bank" class="active" aria-current="page">Bank</a>`)
	last := -1
	for _, want := range []string{"<b>Today</b>Tue 21 Jul", "one-today", "gone-today", "<b>Yesterday</b>Mon 20 Jul", "from-two", "from-gone", "Sun 19 Jul", "from-one"} {
		at := strings.Index(page, want)
		if at <= last {
			t.Errorf("%q is missing or out of order; got:\n%s", want, page)
		}
		last = at
	}
	if n := strings.Count(page, `class="dayhead"`); n != 3 {
		t.Errorf("%d day headers, want 3", n)
	}
	wantIn(t, b.row(t, "from-gone"), "Invented Bank ··9999", "€12.30")
	wantIn(t, b.row(t, "from-two"), "Made-up Savings ··5678")

	// Read-only, and without day totals.
	wantOut(t, page, `class="tot"`, "€24.60", "/edit/", "/delete/", "/payback/", `aria-label="Edit"`, `aria-label="Delete"`)
	if n := strings.Count(page, "<form"); n != 1 {
		t.Errorf("the tab has %d forms, want only the one to log out", n)
	}
}

func TestBankTabPagesAsExpenses(t *testing.T) {
	b := newBankTab(t)
	b.store(t, "one", spent(-3, "rec-future"), spent(59, "rec-59"), spent(119, "rec-119"))
	b.store(t, "two", spent(60, "rec-60"), spent(120, "rec-120"))

	p1 := b.page(t, "/bank")
	wantIn(t, p1, "rec-future", "rec-59", olderLabel, `href="/bank?page=2#list"`, `id="list"`, "23 May – 21 Jul 2026")
	wantOut(t, p1, "rec-60", "rec-119", "rec-120", newerLabel)
	p2 := b.page(t, "/bank?page=2")
	wantIn(t, p2, "rec-60", "rec-119", `href="/bank#list"`, `href="/bank?page=3#list"`, "24 Mar – 22 May 2026")
	wantOut(t, p2, "rec-future", "rec-59", "rec-120")
	p3 := b.page(t, "/bank?page=3")
	wantIn(t, p3, "rec-120", `href="/bank?page=2#list"`)
	wantOut(t, p3, "rec-119", olderLabel)
	for _, past := range []string{"4", "999", "99999999999999999999"} {
		if b.page(t, "/bank?page="+past) != p3 {
			t.Errorf("page %s is not the last one", past)
		}
	}
	for _, bad := range []string{"0", "-1", "x"} {
		if b.page(t, "/bank?page="+bad) != p1 {
			t.Errorf("page %s is not the first one", bad)
		}
	}
}

func TestBankTabRowsAreReadableWithWhatTheBankGives(t *testing.T) {
	b := newBankTab(t)
	with := func(text string, change func(*bank.Transaction)) bank.Transaction {
		tx := spent(0, text)
		change(&tx)
		return tx
	}
	b.store(t, "one",
		with("Rent", func(tx *bank.Transaction) { tx.CreditorName, tx.DebtorName = "Jane <Invented>", "Javi" }),
		with("Salary", func(tx *bank.Transaction) {
			tx.Direction, tx.CreditorName, tx.DebtorName = bank.Credit, "Javi", "Acme Invented"
		}),
		with("Only an IBAN", func(tx *bank.Transaction) { tx.CreditorIBAN = "ES77INVENTED" }),
		with("", func(tx *bank.Transaction) { tx.CreditorName = "Invented Shop" }),
		with("", func(tx *bank.Transaction) { tx.Amount = 5 }),
		with("Abroad", func(tx *bank.Transaction) { tx.Currency = "USD" }),
		with("No cents", func(tx *bank.Transaction) { tx.Amount, tx.Currency = 1500, "JPY" }),
		with("Huge", func(tx *bank.Transaction) { tx.Amount = 9007199254740993 }),
	)
	rent := b.row(t, "Rent")
	wantIn(t, rent, "To Jane &lt;Invented&gt;", "€12.30")
	wantOut(t, rent, "Javi", "income")
	salary := b.row(t, "Salary")
	wantIn(t, salary, "From Acme Invented", "€12.30")
	wantOut(t, salary, "Javi")
	if !strings.HasPrefix(salary, " income") {
		t.Errorf("money received looks like money spent: %s", salary)
	}
	wantIn(t, b.row(t, "Only an IBAN"), "To ES77INVENTED")
	wantIn(t, b.row(t, "To Invented Shop"), "€12.30")
	wantIn(t, b.row(t, "No description"), "€0.05")
	wantIn(t, b.row(t, "Abroad"), "12.30 USD")
	wantOut(t, b.row(t, "Abroad"), "€", "To ", "From ")
	wantIn(t, b.row(t, "No cents"), "1500 JPY")
	wantIn(t, b.row(t, "Huge"), "€90071992547409.93")
}

func TestBankTabSaysWhenEachBankAccountWasDownloaded(t *testing.T) {
	b := newBankTab(t)
	b.store(t, "one", spent(0, "coffee"))
	_, freshness, _ := strings.Cut(b.page(t, "/bank"), `aria-label="Last downloads"`)
	freshness, _, _ = strings.Cut(freshness, "</ul>")
	items := strings.Split(freshness, "<li>")[1:]
	if len(items) != 3 {
		t.Fatalf("%d Bank accounts, want 3; got:\n%s", len(items), freshness)
	}
	for _, item := range items {
		switch {
		case strings.Contains(item, "Invented Bank ··1234"):
			wantIn(t, item, "Downloaded 21 Jul 2026, 10:00")
			wantOut(t, item, "Not connected")
		case strings.Contains(item, "Invented Bank ··9999"):
			wantIn(t, item, "Not connected", "Not downloaded yet")
		default:
			wantIn(t, item, "Made-up Savings ··5678", "Not downloaded yet")
		}
	}
	// A failure after it does not hide the last correct one.
	if err := b.st.FailBankDownload(t.Context(), b.ids["one"], "ASPSP_TIMEOUT"); err != nil {
		t.Fatal(err)
	}
	wantIn(t, b.page(t, "/bank"), "21 Jul 2026, 10:00")
}

func TestAnEmptyBankTabSendsJaviToSettings(t *testing.T) {
	const none, period = "No Bank transactions yet.", "No Bank transactions in this period."
	ts, _ := newTwoUserServer(t)
	_, page := getAs(t, as(t, ts, javiPassword), ts, "/bank")
	_, list, _ := strings.Cut(page, `id="list"`)
	wantIn(t, list, none, `<a href="/settings">`)
	wantOut(t, page, period)

	b := newBankTab(t)
	b.store(t, "one", spent(70, "old"))
	page = b.page(t, "/bank")
	wantIn(t, page, period, olderLabel)
	wantOut(t, page, none)
}

func TestRowsNameTheBankAccountByTagThenNameThenDigits(t *testing.T) {
	b := newBankTab(t)
	b.store(t, "one", spent(0, "coffee"))
	wantIn(t, b.row(t, "coffee"), ">Invented Bank ··1234<")
	b.mustName(t, "one", "  Joint   account ", "")
	wantIn(t, b.row(t, "coffee"), ">Joint account<")
	for _, typed := range []string{"home", "@home", " @home "} {
		b.mustName(t, "one", "Joint account", typed)
		wantIn(t, b.row(t, "coffee"), ">@home<")
		wantIn(t, b.page(t, "/settings"), `value="Joint account"`, `value="@home"`)
	}
	b.mustName(t, "one", "", "")
	wantIn(t, b.row(t, "coffee"), ">Invented Bank ··1234<")

	// An account no longer connected can be named too.
	b.mustName(t, "gone", "", "old")
	wantIn(t, b.page(t, "/bank"), ">@old<")

	resp, _ := b.name(t, "one", "Joint account", "home")
	_, page := getAs(t, b.javi, b.ts, resp.Header.Get("Location"))
	wantIn(t, page, "Saved.")
}

func TestABankAccountTagIsRefusedWithAMessage(t *testing.T) {
	b := newBankTab(t)
	b.mustName(t, "one", "Joint", "Ñandú")
	b.mustName(t, "two", "Savings", "work")
	before := b.accounts(t)
	for tag, message := range map[string]string{
		"@ñandú":      "Another Bank account already has the tag @ñandú.",
		"ÑANDÚ":       "Another Bank account already has the tag @ÑANDÚ.",
		"my tag":      "A tag is one word, without spaces.",
		"@":           "A tag is one word, without spaces.",
		"@home @work": "A tag is one word, without spaces.",
	} {
		resp, page := b.name(t, "two", "New & name", tag)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("tag %q: status %d, want 422", tag, resp.StatusCode)
		}
		// What he typed stays in the form.
		wantIn(t, page, message, `value="New &amp; name"`, `value="`+tag+`"`, `aria-invalid="true"`, "<details open>")
	}
	if after := b.accounts(t); !reflect.DeepEqual(after, before) {
		t.Errorf("a refused tag changed the Bank accounts:\n%+v\nwant\n%+v", after, before)
	}
	b.mustName(t, "one", "Joint", "ÑANDÚ") // its own

	b.ids["unknown"] = 999
	if resp, _ := b.name(t, "unknown", "x", "y"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("naming an unknown account: status %d, want 404", resp.StatusCode)
	}
}

func TestBankAccountTagsChangeNothingInTheLedger(t *testing.T) {
	b := newBankTab(t)
	b.mustName(t, "one", "", "home")
	for _, line := range []string{"9 desayuno @home", "+5 sold @Home", "7 bus @never-seen"} {
		if resp, _ := do(t, b.javi, http.MethodPost, b.ts, "/add", url.Values{"raw": {line}}); resp.StatusCode != http.StatusSeeOther {
			t.Errorf("adding %q: status %d, want 303", line, resp.StatusCode)
		}
	}
	if resp := addShared(t, b.javi, b.ts, "30 cena @whatever"); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("adding a shared expense: status %d, want 303", resp.StatusCode)
	}
	incomes := func() any {
		list, err := b.st.ListIncomes(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	expensesBefore, incomesBefore := listExpenses(t, b.st), incomes()
	b.mustName(t, "one", "", "work")
	b.mustName(t, "one", "", "")
	if after := listExpenses(t, b.st); !reflect.DeepEqual(after, expensesBefore) {
		t.Errorf("the Expenses changed: %+v, want %+v", after, expensesBefore)
	}
	if after := incomes(); !reflect.DeepEqual(after, incomesBefore) {
		t.Errorf("the Incomes changed: %+v, want %+v", after, incomesBefore)
	}
}

func TestCarlaHasNoBankTab(t *testing.T) {
	b := newBankTab(t)
	b.store(t, "one", spent(0, "coffee"))
	carla := as(t, b.ts, carlaPassword)
	if resp, _ := getAs(t, carla, b.ts, "/bank"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /bank as Carla: status %d, want 404", resp.StatusCode)
	}
	before := b.accounts(t)
	path := fmt.Sprintf("/settings/bank/accounts/%d", b.ids["one"])
	if resp, _ := do(t, carla, http.MethodPost, b.ts, path, url.Values{"name": {"hers"}, "tag": {"hers"}}); resp.StatusCode != http.StatusNotFound {
		t.Errorf("POST %s as Carla: status %d, want 404", path, resp.StatusCode)
	}
	if after := b.accounts(t); !reflect.DeepEqual(after, before) {
		t.Errorf("Carla changed a Bank account: %+v", after)
	}
	_, page := getAs(t, carla, b.ts, "/shared")
	wantOut(t, page, "/bank", "Bank", "coffee")
	wantIn(t, b.page(t, "/"), `<a href="/bank">Bank</a>`)
}
