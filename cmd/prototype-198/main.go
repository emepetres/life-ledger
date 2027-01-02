// Command prototype-198 runs the real app with the Summary page of issue #198, a
// scratch database of made-up data, a frozen date and no login. Throwaway.
package main

import (
	"context"
	"log"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/emepetres/life-ledger/internal/expense"
	"github.com/emepetres/life-ledger/internal/server"
	"github.com/emepetres/life-ledger/internal/store"
)

func main() {
	dir, err := os.MkdirTemp("", "prototype-198-wipe-me-")
	check(err)
	st, err := store.Open(filepath.Join(dir, "expenses.db"))
	check(err)
	now := time.Date(2026, 11, 18, 20, 0, 0, 0, time.UTC)
	seed(st, now)
	h, err := server.New(st, server.WithPrototype198(), server.WithClock(func() time.Time { return now }))
	check(err)
	log.Print("prototype 198: open http://127.0.0.1:8198/?variant=A")
	log.Fatal(http.ListenAndServe("127.0.0.1:8198", h))
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// seed fills a year of invented records, the same ones on every run.
func seed(st *store.Store, now time.Time) {
	ctx, rnd := context.Background(), rand.New(rand.NewSource(198))
	add := func(date time.Time, cents int, desc, account string, shared bool, payer expense.Payer) *expense.Expense {
		if date.After(now) {
			return nil
		}
		var acc *string
		if account != "" {
			acc = &account
		}
		e := expense.NewExpense(date, cents, desc, acc, shared, desc)
		e.PaidBy = payer
		check(st.Create(ctx, e))
		return e
	}
	payback := func(e *expense.Expense, date time.Time, cents int, desc string) {
		i := expense.NewIncome(date, cents, desc, nil, &e.ID, desc)
		check(st.CreateIncome(ctx, i))
	}
	for back := 11; back >= 0; back-- {
		first := time.Date(now.Year(), now.Month()-time.Month(back), 1, 0, 0, 0, 0, time.UTC)
		on := func(day int) time.Time { return first.AddDate(0, 0, day-1) }
		some := func(times, low, high int, shared bool, account string, descs ...string) {
			for range times {
				payer := expense.Javi
				if shared && rnd.Intn(2) == 0 {
					payer = expense.Carla
				}
				add(on(1+rnd.Intn(28)), low+rnd.Intn(high-low), descs[rnd.Intn(len(descs))], account, shared, payer)
			}
		}
		add(on(1), 90000, "rent", "home", true, expense.Javi)
		add(on(5), 5500+rnd.Intn(5000), "electricity", "home", true, expense.Carla)
		add(on(8), 3500, "internet", "home", true, expense.Javi)
		add(on(3), 1290, "phone", "", false, expense.Javi)
		add(on(2), 3900, "gym", "", false, expense.Javi)
		some(6, 1800, 7200, true, "home", "groceries", "groceries", "market")
		some(3, 400, 1500, false, "", "bakery", "fruit")
		some(5+rnd.Intn(5), 900, 3200, false, "", "lunch", "tapas", "beers", "coffee and cake")
		some(2, 2800, 6400, true, "", "dinner out", "pizza")
		some(2+rnd.Intn(3), 1200, 5500, false, "", "petrol", "parking", "taxi")
		some(rnd.Intn(3), 2500, 8900, false, "", "running shoes", "jacket", "shirt")
		some(1+rnd.Intn(3), 900, 3500, false, "", "cinema", "books", "padel")
		some(rnd.Intn(3), 700, 2500, false, "", "pharmacy")
		some(1+rnd.Intn(3), 800, 4000, false, "", "haircut", "birthday present", "plants", "key copies")
		if d := on(1); !d.After(now) {
			check(st.CreateIncome(ctx, expense.NewIncome(d, 230000, "salary", nil, nil, "salary")))
		}
		switch first.Month() {
		case time.August:
			add(on(4), 61200, "hotel on the coast", "", true, expense.Javi)
			add(on(3), 23800, "flight tickets", "", true, expense.Carla)
		case time.April:
			e := add(on(9), 36000, "airbnb with friends", "", false, expense.Javi)
			payback(e, on(14), 9000, "bizum from Ana")
			payback(e, on(33), 18000, "bizum from Luis")
		case time.October:
			add(on(20), 24000, "dentist", "", false, expense.Javi)
		case time.November:
			e := add(on(12), 12000, "concert tickets", "", false, expense.Javi)
			payback(e, on(15), 8000, "bizum from Marta")
		}
	}
}
