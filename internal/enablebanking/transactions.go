package enablebanking

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
)

// Strategy is what the provider does when the bank does not give all the days asked
// for.
type Strategy string

const (
	// Exact fails with CodeWrongPeriod.
	Exact Strategy = "default"
	// Longest gives the days that the bank does give, without saying which are missing.
	Longest Strategy = "longest"
)

// Codes of an Error when reading transactions.
const (
	CodeWrongPeriod     = "WRONG_TRANSACTIONS_PERIOD"
	CodeBankError       = "ASPSP_ERROR"
	CodeWrongParameters = "WRONG_REQUEST_PARAMETERS"
)

// SessionEnded reports whether the session no longer works, so that only signing in
// again helps.
func (e *Error) SessionEnded() bool {
	switch e.Code {
	case "EXPIRED_SESSION", "CLOSED_SESSION", "REVOKED_SESSION", "SESSION_DOES_NOT_EXIST", "WRONG_SESSION_STATUS":
		return true
	}
	return false
}

const (
	dateLayout = "2006-01-02"
	// maxPages stops a download whose pages never end.
	maxPages = 2000
)

// Transactions reads every booked transaction of an account from a day on, following
// all the pages. uid is the account's in its current session. undated counts the booked
// ones left out because the bank gave them no booking date.
func (c *Client) Transactions(ctx context.Context, uid string, from time.Time, strategy Strategy) (list []bank.Transaction, undated int, err error) {
	query := url.Values{
		"date_from":          {from.Format(dateLayout)},
		"transaction_status": {"BOOK"},
		"strategy":           {string(strategy)},
	}
	for range maxPages {
		var page struct {
			Transactions    []json.RawMessage `json:"transactions"`
			ContinuationKey string            `json:"continuation_key"`
		}
		// Only the key changes from one page to the next, as the provider asks.
		target := "/accounts/" + url.PathEscape(uid) + "/transactions?" + query.Encode()
		if err := c.call(ctx, http.MethodGet, target, nil, &page); err != nil {
			return nil, 0, err
		}
		for _, raw := range page.Transactions {
			t, booked, err := readTransaction(raw)
			switch {
			case err != nil:
				return nil, 0, err
			case !booked:
			case t.BookingDate.IsZero():
				undated++
			default:
				list = append(list, t)
			}
		}
		// An empty page is not the end: only the lack of a key is.
		if page.ContinuationKey == "" {
			return list, undated, nil
		}
		query.Set("continuation_key", page.ContinuationKey)
	}
	return nil, 0, errors.New("the provider's pages do not end")
}

// readTransaction reads one transaction of the provider, and whether it is booked. Its
// BookingDate is zero if the bank gave none. Its errors quote nothing.
func readTransaction(raw json.RawMessage) (t bank.Transaction, booked bool, err error) {
	type party struct {
		Name string `json:"name"`
	}
	type account struct {
		IBAN string `json:"iban"`
	}
	var in struct {
		Reference string `json:"entry_reference"`
		Amount    struct {
			Amount   string `json:"amount"`
			Currency string `json:"currency"`
		} `json:"transaction_amount"`
		Direction       string  `json:"credit_debit_indicator"`
		Status          string  `json:"status"`
		BookingDate     string  `json:"booking_date"`
		ValueDate       string  `json:"value_date"`
		TransactionDate string  `json:"transaction_date"`
		Creditor        party   `json:"creditor"`
		CreditorAccount account `json:"creditor_account"`
		Debtor          party   `json:"debtor"`
		DebtorAccount   account `json:"debtor_account"`
		BankCode        struct {
			Description string `json:"description"`
			Code        string `json:"code"`
			SubCode     string `json:"sub_code"`
		} `json:"bank_transaction_code"`
		ReferenceNumber string   `json:"reference_number"`
		Text            []string `json:"remittance_information"`
		ExchangeRate    struct {
			Rate string `json:"exchange_rate"`
		} `json:"exchange_rate"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return t, false, errors.New("the provider gave an unreadable transaction")
	}
	if in.Status != "BOOK" {
		return t, false, nil
	}

	t = bank.Transaction{
		Reference:       in.Reference,
		BookingDate:     readDate(in.BookingDate),
		ValueDate:       readDate(in.ValueDate),
		TransactionDate: readDate(in.TransactionDate),
		Currency:        in.Amount.Currency,
		Text:            strings.Join(in.Text, "\n"),
		CreditorName:    in.Creditor.Name,
		CreditorIBAN:    strings.ReplaceAll(in.CreditorAccount.IBAN, " ", ""),
		DebtorName:      in.Debtor.Name,
		DebtorIBAN:      strings.ReplaceAll(in.DebtorAccount.IBAN, " ", ""),
		BankCode:        in.BankCode.Code,
		ReferenceNumber: in.ReferenceNumber,
		ExchangeRate:    in.ExchangeRate.Rate,
	}
	switch {
	case t.BankCode == "":
		t.BankCode = in.BankCode.Description
	case in.BankCode.SubCode != "":
		t.BankCode += "-" + in.BankCode.SubCode
	}

	amount := in.Amount.Amount
	switch in.Direction {
	case "CRDT":
		t.Direction = bank.Credit
	case "DBIT":
		t.Direction = bank.Debit
		// The sign only repeats what the direction says.
		amount = strings.TrimPrefix(amount, "-")
	default:
		return t, true, errors.New("the provider gave a transaction without its direction")
	}
	if t.Currency == "" {
		return t, true, errors.New("the provider gave a transaction without its currency")
	}
	if t.Amount, err = bank.ParseAmount(amount, t.Currency); err != nil {
		return t, true, errors.New("the provider gave a transaction with an unreadable amount")
	}
	if t.Raw, err = withoutBalances(raw); err != nil {
		return t, true, errors.New("the provider gave an unreadable transaction")
	}
	return t, true, nil
}

// readDate is the zero time for a date that is missing or unreadable.
func readDate(s string) time.Time {
	d, err := time.Parse(dateLayout, s)
	if err != nil {
		return time.Time{}
	}
	return d
}

// withoutBalances is a JSON object without the fields that hold a balance, at any
// depth. Numbers stay as they were written.
func withoutBalances(raw json.RawMessage) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", err
	}
	dropBalances(v)
	var out strings.Builder
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

func dropBalances(v any) {
	switch v := v.(type) {
	case map[string]any:
		for name, field := range v {
			if strings.Contains(strings.ToLower(name), "balance") {
				delete(v, name)
				continue
			}
			dropBalances(field)
		}
	case []any:
		for _, item := range v {
			dropBalances(item)
		}
	}
}
