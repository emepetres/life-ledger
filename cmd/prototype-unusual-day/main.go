// Command prototype-unusual-day is a THROWAWAY prototype (#200): the home page
// with invented data and several looks for a day with unusual spending.
//
//	go run ./cmd/prototype-unusual-day
//
// It needs no password and listens on this machine only. Its two databases live
// in a temporary folder and start afresh on every run.
package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/emepetres/life-ledger/internal/expense"
	"github.com/emepetres/life-ledger/internal/server"
	"github.com/emepetres/life-ledger/internal/store"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8090", "listen address")
	todayFlag := flag.String("today", "2026-07-21", "the day the page believes it is")
	flag.Parse()

	today, err := time.Parse("2006-01-02", *todayFlag)
	check(err)
	dir, err := os.MkdirTemp("", "life-ledger-PROTOTYPE-wipe-me-")
	check(err)

	sets := map[string]http.Handler{
		"rent":   newLedger(filepath.Join(dir, "rent.db"), today, true),
		"norent": newLedger(filepath.Join(dir, "norent.db"), today, false),
	}

	// The look and the data set stay in cookies, so that adding or deleting a
	// record, which goes back to a plain "/", keeps them.
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		for name, fallback := range map[string]string{"variant": "now", "data": "rent"} {
			if q.Get(name) != "" {
				http.SetCookie(w, &http.Cookie{Name: name, Value: q.Get(name), Path: "/", SameSite: http.SameSiteLaxMode})
			} else if c, err := r.Cookie(name); err == nil {
				q.Set(name, c.Value)
			} else {
				q.Set(name, fallback)
			}
		}
		if sets[q.Get("data")] == nil {
			q.Set("data", "rent")
		}
		r.URL.RawQuery = q.Encode()
		sets[q.Get("data")].ServeHTTP(w, r)
	})
	log.Printf("PROTOTYPE on http://%s/?variant=a&data=rent", *addr)
	log.Fatal(http.ListenAndServe(*addr, nil))
}

// newLedger fills a fresh database: 14 days between €4.20 and €74.20, a day with
// only an income and, with rent, a day of €789.90.
func newLedger(path string, today time.Time, rent bool) http.Handler {
	ctx := context.Background()
	st, err := store.Open(path)
	check(err)

	add := func(ago, cents int, desc, account string) *expense.Expense {
		var acc *string
		if account != "" {
			acc = &account
		}
		e := expense.NewExpense(today.AddDate(0, 0, -ago), cents, desc, acc, false, desc)
		check(st.Create(ctx, e))
		return e
	}
	add(0, 420, "coffee and toast", "")
	add(1, 1250, "lunch", "work")
	add(1, 2350, "pharmacy", "")
	add(3, 6420, "weekly groceries", "bankinter")
	add(3, 1000, "bakery", "")
	add(4, 1975, "cinema", "")
	add(5, 2890, "petrol", "bankinter")
	dinner := add(7, 6000, "dinner with friends", "")
	check(st.CreateIncome(ctx, expense.NewIncome(today.AddDate(0, 0, -6), 2150, "Marta, her part", nil, &dinner.ID, "")))
	add(8, 580, "bus tickets", "")
	add(10, 6935, "weekly groceries", "bankinter")
	add(11, 1530, "lunch", "work")
	add(12, 4180, "running shirt", "")
	check(st.CreateIncome(ctx, expense.NewIncome(today.AddDate(0, 0, -13), 145000, "salary", nil, nil, "")))
	add(14, 2460, "books", "")
	add(15, 1250, "lunch", "work")
	add(17, 5210, "weekly groceries", "bankinter")
	add(18, 3340, "phone bill", "bankinter")
	if rent {
		add(20, 78000, "rent", "bankinter")
		add(20, 990, "music subscription", "")
	}

	h, err := server.New(st, server.WithPrototype(), server.WithClock(func() time.Time { return today.Add(12 * time.Hour) }))
	check(err)
	return h
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
