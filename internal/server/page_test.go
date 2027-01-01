package server_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emepetres/life-ledger/internal/expense"
	"github.com/emepetres/life-ledger/internal/store"
)

// testToday is 2026-07-21, so page 1 starts on 23 May 2026 (59 days ago), page 2
// covers 24 Mar – 22 May 2026 and page 3 23 Jan – 23 Mar 2026.

func daysAgo(n int) time.Time { return testToday.AddDate(0, 0, -n) }

func seedExpense(t *testing.T, st *store.Store, ago int, desc string, shared bool) int64 {
	t.Helper()
	e := expense.NewExpense(daysAgo(ago), 1000, desc, nil, shared, desc)
	if err := st.Create(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	return e.ID
}

func seedIncome(t *testing.T, st *store.Store, ago int, desc string, linked *int64, settlement bool) int64 {
	t.Helper()
	i := expense.NewIncome(daysAgo(ago), 400, desc, nil, linked, desc)
	i.Settlement = settlement
	if err := st.CreateIncome(context.Background(), i); err != nil {
		t.Fatal(err)
	}
	return i.ID
}

func seedForgiveness(t *testing.T, st *store.Store, ago, amount int) int64 {
	t.Helper()
	f := expense.NewForgiveness(daysAgo(ago), amount)
	if err := st.CreateForgiveness(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	return f.ID
}

func wantIn(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Errorf("page should contain %q; got:\n%s", w, body)
		}
	}
}

func wantOut(t *testing.T, body string, unwanted ...string) {
	t.Helper()
	for _, w := range unwanted {
		if strings.Contains(body, w) {
			t.Errorf("page should not contain %q; got:\n%s", w, body)
		}
	}
}

const (
	newerLabel = "← Newer"
	olderLabel = "Older →"
)

// The window edges: 59 days ago is still page 1, 60 is page 2, and the future
// stays on page 1. The same rule holds in both tabs.
func TestPageWindowEdges(t *testing.T) {
	for _, tab := range []struct {
		path   string
		shared bool
	}{{"/", false}, {"/shared", true}} {
		t.Run(tab.path, func(t *testing.T) {
			ts, st := newTwoUserServer(t)
			javi := as(t, ts, javiPassword)
			seedExpense(t, st, -3, "rec-future", tab.shared)
			seedExpense(t, st, 59, "rec-59", tab.shared)
			seedExpense(t, st, 60, "rec-60", tab.shared)
			seedExpense(t, st, 119, "rec-119", tab.shared)
			seedExpense(t, st, 120, "rec-120", tab.shared)

			_, p1 := getAs(t, javi, ts, tab.path)
			wantIn(t, p1, "rec-future", "rec-59", olderLabel, `href="`+tab.path+`?page=2#list"`, `id="list"`, "23 May – 21 Jul 2026")
			wantOut(t, p1, "rec-60", "rec-119", "rec-120", newerLabel)

			_, p2 := getAs(t, javi, ts, tab.path+"?page=2")
			wantIn(t, p2, "rec-60", "rec-119", newerLabel, `href="`+tab.path+`#list"`, olderLabel, `href="`+tab.path+`?page=3#list"`, "24 Mar – 22 May 2026")
			wantOut(t, p2, "rec-future", "rec-59", "rec-120")

			_, p3 := getAs(t, javi, ts, tab.path+"?page=3")
			wantIn(t, p3, "rec-120", newerLabel, `href="`+tab.path+`?page=2#list"`)
			wantOut(t, p3, "rec-119", olderLabel)
		})
	}
}

// The Shared tab pages its Settlements and Forgivenesses too, for both users.
func TestSharedTabPagesEveryKindForBothUsers(t *testing.T) {
	ts, st := newTwoUserServer(t)
	seedExpense(t, st, 1, "paella", true)
	seedIncome(t, st, 70, "transfer", nil, true)
	seedForgiveness(t, st, 80, 100)
	for _, pw := range []string{javiPassword, carlaPassword} {
		c := as(t, ts, pw)
		_, p1 := getAs(t, c, ts, "/shared")
		wantIn(t, p1, "paella", olderLabel)
		wantOut(t, p1, "transfer", "Javi forgave")
		_, p2 := getAs(t, c, ts, "/shared?page=2")
		wantIn(t, p2, "transfer", "Javi forgave", newerLabel)
		wantOut(t, p2, "paella", olderLabel)
	}
}

