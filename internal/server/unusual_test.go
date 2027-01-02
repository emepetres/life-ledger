package server_test

import (
	"context"
	"regexp"
	"testing"

	"github.com/emepetres/life-ledger/internal/expense"
	"github.com/emepetres/life-ledger/internal/store"
)

// seedSpending stores one ordinary Expense of the given cents.
func seedSpending(t *testing.T, st *store.Store, ago, cents int, shared bool) int64 {
	t.Helper()
	e := expense.NewExpense(daysAgo(ago), cents, "x", nil, shared, "x")
	if err := st.Create(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	return e.ID
}

var unusualNoteRe = regexp.MustCompile(`class="unusual"[^>]*>([^<]*)</span><span class="tot"[^>]*>([^<]*)<`)

// unusualDays lists the marked days of a page, top to bottom, as "total: note".
func unusualDays(body string) []string {
	var days []string
	for _, m := range unusualNoteRe.FindAllStringSubmatch(body, -1) {
		days = append(days, m[2]+": "+m[1])
	}
	return days
}

func wantUnusual(t *testing.T, body string, want ...string) {
	t.Helper()
	got := unusualDays(body)
	if len(got) != len(want) {
		t.Fatalf("unusual days = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("unusual days = %q, want %q", got, want)
		}
	}
}

// A day that spent more than 3 times the Typical day says so beside its total.
// The typical day is a median, so the rent does not hide another high day.
func TestUnusualDaysAreMarkedOnTheHomePage(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	// The day's total counts, not each expense: 700 + 90.
	seedSpending(t, st, 1, 70000, false)
	seedSpending(t, st, 1, 9000, false)
	for ago, cents := range map[int]int{2: 15000, 3: 1000, 4: 3000, 5: 4000} {
		seedSpending(t, st, ago, cents, false)
	}
	_, body := getAs(t, javi, ts, "/")
	wantUnusual(t, body, "€790.00: 19.8× typical", "€150.00: 3.8× typical")
	wantIn(t, body, `title="A typical day here is €40.00"`)
}

// Only days that cost something, today or earlier, make the Typical day.
func TestTypicalDayLeavesOutFreeAndFutureDays(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	for ago, cents := range map[int]int{0: 1000, 1: 2000, 2: 3000, 3: 6500} {
		seedSpending(t, st, ago, cents, false)
	}
	// Typical is €25.00, so the limit is €75.00. Counting the days below zero or at
	// zero would bring it down to €30.00, and €65.00 would be marked.
	for ago := 4; ago <= 6; ago++ {
		seedIncome(t, st, ago, "refund", nil, false)
	}
	id := seedSpending(t, st, 7, 100, false)
	seedIncome(t, st, 7, "over-repaid", &id, false)
	_, body := getAs(t, javi, ts, "/")
	wantUnusual(t, body)

	// Counting future days would raise it to €65.00, and €80.00 would not be marked.
	for ago := -3; ago <= -1; ago++ {
		seedSpending(t, st, ago, 7000, false)
	}
	seedSpending(t, st, 3, 1500, false) // the €65.00 day becomes €80.00
	_, body = getAs(t, javi, ts, "/")
	wantUnusual(t, body, "€80.00: 3.2× typical")
}

// The limit itself is not unusual; one cent more is.
func TestUnusualIsMoreThanThreeTimesTypical(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	seedSpending(t, st, 1, 1000, false)
	seedSpending(t, st, 2, 1000, false)
	seedSpending(t, st, 3, 3000, false)
	_, body := getAs(t, javi, ts, "/")
	wantUnusual(t, body)

	seedSpending(t, st, 3, 1, false)
	_, body = getAs(t, javi, ts, "/")
	wantUnusual(t, body, "€30.01: 3.0× typical")
}

// A future day is listed too, so it is marked when it is high.
func TestFutureDayCanBeUnusual(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	seedSpending(t, st, -2, 78000, false)
	_, body := getAs(t, javi, ts, "/")
	wantUnusual(t, body) // no day to compare with yet

	seedSpending(t, st, 1, 4000, false)
	_, body = getAs(t, javi, ts, "/")
	wantUnusual(t, body, "€780.00: 19.5× typical")
}

// Each page has its own Typical day.
func TestTypicalDayIsOfTheListedPage(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	for ago, cents := range map[int]int{
		1: 1000, 2: 1000, 3: 5000, // page 1: €50.00 is 5 times the typical €10.00
		61: 5000, 62: 5000, 63: 5000, // page 2: €50.00 is the typical day
	} {
		seedSpending(t, st, ago, cents, false)
	}
	_, p1 := getAs(t, javi, ts, "/")
	wantUnusual(t, p1, "€50.00: 5.0× typical")
	_, p2 := getAs(t, javi, ts, "/?page=2")
	wantUnusual(t, p2)
}

// The Shared tab marks nothing, and its Expenses do not count on the home page.
func TestUnusualDaysIgnoreTheSharedTab(t *testing.T) {
	ts, st := newTwoUserServer(t)
	javi := as(t, ts, javiPassword)
	for ago, cents := range map[int]int{1: 1000, 2: 1000, 3: 9000} {
		seedSpending(t, st, ago, cents, true)
		seedSpending(t, st, ago, 2000, false)
	}
	for _, path := range []string{"/shared", "/"} {
		_, body := getAs(t, javi, ts, path)
		wantUnusual(t, body)
		wantOut(t, body, "× typical")
	}
}
