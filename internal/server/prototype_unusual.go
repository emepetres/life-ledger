package server

// PROTOTYPE, throwaway (#200): how should a day with unusual spending stand out
// on the home page? Five looks of the day header on the existing "/" route,
// switchable with ?variant=. Started by cmd/prototype-unusual-day; the real app
// never turns it on.

import (
	"fmt"
	"net/http"
	"time"

	"github.com/emepetres/life-ledger/internal/expense"
)

type protoVariant struct{ Key, Name string }

var protoVariants = []protoVariant{
	{"now", "As it is now"},
	{"a", "A: Highlighted header"},
	{"b", "B: Icon"},
	{"c", "C: Short note"},
	{"d", "D: Bar on every day"},
}

type protoView struct {
	Variant, Name, Prev, Next string
	Data                      string
	Status                    string // the rule's numbers, so a look can be judged against them
}

// protoDay is one header under one look.
type protoDay struct {
	Variant string
	dayGroup
}

func newProtoDay(variant string, g dayGroup) protoDay { return protoDay{variant, g} }

// WithPrototype turns on the looks of #200.
func WithPrototype() Option { return func(s *Server) { s.prototype = true } }

func buildProto(r *http.Request, groups []dayGroup, now time.Time) *protoView {
	limit, marked := markUnusual(groups, now)
	i := 0
	for j, v := range protoVariants {
		if v.Key == r.URL.Query().Get("variant") {
			i = j
		}
	}
	n := len(protoVariants)
	v := &protoView{
		Variant: protoVariants[i].Key,
		Name:    protoVariants[i].Name,
		Prev:    protoVariants[(i+n-1)%n].Key,
		Next:    protoVariants[(i+1)%n].Key,
		Data:    r.URL.Query().Get("data"),
		Status:  fmt.Sprintf("limit %s, %d unusual", formatEuro(limit), marked),
	}
	return v
}

// markUnusual applies the rule: a day is unusual when its total is more than
// twice the average of the listed days that cost something, today or earlier.
func markUnusual(groups []dayGroup, now time.Time) (limit, marked int) {
	counts := func(g dayGroup) bool {
		return g.cents > 0 && !g.date.After(expense.CalendarDay(now))
	}
	sum, days, biggest := 0, 0, 0
	for _, g := range groups {
		if counts(g) {
			sum += g.cents
			days++
			biggest = max(biggest, g.cents)
		}
	}
	if days == 0 {
		return 0, 0
	}
	avg := float64(sum) / float64(days)
	for i := range groups {
		g := &groups[i]
		if !counts(*g) {
			continue
		}
		g.BarPct = 100 * float64(g.cents) / float64(biggest)
		g.Times = fmt.Sprintf("%.1f", float64(g.cents)/avg)
		g.Average = formatEuro(int(avg + .5))
		if float64(g.cents) > 2*avg {
			g.Unusual = true
			marked++
		}
	}
	return int(2*avg + .5), marked
}
