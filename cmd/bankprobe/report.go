package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// dl is one download of one account.
type dl struct {
	run
	result
	dir string
	txs []tx // in the order of the bank, without unclear copies
	// counted while loading
	empty, notBooked, copies int
}

type tx struct {
	fields                        map[string]any
	ref, date, amount, sign, text string
	truth                         string // only the demo knows it
}

// content is what the second key is made of, before the account and counter.
func (t tx) content() string { return strings.Join([]string{t.date, t.amount, t.sign, t.text}, "\x00") }

// truthOf is set by the demo: page -> real identity of each movement in it.
var truthOf func(raw []byte) []string

func loadRun(dir string) []dl {
	var r run
	if loadJSON(filepath.Join(dir, "run.json"), &r) != nil {
		return nil
	}
	folders, _ := filepath.Glob(filepath.Join(dir, "account-*"))
	sort.Strings(folders)
	var out []dl
	for _, f := range folders {
		d := dl{run: r, dir: dir}
		if loadJSON(filepath.Join(f, "result.json"), &d.result) != nil {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(f, "page-*.json"))
		sort.Strings(files)
		seen := map[string]bool{}
		for _, file := range files {
			raw, _ := os.ReadFile(file)
			var page struct {
				Transactions []map[string]any `json:"transactions"`
			}
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			if dec.Decode(&page) != nil {
				d.Complete, d.Error = false, "UNREADABLE_PAGE"
				continue
			}
			if len(page.Transactions) == 0 {
				d.empty++
			}
			var truth []string
			if truthOf != nil {
				truth = truthOf(raw)
			}
			for i, m := range page.Transactions {
				if str(m["status"]) != "BOOK" {
					d.notBooked++
					continue
				}
				t := newTx(m)
				if truth != nil {
					t.truth = truth[i]
				}
				// Same reference and same everything: it may be one movement sent
				// twice, or two. Count it, and leave it out of the key tests.
				whole := map[string]any{}
				for k, v := range m {
					if k != "transaction_id" {
						whole[k] = v
					}
				}
				id := canon(whole)
				if t.ref != "" && seen[id] {
					d.copies++
					continue
				}
				seen[id] = true
				d.txs = append(d.txs, t)
			}
		}
		out = append(out, d)
	}
	return out
}

func str(v any) string { s, _ := v.(string); return s }

func canon(v any) string { b, _ := json.Marshal(v); return string(b) }

func newTx(m map[string]any) tx {
	t := tx{fields: m, ref: strings.TrimSpace(str(m["entry_reference"])), sign: str(m["credit_debit_indicator"])}
	for _, f := range []string{"booking_date", "value_date", "transaction_date"} {
		if t.date = str(m[f]); t.date != "" {
			break
		}
	}
	if a, ok := m["transaction_amount"].(map[string]any); ok {
		n := str(a["amount"])
		if strings.Contains(n, ".") {
			n = strings.TrimRight(strings.TrimRight(n, "0"), ".")
		}
		t.amount = n + " " + str(a["currency"])
	}
	if lines, ok := m["remittance_information"].([]any); ok {
		parts := make([]string, len(lines))
		for i, l := range lines {
			parts[i] = str(l)
		}
		t.text = strings.Join(parts, "\n")
	}
	return t
}

func span(txs []tx) (first, last string) {
	for _, t := range txs {
		if t.date == "" {
			continue
		}
		if first == "" || t.date < first {
			first = t.date
		}
		last = max(last, t.date)
	}
	return
}

// ---- The two keys ----

func refKeys(txs []tx) []string {
	out := make([]string, len(txs))
	for i, t := range txs {
		out[i] = t.ref
	}
	return out
}

func contentKeys(txs []tx) []string {
	out, n := make([]string, len(txs)), map[string]int{}
	for i, t := range txs {
		n[t.content()]++
		out[i] = fmt.Sprintf("%s\x00%d", t.content(), n[t.content()])
	}
	return out
}

// score says what happens when a download is stored with one of the keys.
type score struct{ dup, lost, noKey int }

