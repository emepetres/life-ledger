package server

// PROTOTYPE for issue #198, throwaway: never merge.
//
// Question: what should a monthly summary of expenses look like, and where does it
// live? Round 1 had four variants; people chose A, a page of its own, one month at a
// time. Round 2 is A alone, plus six month columns above the categories and the
// categories ordered by growth. The other variants are in commit 202a7af.
// Start it with `go run ./cmd/prototype-198`.

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// WithPrototype198 turns the Summary page on. Only cmd/prototype-198 passes it.
func WithPrototype198() Option { return func(s *Server) { s.proto198 = true } }

// protoCats guesses a category from the words of a description: nothing in the app
// stores one. First match wins; the rest is Other.
var protoCats = []struct{ name, words string }{
	{"Home and bills", "rent electricity water internet phone ikea"},
	{"Travel", "hotel flight train airbnb"},
	{"Groceries", "groceries market bakery fruit"},
	{"Eating out", "dinner lunch tapas coffee beers pizza"},
	{"Transport", "petrol parking bus taxi"},
	{"Clothes", "shoes jacket shirt clothes"},
	{"Health", "pharmacy dentist physio gym"},
	{"Leisure", "cinema concert books padel"},
	{"Other", ""},
}

func protoCat(desc string) string {
	for _, w := range strings.Fields(strings.ToLower(desc)) {
		for _, c := range protoCats {
			if slices.Contains(strings.Fields(c.words), w) {
				return c.name
			}
		}
	}
	return "Other"
}

// protoItem is one expense as it counts for Javi: net of paybacks, and halved when
// Shared. Settlements and standalone incomes are left out.
type protoItem struct {
	Month     string // 2026-11
	Day       int
	Cost      int
	Desc, Cat string
	Shared    bool
}

func (i protoItem) Date() string {
	m, _ := time.Parse("2006-01", i.Month)
	return fmt.Sprintf("%d %s", i.Day, m.Format("Jan"))
}
func (i protoItem) Amount() string { return formatNet(i.Cost) }

type protoRow struct {
	Name, Amount, Usual, Change string
	Width, UsualAt              float64
	Items                       []protoItem
}

type protoMonth struct {
	Key, Label, Short, Total, Delta, Own, Half string
	Up, Selected, Partial                      bool
	Height                                     float64
}

type protoView struct {
	Page         bool
	M            protoMonth
	Older, Newer string
	Months       []protoMonth // newest first
	Strip        []protoMonth // six months, oldest first
	Rows         []protoRow
}

