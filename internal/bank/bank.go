// Package bank is the domain of what is read from Javi's banks (ADR-0017): Bank
// connections, Bank accounts and Bank transactions. It does no I/O and does not
// know the provider.
package bank

import (
	"strings"
	"time"
)

// State is whether the bank still accepts a Bank connection.
type State string

const (
	Active State = "active"
	// Ended is a connection that stopped working before its time, such as one that
	// Javi withdrew at the bank. Use Connection.HasEnded, which also looks at the date.
	Ended State = "ended"
)

// Connection is the permission to read the Bank accounts of one bank. There is one
// for each bank: renewing changes it.
type Connection struct {
	ID int64
	// Bank and Country identify the bank.
	Bank    string
	Country string
	// SessionID is the provider's session, new each time it is renewed.
	SessionID string
	// ValidUntil is when it ends.
	ValidUntil time.Time
	State      State
	// LastError is the code of what last went wrong, or "".
	LastError string
	// NotDownloadedSince is the last correct download of whichever of its accounts has
	// waited longest for one, or when that account was first stored if it had none. Zero
	// if no account can be read.
	NotDownloadedSince time.Time
}

// HasEnded reports whether the connection no longer works at now.
func (c Connection) HasEnded(now time.Time) bool {
	return c.State == Ended || !now.Before(c.ValidUntil)
}

// Account is a Bank account.
type Account struct {
	ID           int64
	ConnectionID int64
	// Bank is the name of its bank.
	Bank string
	// IdentificationHash is the provider's stable identification: the same after
	// renewing, unlike UID.
	IdentificationHash string
	// UID names the account in the provider's current session. Empty if the bank gives
	// the account but not its transactions.
	UID string
	// IBAN is empty if the bank gives none.
	IBAN string
	// Currency is "XXX" for an account with several.
	Currency string
	// Name and Tag are the ones Javi gives it, or "".
	Name string
	Tag  string
	// CoveredUntil is the day up to which it is downloaded without gaps. Zero if it
	// never was.
	CoveredUntil time.Time
	// DownloadedAt is when it was last downloaded correctly. Zero if it never was.
	DownloadedAt time.Time
	// DownloadError is the code of why the last download did not end well, or "" if it
	// did or there was none. It is DownloadInterrupted from the start of a download
	// until its end, so that one cut by a restart does not look as running.
	DownloadError string
	// ReadAt is when it was last asked to the bank, whatever came out, and Reads how many
	// times on that day. Zero if it never was.
	ReadAt time.Time
	Reads  int
	// Connected is false when the bank no longer gave it on the last renewal.
	Connected bool
}

// Codes of Account.DownloadError, apart from the provider's own.
const (
	DownloadInterrupted = "INTERRUPTED"
	DownloadFailed      = "FAILED"
)

// Readable reports whether its Bank transactions can be downloaded, if its Bank
// connection has not ended.
func (a Account) Readable() bool { return a.Connected && a.UID != "" }

// Label is the short text that tells the account apart: its tag, as "@tag", or its name,
// or its bank and the last four digits of its IBAN.
func (a Account) Label() string {
	switch {
	case a.Tag != "":
		return "@" + a.Tag
	case a.Name != "":
		return a.Name
	case a.IBAN != "":
		return a.Bank + " ··" + a.IBAN[max(0, len(a.IBAN)-4):]
	}
	var about []string
	if a.Currency != "" && a.Currency != "XXX" {
		about = append(about, a.Currency)
	}
	return a.Bank + " (" + strings.Join(append(about, "no IBAN"), ", ") + ")"
}

// Direction is whether a Bank transaction took money out of the account or put it in.
type Direction string

const (
	Debit  Direction = "debit"
	Credit Direction = "credit"
)

// Transaction is a Bank transaction, as the bank reported it. Only BookingDate,
// Amount, Currency and Direction are always there; any other is empty, or zero for a
// date, if the bank did not give it.
type Transaction struct {
	ID        int64
	AccountID int64
	// Reference is the bank's. It may be missing, repeated or changed (ADR-0017).
	Reference       string
	BookingDate     time.Time
	ValueDate       time.Time
	TransactionDate time.Time
	// Amount is never negative, in minor units of Currency.
	Amount    int64
	Currency  string
	Direction Direction
	Text      string
	// The creditor received the money and the debtor paid it.
	CreditorName    string
	CreditorIBAN    string
	DebtorName      string
	DebtorIBAN      string
	BankCode        string
	ReferenceNumber string
	ExchangeRate    string
	// Raw is the transaction as the provider returned it, in JSON, without any balance.
	Raw string
}