// A Payback is shown inside its Expense, on the Expense's page, and still nets it.
func TestRecentPaybackShowsOnItsExpensesPage(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	seedExpense(t, st, 0, "coffee", false)
	id := seedExpense(t, st, 75, "team lunch", false)
	seedIncome(t, st, 0, "bob pays back", &id, false)

	_, p1 := getAs(t, javi, ts, "/")
	wantIn(t, p1, "coffee")
	wantOut(t, p1, "bob pays back", "team lunch")
	_, p2 := getAs(t, javi, ts, "/?page=2")
	wantIn(t, p2, "team lunch", "bob pays back", `<span class="netbig">€6.00</span>`)
}

// The Shared balance covers the whole history on every page.
func TestSharedBalanceIsTheSameOnEveryPage(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	seedExpense(t, st, 0, "recent", true)
	old := seedExpense(t, st, 70, "old", true)
	seedIncome(t, st, 0, "payback", &old, false)
	seedExpense(t, st, 130, "older", true)
	seedForgiveness(t, st, 200, 100)
	// Halves: 5 + (10-4)/2 + 5 = 13, less the 1 forgiven.
	for _, path := range []string{"/shared", "/shared?page=2", "/shared?page=3", "/shared?page=4"} {
		_, body := getAs(t, javi, ts, path)
		wantIn(t, body, `aria-label="Carla owes Javi €12.00"`)
	}
}

func TestInvalidPageShowsPageOneAndTooHighTheLast(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	seedExpense(t, st, 1, "recent", false)
	seedExpense(t, st, 130, "oldest", false)
	for page, want := range map[string]string{
		"abc": "recent", "": "recent", "0": "recent", "-1": "recent", "1.5": "recent", "1": "recent",
		"-99999999999999999999": "recent",
		"3":                     "oldest", "4": "oldest", "9223372036854775807": "oldest", "99999999999999999999": "oldest",
	} {
		resp, body := getAs(t, javi, ts, "/?page="+page)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("page %q: status %d", page, resp.StatusCode)
		}
		for _, name := range []string{"recent", "oldest"} {
			if got := strings.Contains(body, name); got != (name == want) {
				t.Errorf("page %q: contains %q = %v, want only %q", page, name, got, want)
			}
		}
	}
}

// An empty page between two with records says so and keeps both buttons; so does
// an empty page 1. "No expenses yet" is kept for a tab without any record.
func TestEmptyPageKeepsItsButtons(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)

	_, body := getAs(t, javi, ts, "/")
	wantIn(t, body, "No expenses yet")
	wantOut(t, body, "No expenses in this period", newerLabel, olderLabel, `class="pager"`)

	seedExpense(t, st, 130, "oldest", false)
	_, body = getAs(t, javi, ts, "/")
	wantIn(t, body, "No expenses in this period", olderLabel)
	wantOut(t, body, "No expenses yet", newerLabel)
	_, body = getAs(t, javi, ts, "/?page=2")
	wantIn(t, body, "No expenses in this period", newerLabel, olderLabel, "24 Mar – 22 May 2026")
	wantOut(t, body, "No expenses yet")

	seedExpense(t, st, 1, "recent", false)
	_, body = getAs(t, javi, ts, "/?page=2")
	wantIn(t, body, "No expenses in this period", newerLabel, olderLabel)
}

func TestNoPagerWhenEverythingFitsOnPageOne(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	seedExpense(t, st, 59, "rec-59", false)
	_, body := getAs(t, javi, ts, "/")
	wantIn(t, body, "rec-59")
	wantOut(t, body, `class="pager"`, newerLabel, olderLabel)
}

// Each tab counts its own records only: Carla learns nothing of older ordinary
// ones, and older shared ones add no page to the ordinary tab.
func TestOlderIgnoresTheOtherTab(t *testing.T) {
	ts, st := newTwoUserServer(t)
	seedExpense(t, st, 1, "dinner", true)
	seedExpense(t, st, 300, "private", false)
	seedIncome(t, st, 400, "salary", nil, false)
	for _, pw := range []string{javiPassword, carlaPassword} {
		_, body := getAs(t, as(t, ts, pw), ts, "/shared?page=9")
		wantIn(t, body, "dinner")
		wantOut(t, body, olderLabel, `class="pager"`, "private")
	}

	ts, st = newTwoUserServer(t)
	seedExpense(t, st, 1, "bread", false)
	seedExpense(t, st, 300, "old dinner", true)
	_, body := getAs(t, as(t, ts, javiPassword), ts, "/")
	wantOut(t, body, olderLabel)
}