func (s *score) add(o score) { s.dup += o.dup; s.lost += o.lost; s.noKey += o.noKey }

// simulate stores the earlier download and then the later one. same[i] is the
// position in earlier of the movement later[i], or -1 if it is a new one.
func simulate(earlier, later []tx, same []int, keys func([]tx) []string) score {
	var s score
	stored := map[string]bool{}
	for _, k := range keys(earlier) {
		stored[k] = true
	}
	first, _ := span(earlier)
	for i, k := range keys(later) {
		switch {
		case later[i].date < first: // the earlier download did not reach it
		case k == "":
			s.noKey++
		case same[i] >= 0 && !stored[k]:
			s.dup++ // a movement we had, stored again
			stored[k] = true
		case same[i] < 0 && stored[k]:
			s.lost++ // a new movement, taken for one we had
		default:
			stored[k] = true
		}
	}
	return s
}

// match finds the movements that are in both downloads without trusting either
// key: first those with equal content, then those where one thing changed.
func match(earlier, later []tx) (same []int, used []bool) {
	same, used = make([]int, len(later)), make([]bool, len(earlier))
	for i := range same {
		same[i] = -1
	}
	rules := []func(tx) string{
		func(t tx) string { return t.content() + "\x00" + t.ref },
		func(t tx) string { return t.content() },
		func(t tx) string { // the text or the date changed, the reference did not
			if t.ref == "" {
				return ""
			}
			return t.ref + "\x00" + t.amount + "\x00" + t.sign
		},
		func(t tx) string { return t.date + "\x00" + t.amount + "\x00" + t.sign }, // text and reference changed
	}
	from, _ := span(later)
	for n, rule := range rules {
		free := map[string][]int{}
		for i, t := range earlier {
			// The looser rules may only explain a movement that disappeared, not
			// one that is just older than the later download.
			if n >= 2 && t.date <= from {
				continue
			}
			if k := rule(t); !used[i] && k != "" {
				free[k] = append(free[k], i)
			}
		}
		for i, t := range later {
			if k := rule(t); same[i] < 0 && len(free[k]) > 0 {
				same[i], free[k] = free[k][0], free[k][1:]
				used[same[i]] = true
			}
		}
	}
	// Date and reference changed: the same text and amount at most 5 days away.
	for i, t := range later {
		for j, e := range earlier {
			if same[i] < 0 && !used[j] && t.text == e.text && t.amount == e.amount && t.sign == e.sign && daysApart(t.date, e.date) <= 5 && e.date > from {
				same[i], used[j] = j, true
			}
		}
	}
	return
}

func daysApart(a, b string) int {
	x, e1 := time.Parse(time.DateOnly, a)
	y, e2 := time.Parse(time.DateOnly, b)
	if e1 != nil || e2 != nil {
		return 1 << 30
	}
	return int(max(x.Sub(y), y.Sub(x)).Hours() / 24)
}

// ---- Comparisons ----

type comparison struct {
	a, b                     *dl
	reconnected              bool
	both, newer, late, gone  int
	ref, content             score
	trueRef, trueContent     score // only in the demo
	equal, changed           map[string]int
	textOnlySpaces, txtDiffs int
}

func compareTwo(a, b *dl) comparison {
	same, used := match(a.txs, b.txs)
	c := comparison{a: a, b: b, reconnected: a.SessionRun != b.SessionRun, equal: map[string]int{}, changed: map[string]int{}}
	c.ref, c.content = simulate(a.txs, b.txs, same, refKeys), simulate(a.txs, b.txs, same, contentKeys)
	first, last := span(a.txs)
	for i, j := range same {
		t := b.txs[i]
		if j < 0 {
			if t.date >= first {
				c.newer++
				if t.date < last {
					c.late++
				}
			}
			continue
		}
		c.both++
		old := a.txs[j]
		fields := map[string]bool{}
		for f := range t.fields {
			fields[f] = true
		}
		for f := range old.fields {
			fields[f] = true
		}
		for f := range fields {
			if canon(t.fields[f]) == canon(old.fields[f]) {
				if t.fields[f] != nil {
					c.equal[f]++
				}
				continue
			}
			c.changed[f]++
		}
		if t.text != old.text {
			c.txtDiffs++
			if loose(t.text) == loose(old.text) {
				c.textOnlySpaces++
			}
		}
	}
	from, _ := span(b.txs)
	for j, t := range a.txs {
		if !used[j] && t.date > from {
			c.gone++
		}
	}
	if truthOf != nil {
		at, pos := make([]int, len(b.txs)), map[string]int{}
		for j, t := range a.txs {
			pos[t.truth] = j + 1
		}
		for i, t := range b.txs {
			at[i] = pos[t.truth] - 1
		}
		c.trueRef, c.trueContent = simulate(a.txs, b.txs, at, refKeys), simulate(a.txs, b.txs, at, contentKeys)
	}
	return c
}

