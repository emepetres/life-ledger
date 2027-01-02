package expense_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/emepetres/life-ledger/internal/expense"
)

// today is a fixed injected "now" so date-relative cases are deterministic.
// 2026-07-21 is a Tuesday; well clear of month/year boundaries.
var today = time.Date(2026, 7, 21, 12, 30, 0, 0, time.UTC)

// day builds a calendar-day time in the same location Parse uses, for comparing
// resolved dates.
func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// loadMadrid is production's time zone.
func loadMadrid(t *testing.T) *time.Location {
	t.Helper()
	madrid, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatalf("loading Europe/Madrid: %v", err)
	}
	return madrid
}

func TestParse(t *testing.T) {
	tests := []struct {
		name         string
		raw          string
		wantAmount   int
		wantHasAmt   bool
		wantDesc     string
		wantAccount  string
		wantIsIncome bool
		wantIsSettle bool
		wantDate     time.Time
		wantErrs     []expense.ParseError
	}{
		{
			name:       "amount with dot decimal and description",
			raw:        "12.50 coffee",
			wantAmount: 1250, wantHasAmt: true, wantDesc: "coffee", wantDate: day(2026, 7, 21),
		},
		{
			name:       "amount with comma decimal equals dot",
			raw:        "12,50 coffee",
			wantAmount: 1250, wantHasAmt: true, wantDesc: "coffee", wantDate: day(2026, 7, 21),
		},
		{
			name:       "integer amount, multi-word description",
			raw:        "5 cervezas entrelineas",
			wantAmount: 500, wantHasAmt: true, wantDesc: "cervezas entrelineas", wantDate: day(2026, 7, 21),
		},
		{
			name:       "single fractional digit scales to two",
			raw:        "7.6 helados",
			wantAmount: 760, wantHasAmt: true, wantDesc: "helados", wantDate: day(2026, 7, 21),
		},
		{
			name:       "more than two fractional digits round to the nearest cent (up)",
			raw:        "12.567 thing",
			wantAmount: 1257, wantHasAmt: true, wantDesc: "thing", wantDate: day(2026, 7, 21),
		},
		{
			name:       "more than two fractional digits round to the nearest cent (down)",
			raw:        "12.564 thing",
			wantAmount: 1256, wantHasAmt: true, wantDesc: "thing", wantDate: day(2026, 7, 21),
		},
		{
			name:       "rounding carries across the euro boundary",
			raw:        "3.999 thing",
			wantAmount: 400, wantHasAmt: true, wantDesc: "thing", wantDate: day(2026, 7, 21),
		},
		{
			name:       "sub-cent half rounds up",
			raw:        "0.005 thing",
			wantAmount: 1, wantHasAmt: true, wantDesc: "thing", wantDate: day(2026, 7, 21),
		},
		{
			name:       "relative date -1 is yesterday",
			raw:        "10 lunch -1",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "lunch", wantDate: day(2026, 7, 20),
		},
		{
			name:       "relative date -0 is today",
			raw:        "10 lunch -0",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "lunch", wantDate: day(2026, 7, 21),
		},
		{
			name:       "DD/MM most recent past this year",
			raw:        "10 lunch 17/7",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "lunch", wantDate: day(2026, 7, 17),
		},
		{
			name:       "DD/MM equal to today resolves to today",
			raw:        "10 lunch 21/7",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "lunch", wantDate: day(2026, 7, 21),
		},
		{
			name:       "DD/MM in the future rolls back a year",
			raw:        "10 gift 24/12",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "gift", wantDate: day(2025, 12, 24),
		},
		{
			name:       "DD/MM/YYYY overrides the inferred year, future allowed",
			raw:        "10 gift 24/12/2030",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "gift", wantDate: day(2030, 12, 24),
		},
		{
			name:       "DD/MM/YYYY can name a more-than-a-year-old date",
			raw:        "10 gift 1/1/2020",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "gift", wantDate: day(2020, 1, 1),
		},
		{
			name:       "account tag",
			raw:        "10 lunch @work",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "lunch", wantAccount: "work", wantDate: day(2026, 7, 21),
		},
		{
			name:       "hyphenated account is a single token",
			raw:        "10 lunch @credit-card",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "lunch", wantAccount: "credit-card", wantDate: day(2026, 7, 21),
		},
		{
			name:       "a standalone star is no marker any more: it stays in the description",
			raw:        "10 lunch *",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "lunch *", wantDate: day(2026, 7, 21),
		},
		{
			name:       "markers float in arbitrary order",
			raw:        "10 @work lunch -1",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "lunch", wantAccount: "work", wantDate: day(2026, 7, 20),
		},
		{
			name:       "multiple bare numbers: first is amount, rest stay in description",
			raw:        "12 gallo 5 rojo",
			wantAmount: 1200, wantHasAmt: true, wantDesc: "gallo 5 rojo", wantDate: day(2026, 7, 21),
		},
		{
			name:       "omitted date defaults to today",
			raw:        "10 lunch",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "lunch", wantDate: day(2026, 7, 21),
		},
		{
			name:       "leading minus is a date offset, never a negative amount",
			raw:        "-1 coffee",
			wantAmount: 0, wantHasAmt: false, wantDesc: "coffee", wantDate: day(2026, 7, 20),
			wantErrs: []expense.ParseError{expense.ErrNoAmount},
		},
		{
			name:       "zero is not a positive amount; stays in description, no amount",
			raw:        "0 coffee",
			wantHasAmt: false, wantDesc: "0 coffee", wantDate: day(2026, 7, 21),
			wantErrs: []expense.ParseError{expense.ErrNoAmount},
		},
		{
			name:       "zero rejected, later positive number becomes the amount",
			raw:        "0 5 coffee",
			wantAmount: 500, wantHasAmt: true, wantDesc: "0 coffee", wantDate: day(2026, 7, 21),
		},
		{
			name:       "no amount error",
			raw:        "coffee please",
			wantHasAmt: false, wantDesc: "coffee please", wantDate: day(2026, 7, 21),
			wantErrs: []expense.ParseError{expense.ErrNoAmount},
		},
		{
			name:       "empty description error (amount only)",
			raw:        "12.50",
			wantAmount: 1250, wantHasAmt: true, wantDesc: "", wantDate: day(2026, 7, 21),
			wantErrs: []expense.ParseError{expense.ErrEmptyDescription},
		},
		{
			name:       "empty description error with only markers left",
			raw:        "12.50 @work -1",
			wantAmount: 1250, wantHasAmt: true, wantDesc: "", wantAccount: "work", wantDate: day(2026, 7, 20),
			wantErrs: []expense.ParseError{expense.ErrEmptyDescription},
		},
		{
			name:       "two date tokens error, first still resolves",
			raw:        "10 lunch -1 17/7",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "lunch", wantDate: day(2026, 7, 20),
			wantErrs: []expense.ParseError{expense.ErrTwoDateTokens},
		},
		{
			name:       "two account tokens error, first kept",
			raw:        "10 lunch @work @home",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "lunch", wantAccount: "work", wantDate: day(2026, 7, 21),
			wantErrs: []expense.ParseError{expense.ErrTwoAccounts},
		},
		{
			name:     "multiple errors surfaced together in fixed order",
			raw:      "@work @home",
			wantDesc: "", wantAccount: "work", wantDate: day(2026, 7, 21),
			wantErrs: []expense.ParseError{expense.ErrNoAmount, expense.ErrEmptyDescription, expense.ErrTwoAccounts},
		},
		{
			name:       "leading + before the first number marks an income",
			raw:        "+30 Bob's share",
			wantAmount: 3000, wantHasAmt: true, wantDesc: "Bob's share", wantIsIncome: true, wantDate: day(2026, 7, 21),
		},
		{
			name:       "income with comma decimal, floating account and date offset",
			raw:        "+12,50 x @bbva -2",
			wantAmount: 1250, wantHasAmt: true, wantDesc: "x", wantAccount: "bbva", wantIsIncome: true, wantDate: day(2026, 7, 19),
		},
		{
			name:       "leading = before the first number marks a settlement",
			raw:        "=40 devolución",
			wantAmount: 4000, wantHasAmt: true, wantDesc: "devolución", wantIsSettle: true, wantDate: day(2026, 7, 21),
		},
		{
			name:       "settlement with comma decimal, floating account and date offset",
			raw:        "=12,50 x @bbva -2",
			wantAmount: 1250, wantHasAmt: true, wantDesc: "x", wantAccount: "bbva", wantIsSettle: true, wantDate: day(2026, 7, 19),
		},
		{
			name:       "equals on a non-first number stays in the description",
			raw:        "10 lunch =5",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "lunch =5", wantDate: day(2026, 7, 21),
		},
		{
			name:       "plus only marks the first bare number, not a later one",
			raw:        "coffee +5 for 2",
			wantAmount: 500, wantHasAmt: true, wantDesc: "coffee for 2", wantIsIncome: true, wantDate: day(2026, 7, 21),
		},
		{
			name:       "plus on a non-first number stays in the description",
			raw:        "10 lunch +5",
			wantAmount: 1000, wantHasAmt: true, wantDesc: "lunch +5", wantDate: day(2026, 7, 21),
		},
		{
			name:       "leading minus is a date offset even before a bare amount, not an income",
			raw:        "-1 12 coffee",
			wantAmount: 1200, wantHasAmt: true, wantDesc: "coffee", wantDate: day(2026, 7, 20),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := expense.Parse(tt.raw, today)

			if got.Amount != tt.wantAmount {
				t.Errorf("Amount = %d, want %d", got.Amount, tt.wantAmount)
			}
			if got.HasAmount != tt.wantHasAmt {
				t.Errorf("HasAmount = %v, want %v", got.HasAmount, tt.wantHasAmt)
			}
			if got.Description != tt.wantDesc {
				t.Errorf("Description = %q, want %q", got.Description, tt.wantDesc)
			}
			if got.Account != tt.wantAccount {
				t.Errorf("Account = %q, want %q", got.Account, tt.wantAccount)
			}
			if got.IsIncome != tt.wantIsIncome {
				t.Errorf("IsIncome = %v, want %v", got.IsIncome, tt.wantIsIncome)
			}
			if got.IsSettlement != tt.wantIsSettle {
				t.Errorf("IsSettlement = %v, want %v", got.IsSettlement, tt.wantIsSettle)
			}
			if !got.Date.Equal(tt.wantDate) {
				t.Errorf("Date = %s, want %s", got.Date.Format("2006-01-02"), tt.wantDate.Format("2006-01-02"))
			}
			if !reflect.DeepEqual(got.Errors, tt.wantErrs) {
				t.Errorf("Errors = %v, want %v", got.Errors, tt.wantErrs)
			}
			if wantOK := len(tt.wantErrs) == 0; got.OK() != wantOK {
				t.Errorf("OK() = %v, want %v", got.OK(), wantOK)
			}
		})
	}
}