// Years appear in the day headers and the range only where they are needed.
func TestYearsInHeadersAndRange(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	seedExpense(t, st, 1, "this year", false)
	seedExpense(t, st, 210, "last year", false) // 23 Dec 2025
	_, p1 := getAs(t, javi, ts, "/")
	wantIn(t, p1, "Mon 20 Jul</span>")
	_, p4 := getAs(t, javi, ts, "/?page=4")
	wantIn(t, p4, "Tue 23 Dec 2025</span>", "24 Nov 2025 – 22 Jan 2026")
}

// Editing and adding a Payback focus the entry box on whatever page they are. A
// list page never carries autofocus; page 1 leaves it to a script, which skips it
// when the page was reached by paging.
func TestOnlyFormsAutofocusTheEntryBox(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	id := seedExpense(t, st, 70, "old", false)
	for _, tc := range []struct {
		path              string
		autofocus, script bool
	}{
		{"/", false, true},
		{"/?page=2", false, false},
		{fmt.Sprintf("/edit/expense/%d", id), true, false},
		{fmt.Sprintf("/payback/%d", id), true, false},
	} {
		_, body := getAs(t, javi, ts, tc.path)
		if got := regexp.MustCompile(`\sautofocus\s`).MatchString(body); got != tc.autofocus {
			t.Errorf("GET %s: autofocus = %v, want %v", tc.path, got, tc.autofocus)
		}
		if got := strings.Contains(body, "back_forward"); got != tc.script {
			t.Errorf("GET %s: focus script = %v, want %v", tc.path, got, tc.script)
		}
	}
}

func wantRedirect(t *testing.T, c *http.Client, ts *httptest.Server, path string, form url.Values, want string) {
	t.Helper()
	resp, body := do(t, c, http.MethodPost, ts, path, form)
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || loc != want {
		t.Errorf("POST %s %v = %d %q, want 303 %q; %s", path, form, resp.StatusCode, loc, want, body)
	}
}

// ddmm writes a date as the entry syntax names it.
func ddmm(ago int) string { return daysAgo(ago).Format("2/1/2006") }

func TestAddingLandsOnTheRecordsPage(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	parent := strconv.FormatInt(seedExpense(t, st, 130, "team lunch", false), 10)
	shared := strconv.FormatInt(seedExpense(t, st, 130, "dinner", true), 10)

	wantRedirect(t, javi, ts, "/add", url.Values{"raw": {"9 today"}}, "/")
	wantRedirect(t, javi, ts, "/add", url.Values{"raw": {"9 future " + ddmm(-90)}}, "/")
	wantRedirect(t, javi, ts, "/add", url.Values{"raw": {"9 old " + ddmm(90)}}, "/?page=2")
	wantRedirect(t, javi, ts, "/add", url.Values{"raw": {"+9 refund " + ddmm(90)}}, "/?page=2")
	wantRedirect(t, javi, ts, "/add", url.Values{"raw": {"9 old " + ddmm(90)}, "tab": {"shared"}}, "/shared?page=2")
	wantRedirect(t, javi, ts, "/add", url.Values{"raw": {"=9 bizum " + ddmm(90)}, "tab": {"shared"}}, "/shared?page=2")
	wantRedirect(t, as(t, ts, carlaPassword), ts, "/add", url.Values{"raw": {"=9 bizum " + ddmm(90)}}, "/shared?page=2")
	// A Payback, dated today, lands on its Expense's page.
	wantRedirect(t, javi, ts, "/add", url.Values{"raw": {"+3 bob"}, "linked_expense_id": {parent}}, "/?page=3")
	wantRedirect(t, javi, ts, "/add", url.Values{"raw": {"+3 bob"}, "linked_expense_id": {shared}}, "/shared?page=3")
	wantRedirect(t, javi, ts, "/forgive", url.Values{"amount": {"1"}, "date": {daysAgo(90).Format("2006-01-02")}}, "/shared?page=2")
}

