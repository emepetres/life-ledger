package bank_test

import (
	"slices"
	"testing"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
)

// tx is a made-up payment of 12.30 EUR on a day of July 2026.
func tx(reference string, day int, text string) bank.Transaction {
	return bank.Transaction{
		Reference: reference, BookingDate: time.Date(2026, 7, day, 0, 0, 0, 0, time.UTC),
		Amount: 1230, Currency: "EUR", Direction: bank.Debit, Text: text,
	}
}

func with(t bank.Transaction, change func(*bank.Transaction)) bank.Transaction {
	change(&t)
	return t
}

func TestNewTransactions(t *testing.T) {
	type txs = []bank.Transaction
	coffee := tx("r1", 1, "coffee")
	for name, tc := range map[string]struct {
		stored, downloaded, want txs
		doubtful                 int
	}{
		"nothing stored":         {nil, txs{coffee, tx("r2", 2, "bread")}, txs{coffee, tx("r2", 2, "bread")}, 0},
		"the same again":         {txs{coffee}, txs{coffee}, nil, 0},
		"a late one":             {txs{coffee, tx("r3", 3, "rent")}, txs{coffee, tx("r2", 2, "bread"), tx("r3", 3, "rent")}, txs{tx("r2", 2, "bread")}, 0},
		"no reference":           {txs{tx("", 1, "coffee")}, txs{tx("", 1, "coffee")}, nil, 0},
		"the reference appeared": {txs{tx("", 1, "coffee")}, txs{coffee}, nil, 0},
		"the reference vanished": {txs{coffee}, txs{tx("", 1, "coffee")}, nil, 0},
		"the reference changed":  {txs{coffee}, txs{tx("other", 1, "coffee")}, nil, 0},
		"only the text changed":  {txs{coffee}, txs{tx("r1", 1, "COFFEE SHOP")}, nil, 0},

		"two identical payments, both stored":  {txs{tx("", 1, "coffee"), tx("", 1, "coffee")}, txs{tx("", 1, "coffee"), tx("", 1, "coffee")}, nil, 0},
		"two identical payments, one stored":   {txs{tx("", 1, "coffee")}, txs{tx("", 1, "coffee"), tx("", 1, "coffee")}, txs{tx("", 1, "coffee")}, 0},
		"two identical payments, none stored":  {nil, txs{tx("", 1, "coffee"), tx("", 1, "coffee")}, txs{tx("", 1, "coffee"), tx("", 1, "coffee")}, 0},
		"identical but for their reference":    {txs{coffee}, txs{tx("r2", 1, "coffee"), coffee}, txs{tx("r2", 1, "coffee")}, 0},
		"no reference and another text":        {txs{tx("", 1, "coffee")}, txs{tx("", 1, "bread")}, txs{tx("", 1, "bread")}, 0},
		"a reference takes its own match only": {txs{coffee, tx("r2", 1, "bread")}, txs{tx("r2", 1, "coffee"), tx("r1", 1, "bread")}, nil, 0},

		// The bank corrected one, or repeats its references: both stay, in doubt.
		"corrected amount": {txs{coffee}, txs{with(coffee, func(t *bank.Transaction) { t.Amount = 1240 })},
			txs{with(coffee, func(t *bank.Transaction) { t.Amount = 1240 })}, 1},
		"corrected date":                       {txs{coffee}, txs{tx("r1", 2, "coffee")}, txs{tx("r1", 2, "coffee")}, 1},
		"corrected direction":                  {txs{coffee}, txs{with(coffee, func(t *bank.Transaction) { t.Direction = bank.Credit })}, txs{with(coffee, func(t *bank.Transaction) { t.Direction = bank.Credit })}, 1},
		"another currency":                     {txs{coffee}, txs{with(coffee, func(t *bank.Transaction) { t.Currency = "USD" })}, txs{with(coffee, func(t *bank.Transaction) { t.Currency = "USD" })}, 1},
		"a reference repeated in one download": {nil, txs{coffee, tx("r1", 2, "bread")}, txs{coffee, tx("r1", 2, "bread")}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			got, doubtful := bank.NewTransactions(tc.downloaded, tc.stored)
			if !slices.Equal(got, tc.want) {
				t.Errorf("new = %+v\nwant  %+v", got, tc.want)
			}
			if doubtful != tc.doubtful {
				t.Errorf("doubtful = %d, want %d", doubtful, tc.doubtful)
			}
		})
	}
}

func TestParseAmountIsExact(t *testing.T) {
	for _, tc := range []struct {
		text, currency string
		want           int64
	}{
		{"1.23", "EUR", 123}, {"1.2", "EUR", 120}, {"1", "EUR", 100}, {"0.07", "EUR", 7}, {"1.2300", "EUR", 123},
		{"90071992547409.93", "EUR", 9007199254740993}, // a float64 would lose the last cent
		{"1500", "JPY", 1500}, {"1500.00", "JPY", 1500}, {"1.234", "KWD", 1234},
	} {
		if got, err := bank.ParseAmount(tc.text, tc.currency); err != nil || got != tc.want {
			t.Errorf("ParseAmount(%q, %s) = %d, %v; want %d", tc.text, tc.currency, got, err, tc.want)
		}
	}
	for _, text := range []string{"", ".", "1.234", "1,23", "-1.00", "+1.00", "1e3", "abc", "1.2.3", "99999999999999999999"} {
		if got, err := bank.ParseAmount(text, "EUR"); err == nil {
			t.Errorf("ParseAmount(%q) = %d, want an error", text, got)
		}
	}
}

func TestFormatAmountReadsBackTheSame(t *testing.T) {
	for _, tc := range []struct {
		amount   int64
		currency string
		want     string
	}{
		{123, "EUR", "1.23"}, {7, "EUR", "0.07"}, {0, "EUR", "0.00"}, {9007199254740993, "EUR", "90071992547409.93"},
		{1500, "JPY", "1500"}, {0, "JPY", "0"}, {1234, "KWD", "1.234"}, {5, "KWD", "0.005"},
	} {
		if got := bank.FormatAmount(tc.amount, tc.currency); got != tc.want {
			t.Errorf("FormatAmount(%d, %s) = %q, want %q", tc.amount, tc.currency, got, tc.want)
		}
	}
}