// TestParseDateResolutionAcrossYearBoundary pins the "logged a few days late in
// January" case from ADR-0002: a DD/MM in December, parsed in January, is last
// year's date.
func TestParseDateResolutionAcrossYearBoundary(t *testing.T) {
	jan := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	got := expense.Parse("10 gift 24/12", jan)
	want := day(2025, 12, 24)
	if !got.Date.Equal(want) {
		t.Errorf("Date = %s, want %s", got.Date.Format("2006-01-02"), want.Format("2006-01-02"))
	}
}

// TestParseLeapDayResolution pins that a year-less 29/02 is the most recent 29
// February that exists at or before today, however old, and never 1 March. The
// neighbouring dates keep the ordinary one-year roll-back.
func TestParseLeapDayResolution(t *testing.T) {
	tests := []struct {
		token string
		today time.Time
		want  time.Time
	}{
		{"29/02", day(2028, 2, 29), day(2028, 2, 29)}, // the day itself
		{"29/02", day(2028, 12, 31), day(2028, 2, 29)},
		{"29/02", day(2029, 1, 1), day(2028, 2, 29)},
		{"29/02", day(2029, 2, 28), day(2028, 2, 29)},
		{"29/2", day(2029, 2, 28), day(2028, 2, 29)}, // as EntryLine renders it
		{"29/02", day(2029, 3, 1), day(2028, 2, 29)},
		{"29/02", day(2030, 7, 21), day(2028, 2, 29)},
		{"29/02", day(2028, 2, 28), day(2024, 2, 29)}, // this year's is still ahead
		{"29/02", day(2103, 7, 21), day(2096, 2, 29)}, // 2100 is not a leap year
		{"28/02", day(2029, 2, 27), day(2028, 2, 28)}, // ordinary roll-back
		{"01/03", day(2029, 2, 28), day(2028, 3, 1)},  // ordinary roll-back
		{"01/03", day(2028, 2, 29), day(2027, 3, 1)},  // ordinary roll-back
		{"31/12", day(2029, 1, 1), day(2028, 12, 31)}, // ordinary roll-back
	}
	for _, tt := range tests {
		t.Run(tt.token+" on "+tt.today.Format("2006-01-02"), func(t *testing.T) {
			got := expense.Parse("10 gift "+tt.token, tt.today)
			if !got.OK() || !got.Date.Equal(tt.want) {
				t.Errorf("Date = %s, errors %v; want %s", got.Date.Format("2006-01-02"), got.Errors, tt.want.Format("2006-01-02"))
			}
		})
	}
}