func loose(s string) string {
	words := strings.Fields(strings.ToLower(s))
	sort.Strings(words)
	return strings.Join(words, " ")
}

// ---- The report ----

// Only these names are printed: anything else a bank sends stays private.
var documented = strings.Fields(`entry_reference booking_date value_date transaction_date transaction_amount
credit_debit_indicator remittance_information transaction_id balance_after_transaction bank_transaction_code
merchant_category_code creditor creditor_account creditor_agent debtor debtor_account debtor_agent
reference_number reference_number_schema debtor_account_additional_identification
creditor_account_additional_identification exchange_rate note`)

var (
	positional = regexp.MustCompile(`^\d{4}-?\d{2}-?\d{2}[-._/ ]?\d{1,4}$`)
	cardText   = regexp.MustCompile(`(?i)\b(tarj(eta)?|compra|card|visa|mastercard)\b`)
	types      = map[string]string{"CACC": "current account", "CARD": "card account", "SVGS": "savings account", "LOAN": "loan", "CASH": "cash account"}
)

type accountReport struct {
	label string
	dls   []*dl
	comps []comparison
}

func compare(showNames bool) error {
	if err := prepareDir(); err != nil {
		return err
	}
	text, _, err := buildReport(showNames)
	if err != nil {
		return err
	}
	path := filepath.Join(dataDir, "report.md")
	if err := save(path, []byte(text)); err != nil {
		return err
	}
	fmt.Print(text)
	fmt.Fprintf(os.Stderr, "\nThis report is also in %s\n", path)
	return nil
}

func buildReport(showNames bool) (string, []accountReport, error) {
	var order []string
	banks := map[string]map[string]*accountReport{}
	hashes := map[string][]string{}
	consent := map[string]int64{}
	connects := map[string]int{}
	for _, dir := range runDirs() {
		var r run
		if err := loadJSON(filepath.Join(dir, "run.json"), &r); err != nil {
			return "", nil, err
		}
		if banks[r.Bank] == nil {
			banks[r.Bank] = map[string]*accountReport{}
			order = append(order, r.Bank)
		}
		var info aspsp
		if loadJSON(filepath.Join(dir, "bank.json"), &info) == nil {
			consent[r.Bank] = info.MaxConsent
			connects[r.Bank]++
		}
		for _, d := range loadRun(dir) {
			acc := banks[r.Bank][d.Hash]
			if acc == nil {
				acc = &accountReport{}
				banks[r.Bank][d.Hash] = acc
				hashes[r.Bank] = append(hashes[r.Bank], d.Hash)
			}
			acc.dls = append(acc.dls, &d)
		}
	}
	if len(order) == 0 {
		return "", nil, errors.New("nothing to compare: run connect first")
	}

	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	p("# What the banks return")
	p("\nOnly counts, date ranges, field names and error codes: no movements, no account numbers.")
	var all []accountReport
	for i, bank := range order {
		name := fmt.Sprintf("Bank %c", 'A'+i%26)
		if showNames {
			name += " (" + bank + ")"
		}
		p("\n## %s", name)
		p("\nLongest consent (`maximum_consent_validity`): %d days. Times signed in: %d.", consent[bank]/86400, connects[bank])
		if connects[bank] > 1 {
			sessions := map[string]int{}
			for _, h := range hashes[bank] {
				in := map[string]bool{}
				for _, d := range banks[bank][h].dls {
					in[d.SessionRun] = true
				}
				sessions[h] = len(in)
			}
			back := 0
			for _, n := range sessions {
				if n > 1 {
					back++
				}
			}
			p("Accounts recognised after connecting again, by `identification_hash`: %d of %d.", back, len(hashes[bank]))
		}
		for j, h := range hashes[bank] {
			acc := banks[bank][h]
			kind := types[acc.dls[0].Type]
			if kind == "" {
				kind = "other account"
			}
			acc.label = fmt.Sprintf("%s, account %d (%s)", name, j+1, kind)
			acc.compareAll()
			acc.write(p)
			all = append(all, *acc)
		}
	}
	return b.String(), all, nil
}