func TestEditingLandsOnTheSavedDatesPage(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	id := seedExpense(t, st, 1, "lunch", false)
	parent := seedExpense(t, st, 130, "team lunch", false)
	pb := seedIncome(t, st, 0, "bob", &parent, false)
	income := seedIncome(t, st, 1, "refund", nil, false)
	settlement := seedIncome(t, st, 1, "bizum", nil, true)

	edit := func(kind string, id int64) string { return fmt.Sprintf("/edit/%s/%d", kind, id) }
	wantRedirect(t, javi, ts, edit("expense", id), url.Values{"raw": {"9 lunch " + ddmm(90)}}, "/?page=2")
	wantRedirect(t, javi, ts, edit("expense", id), url.Values{"raw": {"9 lunch " + ddmm(2)}}, "/")
	wantRedirect(t, javi, ts, edit("income", income), url.Values{"raw": {"+9 refund " + ddmm(90)}}, "/?page=2")
	wantRedirect(t, javi, ts, edit("income", settlement), url.Values{"raw": {"=9 bizum " + ddmm(90)}}, "/shared?page=2")
	wantRedirect(t, javi, ts, edit("income", pb), url.Values{"raw": {"+9 bob " + ddmm(5)}}, "/?page=3")
}

// Opening a record's form shows the page that holds it, and Cancel stays there —
// in the live preview's own Cancel and after a rejected save too.
func TestFormsOpenAndCancelOnTheRecordsPage(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	seedExpense(t, st, 0, "coffee", false)
	parent := seedExpense(t, st, 70, "team lunch", false)
	pb := seedIncome(t, st, 0, "bob", &parent, false)
	shared := seedExpense(t, st, 70, "dinner", true)
	seedExpense(t, st, 0, "tapas", true)

	cancel := func(page string) string { return `class="ghost cancel" href="` + page + `"` }
	for _, tc := range []struct{ path, record, other, cancel string }{
		{fmt.Sprintf("/edit/expense/%d", parent), "team lunch", "coffee", "/?page=2"},
		{fmt.Sprintf("/edit/income/%d", pb), "team lunch", "coffee", "/?page=2"},
		{fmt.Sprintf("/payback/%d", parent), "team lunch", "coffee", "/?page=2"},
		{fmt.Sprintf("/edit/expense/%d", shared), "dinner", "tapas", "/shared?page=2"},
	} {
		_, body := getAs(t, javi, ts, tc.path)
		wantIn(t, body, tc.record, cancel(tc.cancel))
		wantOut(t, body, tc.other)
	}

	resp, body := do(t, javi, http.MethodPost, ts, fmt.Sprintf("/edit/expense/%d", parent), url.Values{"raw": {"9"}})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("rejected edit status = %d, want 422", resp.StatusCode)
	}
	wantIn(t, body, "team lunch", cancel("/?page=2"))
	resp, body = do(t, javi, http.MethodPost, ts, "/add", url.Values{"raw": {"+9"}, "linked_expense_id": {strconv.FormatInt(parent, 10)}})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("rejected payback status = %d, want 422", resp.StatusCode)
	}
	wantIn(t, body, "bob", cancel("/?page=2"))

	_, body = do(t, javi, http.MethodPost, ts, "/preview",
		url.Values{"raw": {"+9 bob"}, "kind": {"income"}, "id": {strconv.FormatInt(pb, 10)}})
	wantIn(t, body, cancel("/?page=2"))
}

func TestDeletingStaysOnThePageWhileItExists(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	seedExpense(t, st, 1, "recent", false)
	middle := seedExpense(t, st, 70, "middle", false)
	parent := seedExpense(t, st, 200, "oldest", false)
	pb := seedIncome(t, st, 0, "bob", &parent, false)

	del := func(kind string, id int64) string { return fmt.Sprintf("/delete/%s/%d", kind, id) }
	wantRedirect(t, javi, ts, del("income", pb), nil, "/?page=4")
	// Page 2 is left empty, but older records keep it reachable.
	wantRedirect(t, javi, ts, del("expense", middle), nil, "/?page=2")
	// The last record of the last page: only page 1 has records now.
	wantRedirect(t, javi, ts, del("expense", parent), nil, "/")

	seedExpense(t, st, 70, "shared middle", true)
	last := seedIncome(t, st, 200, "bizum", nil, true)
	wantRedirect(t, javi, ts, del("income", last), nil, "/shared?page=2")

	f := seedForgiveness(t, st, 200, 100)
	wantRedirect(t, javi, ts, del("forgiveness", f), nil, "/shared")
}