// TestParseIsPure verifies Parse does not mutate shared state: the same input
// and today yield an equal result on repeated calls, and the injected today is
// unchanged.
func TestParseIsPure(t *testing.T) {
	in := "12,50 lunch @work * -2"
	before := today
	first := expense.Parse(in, today)
	second := expense.Parse(in, today)
	if !reflect.DeepEqual(first, second) {
		t.Errorf("Parse not deterministic:\n first  = %+v\n second = %+v", first, second)
	}
	if !today.Equal(before) {
		t.Errorf("Parse mutated injected today: %s != %s", today, before)
	}
}

// TestParseDateIsZoneFree pins that a parsed date is the same value the store
// reads back (UTC midnight) whatever zone "now" is in, so fresh and stored
// records compare by calendar day. "now" is just past midnight in Madrid, when
// UTC is still on the day before: the user's day wins.
func TestParseDateIsZoneFree(t *testing.T) {
	now := time.Date(2026, 10, 5, 0, 30, 0, 0, loadMadrid(t))

	for raw, want := range map[string]time.Time{
		"5 coffee":           day(2026, 10, 5),
		"5 coffee -1":        day(2026, 10, 4),
		"5 coffee 5/10":      day(2026, 10, 5),
		"5 coffee 6/10":      day(2025, 10, 6),
		"5 coffee 5/10/2025": day(2025, 10, 5),
	} {
		if got := expense.Parse(raw, now).Date; got != want {
			t.Errorf("Parse(%q).Date = %v, want %v", raw, got, want)
		}
	}
}

// A tag given on its own is the one the entry line would read.
func TestParseTagFollowsTheEntryLine(t *testing.T) {
	for in, want := range map[string]string{
		"home": "home", "@home": "home", "  @home ": "home", "Ñandú": "Ñandú", "a.b-c": "a.b-c", "@@x": "@x", "": "", "  ": "",
	} {
		got, ok := expense.ParseTag(in)
		if !ok || got != want {
			t.Errorf("ParseTag(%q) = %q, %v; want %q", in, got, ok, want)
		}
		if want != "" {
			if p := expense.Parse("1 x @"+want, today); p.Account != want {
				t.Errorf("the entry line reads @%s as %q", want, p.Account)
			}
		}
	}
	for _, in := range []string{"@", "my home", "@my home", "@home @work", "a\u00a0b"} {
		if got, ok := expense.ParseTag(in); ok {
			t.Errorf("ParseTag(%q) = %q, want it refused", in, got)
		}
	}
}