// compareAll compares each complete download with the one before, or with the
// fullest history so far if it is a history too.
func (acc *accountReport) compareAll() {
	var last, fullest *dl
	for _, d := range acc.dls {
		if !d.Complete || len(d.txs) == 0 {
			continue
		}
		before := last
		if d.Strategy == "longest" && fullest != nil {
			before = fullest
		}
		if before != nil {
			acc.comps = append(acc.comps, compareTwo(before, d))
		}
		last = d
		if d.Strategy == "longest" && (fullest == nil || len(d.txs) >= len(fullest.txs)) {
			fullest = d
		}
	}
}

func (acc *accountReport) write(p func(string, ...any)) {
	p("\n### %s", acc.label)

	p("\n**1. History**\n")
	p("| Download | After signing in | Movements | First | Last | Months of 2026 | Pages (empty) | Result |")
	p("|---|---|---|---|---|---|---|---|")
	var biggest *dl
	for _, d := range acc.dls {
		if biggest == nil || len(d.txs) > len(biggest.txs) {
			biggest = d
		}
		first, last := span(d.txs)
		months := map[string]bool{}
		for _, t := range d.txs {
			if strings.HasPrefix(t.date, "2026-") {
				months[t.date[:7]] = true
			}
		}
		asked := "90 days"
		if d.Strategy == "longest" {
			asked = "all history"
			if d.DateFrom != "" {
				asked += " from " + d.DateFrom
			}
		}
		state := "complete"
		if !d.Complete {
			state = "**not complete** " + d.Error
		}
		p("| %s | %s | %d | %s | %s | %d of 12 | %d (%d) | %s |", asked, age(d.At.Sub(d.SignedInAt)), len(d.txs), dash(first), dash(last), len(months), d.Pages, d.empty, state)
	}
	if len(biggest.txs) == 0 {
		p("\nNo movements in any download, so there is nothing more to say about this account.")
		return
	}

	// In one download every row is a movement, so this needs no matching.
	refs, contents := map[string][]tx{}, map[string]int{}
	var missing, shaped, extra, groups, refExtra, refOther, mcc, code, words int
	for _, t := range biggest.txs {
		contents[t.content()]++
		if t.ref == "" {
			missing++
		} else {
			refs[t.ref] = append(refs[t.ref], t)
		}
		if positional.MatchString(t.ref) {
			shaped++
		}
		if t.fields["merchant_category_code"] != nil {
			mcc++
		}
		if c := strings.ToUpper(canon(t.fields["bank_transaction_code"])); strings.Contains(c, "CCRD") || strings.Contains(c, "POSD") || cardText.MatchString(c) {
			code++
		}
		if cardText.MatchString(t.text) {
			words++
		}
	}
	for _, n := range contents {
		if n > 1 {
			groups++
			extra += n - 1
		}
	}
	for _, g := range refs {
		refExtra += len(g) - 1
		for _, t := range g[1:] {
			if t.content() != g[0].content() {
				refOther++
			}
		}
	}
	p("\n**2. Identity**\n")
	first := simulate(nil, biggest.txs, fill(len(biggest.txs)), refKeys)
	refTotal, contentTotal := first, simulate(nil, biggest.txs, fill(len(biggest.txs)), contentKeys)
	p("False duplicates: a movement we had is stored again. Lost: a movement is taken for a different one.\n")
	p("| Compared | In both | New (dated before the last one we had) | Gone | `entry_reference`: false duplicates / lost / without key | Content and counter: false duplicates / lost |")
	p("|---|---|---|---|---|---|")
	p("| One download alone | | | | %d / %d / %d | %d / %d |", first.dup, first.lost, first.noKey, contentTotal.dup, contentTotal.lost)
	var nextDay, again bool
	for _, c := range acc.comps {
		how := "same connection"
		if c.reconnected {
			how, again = "**connected again**", true
		}
		gap := c.b.At.Sub(c.a.At)
		nextDay = nextDay || gap >= 20*time.Hour
		p("| %s, %s apart | %d | %d (%d) | %d | %d / %d / %d | %d / %d |", how, age(gap), c.both, c.newer, c.late, c.gone, c.ref.dup, c.ref.lost, c.ref.noKey, c.content.dup, c.content.lost)
		refTotal.add(c.ref)
		contentTotal.add(c.content)
	}
	if len(acc.comps) > 0 {
		acc.writeFields(p)
	}
	p("\n**3. Repeats**, in the download with most movements (%d)\n", len(biggest.txs))
	p("- Same date, amount, sign and text as another one: %d groups, %d movements more than the first of each.", groups, extra)
	p("- Without `entry_reference`: %d. With one that another movement already has: %d, of which %d have a different date, amount or text.", missing, refExtra, refOther)
	p("- References that look like a date and a position: %d.", shaped)
	p("- Exact copies, reference included, left out of the key test because they may be one movement sent twice: %d. Not booked, left out: %d.", biggest.copies, biggest.notBooked)

	p("\n**4. Signs of card purchases**, in the same download\n")
	p("- Movements with a merchant category: %d; with a card code from the bank: %d; with a card word in the text: %d.", mcc, code, words)

	p("\n**Result:** `entry_reference` %s; content and counter %s.", verdict(refTotal), verdict(contentTotal))
	if len(acc.comps) == 0 || !nextDay {
		p("Not proved yet: needs a complete download at least a day after another one.")
	}
	if !again {
		p("Not proved yet: needs a complete download after connecting this bank again.")
	}
}

