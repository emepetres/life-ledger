package bank_test

import (
	"testing"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
)

func TestBankAccountLabel(t *testing.T) {
	const iban = "ES0000000000000000001234"
	for name, tc := range map[string]struct {
		account bank.Account
		want    string
	}{
		"tag before name":     {bank.Account{Bank: "Made-up Bank", IBAN: iban, Name: "Joint", Tag: "home"}, "@home"},
		"name":                {bank.Account{Bank: "Made-up Bank", IBAN: iban, Name: "Joint"}, "Joint"},
		"bank and digits":     {bank.Account{Bank: "Made-up Bank", IBAN: iban, Currency: "EUR"}, "Made-up Bank ··1234"},
		"no IBAN":             {bank.Account{Bank: "Made-up Bank", Currency: "USD"}, "Made-up Bank (USD, no IBAN)"},
		"no IBAN or currency": {bank.Account{Bank: "Made-up Bank"}, "Made-up Bank (no IBAN)"},
		"several currencies":  {bank.Account{Bank: "Made-up Bank", Currency: "XXX"}, "Made-up Bank (no IBAN)"},
		"a very short IBAN":   {bank.Account{Bank: "Made-up Bank", IBAN: "12"}, "Made-up Bank ··12"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := tc.account.Label(); got != tc.want {
				t.Errorf("Label() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBankConnectionEnds(t *testing.T) {
	until := time.Date(2026, 7, 21, 12, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		state bank.State
		now   time.Time
		want  bool
	}{
		"before its time":          {bank.Active, until.Add(-time.Second), false},
		"at its time":              {bank.Active, until, true},
		"ended early, at the bank": {bank.Ended, until.Add(-time.Hour), true},
	} {
		t.Run(name, func(t *testing.T) {
			if got := (bank.Connection{State: tc.state, ValidUntil: until}).HasEnded(tc.now); got != tc.want {
				t.Errorf("HasEnded() = %v, want %v", got, tc.want)
			}
		})
	}
}