func (s *Server) buildProto(r *http.Request, now time.Time) (*protoView, error) {
	ctx, q := r.Context(), r.URL.Query()
	v := &protoView{Page: r.URL.Path == "/" && q.Get("variant") == "A"}
	if !v.Page {
		return v, nil
	}

	items, err := s.protoItems(ctx)
	if err != nil {
		return nil, err
	}

	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	key := func(back int) string { return first.AddDate(0, -back, 0).Format("2006-01") }
	// spent sums a month up to a day, for one category or all of them ("").
	spent := func(month, cat string, upTo int) int {
		sum := 0
		for _, i := range items {
			if i.Month == month && i.Day <= upTo && (cat == "" || i.Cat == cat) {
				sum += i.Cost
			}
		}
		return sum
	}
	count := 1
	for _, i := range items {
		for key(count-1) > i.Month {
			count++
		}
	}
	// usual is the average of the three months before, up to the same day when the
	// month is still running. -1 when there are not three months to compare with.
	dayCap := func(back int) int {
		if back == 0 {
			return now.Day()
		}
		return 31
	}
	usual := func(back int, cat string) int {
		if back+3 >= count {
			return -1
		}
		sum := 0
		for b := back + 1; b <= back+3; b++ {
			sum += spent(key(b), cat, dayCap(back))
		}
		return sum / 3
	}

	sel, highest := 0, 1
	for b := range count {
		highest = max(highest, spent(key(b), "", 31))
		if key(b) == q.Get("m") {
			sel = b
		}
	}
	for b := range count {
		t := first.AddDate(0, -b, 0)
		total := spent(key(b), "", 31)
		m := protoMonth{Key: key(b), Label: t.Format("January 2006"), Short: t.Format("Jan"), Total: protoEuro(total),
			Selected: b == sel, Partial: b == 0, Height: 100 * float64(total) / float64(highest)}
		if u := usual(b, ""); u >= 0 {
			diff, word := total-u, "more"
			if diff < 0 {
				diff, word = -diff, "less"
			}
			m.Up = word == "more"
			m.Delta = fmt.Sprintf("%s %s than usual", protoEuro(diff), word)
			if b == 0 {
				m.Delta += fmt.Sprintf(" by day %d", now.Day())
			}
		}
		half := 0
		for _, i := range items {
			if i.Month == key(b) && i.Shared {
				half += i.Cost
			}
		}
		m.Own, m.Half = protoEuro(total-half), protoEuro(half)
		v.Months = append(v.Months, m)
	}
	v.M = v.Months[sel]
	if sel > 0 {
		v.Newer = key(sel - 1)
	}
	if sel < count-1 {
		v.Older = key(sel + 1)
	}
	// The last six months; for an older month, the six that end on it (or
	// the first six there are), so that the month being read is always a column.
	from := 0
	if sel > 5 {
		from = max(0, min(sel, count-6))
	}
	for b := min(count, from+6) - 1; b >= from; b-- {
		v.Strip = append(v.Strip, v.Months[b])
	}

	// Categories of the selected month, from the one that grew the most over its usual
	// amount to the one that fell the most. With no usual amount, biggest first.
	type catSum struct {
		name        string
		cost, usual int
		grew        int // in whole euros, so that it matches the amounts shown
	}
	var cats []catSum
	top := 1
	for _, c := range protoCats {
		cs := catSum{name: c.name, cost: spent(key(sel), c.name, 31), usual: usual(sel, c.name)}
		if cs.usual >= 0 {
			cs.grew = protoRound(cs.cost) - protoRound(cs.usual)
		}
		if cs.cost > 0 || cs.usual > 0 {
			cats = append(cats, cs)
			top = max(top, cs.cost, cs.usual)
		}
	}
	slices.SortStableFunc(cats, func(a, b catSum) int { return cmp.Or(cmp.Compare(b.grew, a.grew), cmp.Compare(b.cost, a.cost)) })
	for _, c := range cats {
		row := protoRow{Name: c.name, Amount: protoEuro(c.cost), Width: 100 * float64(max(c.cost, 0)) / float64(top), UsualAt: -1}
		if c.usual >= 0 {
			row.Usual, row.UsualAt = protoEuro(c.usual), 100*float64(c.usual)/float64(top)
			switch {
			case c.grew > 0:
				row.Change = "+" + protoEuro(c.grew*100)
			case c.grew < 0:
				row.Change = protoEuro(c.grew * 100)
			default:
				row.Change = "same"
			}
		}
		for _, i := range items {
			if i.Month == key(sel) && i.Cat == c.name {
				row.Items = append(row.Items, i)
			}
		}
		slices.SortStableFunc(row.Items, func(a, b protoItem) int { return cmp.Compare(b.Cost, a.Cost) })
		v.Rows = append(v.Rows, row)
	}

	return v, nil
}

func (s *Server) protoItems(ctx context.Context) ([]protoItem, error) {
	expenses, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	incomes, err := s.store.ListIncomes(ctx)
	if err != nil {
		return nil, err
	}
	paybacks, _ := bucketIncomes(incomes)
	var items []protoItem
	for _, e := range expenses {
		if e.Settlement {
			continue
		}
		cost := netCost(e, paybacks[e.ID])
		if e.Shared {
			cost /= 2
		}
		items = append(items, protoItem{e.Date.Format("2006-01"), e.Date.Day(), cost, e.Description, protoCat(e.Description), e.Shared})
	}
	return items, nil
}

// protoRound turns cents into whole euros, as protoEuro shows them.
func protoRound(cents int) int {
	if cents < 0 {
		return -((-cents + 50) / 100)
	}
	return (cents + 50) / 100
}

// protoEuro rounds to whole euros: cents are noise in a summary.
func protoEuro(cents int) string {
	sign := ""
	if cents < 0 {
		sign, cents = "−", -cents
	}
	n := (cents + 50) / 100
	if n >= 1000 {
		return fmt.Sprintf("%s€%d,%03d", sign, n/1000, n%1000)
	}
	return fmt.Sprintf("%s€%d", sign, n)
}