func (acc *accountReport) writeFields(p func(string, ...any)) {
	type count struct{ eq, ch [2]int }
	counts := map[string]*count{}
	var diffs, spaces int
	for _, c := range acc.comps {
		side := 0
		if c.reconnected {
			side = 1
		}
		diffs, spaces = diffs+c.txtDiffs, spaces+c.textOnlySpaces
		for i, m := range []map[string]int{c.equal, c.changed} {
			for f, n := range m {
				if !contains(documented, f) {
					if f == "status" {
						continue
					}
					f = "other fields"
				}
				if counts[f] == nil {
					counts[f] = &count{}
				}
				if i == 0 {
					counts[f].eq[side] += n
				} else {
					counts[f].ch[side] += n
				}
			}
		}
	}
	p("\nFields of the movements that are in both:\n")
	p("| Field | Same connection: equal / changed | Connected again: equal / changed |")
	p("|---|---|---|")
	for _, f := range append(append([]string{}, documented...), "other fields") {
		if c := counts[f]; c != nil {
			p("| `%s` | %d / %d | %d / %d |", f, c.eq[0], c.ch[0], c.eq[1], c.ch[1])
		}
	}
	if diffs > 0 {
		p("\nTexts that changed: %d, of which %d only in spaces, capitals or order of the words.", diffs, spaces)
	}
}

func verdict(s score) string {
	if s == (score{}) {
		return "gave no errors"
	}
	return fmt.Sprintf("**fails** (%d false duplicates, %d lost, %d without key)", s.dup, s.lost, s.noKey)
}

func fill(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = -1
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func age(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	if d < 48*time.Hour {
		return fmt.Sprintf("%.1f h", d.Hours())
	}
	return fmt.Sprintf("%.1f days", d.Hours()/24)
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
