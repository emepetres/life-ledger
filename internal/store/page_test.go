package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/emepetres/life-ledger/internal/expense"
	"github.com/emepetres/life-ledger/internal/store"
)

func day(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, time.UTC) }

func addExpense(t *testing.T, s *store.Store, date time.Time, desc string, shared, settlement bool) int64 {
	t.Helper()
	e := expense.NewExpense(date, 1000, desc, nil, shared, desc)
	e.Settlement = settlement
	if err := s.Create(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	return e.ID
}

func addIncome(t *testing.T, s *store.Store, date time.Time, desc string, linked *int64, settlement bool) {
	t.Helper()
	i := expense.NewIncome(date, 500, desc, nil, linked, desc)
	i.Settlement = settlement
	if err := s.CreateIncome(context.Background(), i); err != nil {
		t.Fatal(err)
	}
}

func windowDescriptions(t *testing.T, s *store.Store, w store.Window) (expenses, incomes []string) {
	t.Helper()
	es, err := s.ListWindow(context.Background(), w)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		expenses = append(expenses, e.Description)
	}
	is, err := s.ListIncomesWindow(context.Background(), w)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range is {
		incomes = append(incomes, i.Description)
	}
	return expenses, incomes
}

// A window holds the records of one tab between two days, both included, newest
// first; without an upper bound it holds everything from its first day on.
func TestWindowFiltersByDateAndTab(t *testing.T) {
	s := openTemp(t)
	for _, d := range []struct {
		date time.Time
		name string
	}{{day(5, 1), "before"}, {day(5, 2), "first"}, {day(5, 31), "last"}, {day(6, 1), "after"}} {
		addExpense(t, s, d.date, d.name, false, false)
		addExpense(t, s, d.date, "shared "+d.name, true, false)
		addIncome(t, s, d.date, "income "+d.name, nil, false)
		addIncome(t, s, d.date, "settled "+d.name, nil, true)
	}
	addExpense(t, s, day(5, 10), "javi settles", false, true)

	for _, tc := range []struct {
		name              string
		w                 store.Window
		expenses, incomes []string
	}{
		{"ordinary", store.Window{From: day(5, 2), To: day(5, 31)},
			[]string{"last", "first"}, []string{"income last", "income first"}},
		{"shared", store.Window{Shared: true, From: day(5, 2), To: day(5, 31)},
			[]string{"shared last", "javi settles", "shared first"}, []string{"settled last", "settled first"}},
		{"no upper bound", store.Window{From: day(5, 31)},
			[]string{"after", "last"}, []string{"income after", "income last"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es, is := windowDescriptions(t, s, tc.w)
			if !slices.Equal(es, tc.expenses) {
				t.Errorf("expenses = %q, want %q", es, tc.expenses)
			}
			if !slices.Equal(is, tc.incomes) {
				t.Errorf("incomes = %q, want %q", is, tc.incomes)
			}
		})
	}
}

// A Payback goes with its Expense: its own date never decides the window, and
// neither does a tab other than its Expense's.
func TestWindowSelectsPaybacksByTheirExpense(t *testing.T) {
	s := openTemp(t)
	old := addExpense(t, s, day(5, 10), "old", false, false)
	oldShared := addExpense(t, s, day(5, 10), "old shared", true, false)
	addIncome(t, s, day(7, 20), "recent payback", &old, false)
	addIncome(t, s, day(7, 20), "recent shared payback", &oldShared, false)

	may := store.Window{From: day(5, 1), To: day(5, 31)}
	if _, is := windowDescriptions(t, s, may); !slices.Equal(is, []string{"recent payback"}) {
		t.Errorf("incomes of May = %q, want the payback of May's expense", is)
	}
	may.Shared = true
	if _, is := windowDescriptions(t, s, may); !slices.Equal(is, []string{"recent shared payback"}) {
		t.Errorf("shared incomes of May = %q, want the payback of May's shared expense", is)
	}
	if _, is := windowDescriptions(t, s, store.Window{From: day(7, 1)}); len(is) != 0 {
		t.Errorf("incomes of July = %q, want none", is)
	}
}

func TestForgivenessesWindow(t *testing.T) {
	s := openTemp(t)
	for i, d := range []time.Time{day(5, 1), day(5, 2), day(5, 31), day(6, 1)} {
		if err := s.CreateForgiveness(context.Background(), expense.NewForgiveness(d, i+1)); err != nil {
			t.Fatal(err)
		}
	}
	fs, err := s.ListForgivenessesWindow(context.Background(), store.Window{Shared: true, From: day(5, 2), To: day(5, 31)})
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 2 || fs[0].Amount != 3 || fs[1].Amount != 2 {
		t.Errorf("forgivenesses = %+v, want those of 31 and 2 May", fs)
	}
}

// OldestDate looks at one tab only, over every kind of record it lists, and
// ignores a Payback's own date.
func TestOldestDatePerTab(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	check := func(shared bool, want time.Time) {
		t.Helper()
		got, ok, err := s.OldestDate(ctx, shared)
		if err != nil {
			t.Fatal(err)
		}
		if ok != !want.IsZero() || !got.Equal(want) {
			t.Errorf("OldestDate(shared=%v) = %v %v, want %v", shared, got, ok, want)
		}
	}
	check(false, time.Time{})
	check(true, time.Time{})

	id := addExpense(t, s, day(6, 1), "ordinary", false, false)
	addIncome(t, s, day(1, 1), "payback dated before its expense", &id, false)
	check(false, day(6, 1))
	check(true, time.Time{})

	addIncome(t, s, day(5, 1), "income", nil, false)
	check(false, day(5, 1))

	addExpense(t, s, day(7, 1), "shared", true, false)
	check(true, day(7, 1))
	addIncome(t, s, day(6, 20), "settlement", nil, true)
	check(true, day(6, 20))
	if err := s.CreateForgiveness(ctx, expense.NewForgiveness(day(6, 10), 100)); err != nil {
		t.Fatal(err)
	}
	check(true, day(6, 10))
	check(false, day(5, 1))
}
