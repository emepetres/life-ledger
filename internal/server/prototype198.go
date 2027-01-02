package server

// PROTOTYPE for issue #198, throwaway: never merge.
//
// Question: what should a monthly summary of expenses look like, and where does it
// live? Four variants on the home route, switchable with ?variant=, started with
// `go run ./cmd/prototype-198`:
//
//	A  a page of its own, one month at a time, by category
//	B  a strip on top of the home page
//	C  the home list itself folded into months (needs no categories)
//	D  a page of its own, a year of months side by side, by category

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/emepetres/life-ledger/internal/expense"
)

// WithPrototype198 turns the variants on. Only cmd/prototype-198 passes it.
func WithPrototype198() Option { return func(s *Server) { s.proto198 = true } }

var protoNames = map[string]string{
	"A": "Month page", "B": "Strip on the home page", "C": "List folded by month", "D": "Year table",
}

const protoOrder = "ABCD"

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
	Name, Amount, Usual, Note string
	Width, UsualAt            float64
	Items                     []protoItem
}

type protoMonth struct {
	Key, Label, Short, Total, Delta, Top, Own, Half string
	Up, Selected, Partial                           bool
	Height                                          float64
	List                                            homeView // variant C: the days of the month
}

type protoCell struct {
	Month, Amount string
	Level         int
	Selected      bool
}
type protoTableRow struct {
	Name, Average string
	Cells         []protoCell
}

type protoView struct {
	Variant, Name, Prev, Next string
	SummaryTab, Page          bool
	M                         protoMonth
	Older, Newer              string
	Months                    []protoMonth // newest first
	Strip                     []protoMonth // oldest first, last six
	Rows                      []protoRow
	Table                     []protoTableRow
	Columns                   []protoMonth // oldest first
	CellCat                   string
	CellItems                 []protoItem
}

func (s *Server) buildProto(w http.ResponseWriter, r *http.Request, home homeView, now time.Time) (*protoView, error) {
	ctx, q := r.Context(), r.URL.Query()
	v := &protoView{Variant: q.Get("variant")}
	explicit := v.Variant != ""
	if !explicit {
		// The cookie keeps the variant while adding, editing and changing tab.
		if c, err := r.Cookie("proto198"); err == nil {
			v.Variant = c.Value
		}
	}
	if protoNames[v.Variant] == "" {
		v.Variant = "A"
	}
	if explicit {
		http.SetCookie(w, &http.Cookie{Name: "proto198", Value: v.Variant, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
	}
	v.Name = protoNames[v.Variant]
	at, n := strings.Index(protoOrder, v.Variant), len(protoOrder)
	v.Prev, v.Next = string(protoOrder[(at+n-1)%n]), string(protoOrder[(at+1)%n])
	v.SummaryTab = v.Variant == "A" || v.Variant == "D"
	v.Page = v.SummaryTab && explicit && r.URL.Path == "/"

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
		half, byDesc := 0, map[string]int{}
		for _, i := range items {
			if i.Month == key(b) {
				if i.Shared {
					half += i.Cost
				}
				byDesc[i.Desc] += i.Cost
			}
		}
		m.Own, m.Half = protoEuro(total-half), protoEuro(half)
		m.Top = protoTop(byDesc, 3)
		if v.Variant == "C" && !home.Shared {
			if m.List, err = s.protoMonthList(ctx, home, t, now); err != nil {
				return nil, err
			}
		}
		v.Months = append(v.Months, m)
	}
	v.M = v.Months[sel]
	if sel > 0 {
		v.Newer = key(sel - 1)
	}
	if sel < count-1 {
		v.Older = key(sel + 1)
	}
	for b := min(count, 6) - 1; b >= 0; b-- {
		v.Strip = append(v.Strip, v.Months[b])
	}
	for b := min(count, 12) - 1; b >= 0; b-- {
		v.Columns = append(v.Columns, v.Months[b])
	}

	// Categories of the selected month (A and B), biggest first.
	type catSum struct {
		name        string
		cost, usual int
	}
	var cats []catSum
	top := 1
	for _, c := range protoCats {
		cs := catSum{c.name, spent(key(sel), c.name, 31), usual(sel, c.name)}
		if cs.cost > 0 || cs.usual > 0 {
			cats = append(cats, cs)
			top = max(top, cs.cost, cs.usual)
		}
	}
	slices.SortStableFunc(cats, func(a, b catSum) int { return cmp.Compare(b.cost, a.cost) })
	for _, c := range cats {
		row := protoRow{Name: c.name, Amount: protoEuro(c.cost), Width: 100 * float64(max(c.cost, 0)) / float64(top), UsualAt: -1}
		if c.usual >= 0 {
			row.Usual, row.UsualAt = protoEuro(c.usual), 100*float64(c.usual)/float64(top)
		}
		for _, i := range items {
			if i.Month == key(sel) && i.Cat == c.name {
				row.Items = append(row.Items, i)
			}
		}
		slices.SortStableFunc(row.Items, func(a, b protoItem) int { return cmp.Compare(b.Cost, a.Cost) })
		v.Rows = append(v.Rows, row)
	}

	// The year table (D). A cell is shaded against the average of its own row's
	// finished months, so rent does not drown everything else.
	v.CellCat = q.Get("cat")
	for _, c := range protoCats {
		sum := 0
		for b := 1; b < min(count, 12); b++ {
			sum += spent(key(b), c.name, 31)
		}
		avg := sum / max(min(count, 12)-1, 1)
		row := protoTableRow{Name: c.name, Average: protoEuro(avg)}
		for b := min(count, 12) - 1; b >= 0; b-- {
			cost := spent(key(b), c.name, 31)
			cell := protoCell{Month: key(b), Amount: protoEuro(cost), Selected: c.name == v.CellCat && b == sel}
			switch {
			case cost == 0:
				cell.Amount = ""
			case cost > avg*2:
				cell.Level = 2
			case cost > avg*5/4:
				cell.Level = 1
			}
			row.Cells = append(row.Cells, cell)
		}
		v.Table = append(v.Table, row)
	}
	for _, r := range v.Rows {
		if r.Name == v.CellCat {
			v.CellItems = r.Items
		}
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

// protoMonthList is the ordinary list of one month, for the "list" template.
func (s *Server) protoMonthList(ctx context.Context, home homeView, from, now time.Time) (homeView, error) {
	win := pageWindow(false, 1, now)
	win.From, win.To = from, from.AddDate(0, 1, -1)
	expenses, err := s.store.ListWindow(ctx, win)
	if err != nil {
		return homeView{}, err
	}
	incomes, err := s.store.ListIncomesWindow(ctx, win)
	if err != nil {
		return homeView{}, err
	}
	return homeView{HasRecords: true, IsJavi: home.IsJavi, Groups: groupByDay(expenses, incomes, nil, expense.Javi, now)}, nil
}

func protoTop(sums map[string]int, n int) string {
	names := make([]string, 0, len(sums))
	for name := range sums {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(sums[b], sums[a]), strings.Compare(a, b))
	})
	var out []string
	for _, name := range names[:min(n, len(names))] {
		out = append(out, name+" "+protoEuro(sums[name]))
	}
	return strings.Join(out, " · ")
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
