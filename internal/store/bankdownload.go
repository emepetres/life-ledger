package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
)

// StartBankDownload notes, before asking the bank, that a Bank account is read at at, and
// that it is the read number reads of that day. Until the download is saved or fails, the
// account reads as interrupted.
func (s *Store) StartBankDownload(ctx context.Context, accountID int64, at time.Time, reads int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE bank_account SET download_error = ?, read_at = ?, reads = ? WHERE id = ?`,
		bank.DownloadInterrupted, at.UTC().Format(tsLayout), reads, accountID)
	if err != nil {
		return fmt.Errorf("starting a bank download: %w", err)
	}
	return nil
}

// FailBankDownload notes the code of why a download of a Bank account failed.
func (s *Store) FailBankDownload(ctx context.Context, accountID int64, code string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE bank_account SET download_error = ? WHERE id = ?`, code, accountID)
	if err != nil {
		return fmt.Errorf("noting a failed bank download: %w", err)
	}
	return nil
}

// EndBankConnection marks as ended the Bank connection whose session is the one that
// gave accountUID. If it was renewed since, nothing changes.
func (s *Store) EndBankConnection(ctx context.Context, accountUID, code string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE bank_connection SET state = ?, last_error = ?, updated_at = ?
		 WHERE id IN (SELECT connection_id FROM bank_account WHERE uid = ? AND connected = 1)`,
		bank.Ended, code, s.now().Format(tsLayout), accountUID)
	if err != nil {
		return fmt.Errorf("ending a bank connection: %w", err)
	}
	return nil
}

// BankDownload is what one correct download of a Bank account gave.
type BankDownload struct {
	AccountID int64
	// At is when it was done.
	At time.Time
	// CoveredUntil is the new covered day, or zero to leave the one it has.
	CoveredUntil time.Time
	Transactions []bank.Transaction
}

// SaveBankDownload stores the Bank transactions of d that are new, and moves the
// account's days, all or nothing. It returns how many were new, and how many of those
// are in doubt (see bank.NewTransactions).
func (s *Store) SaveBankDownload(ctx context.Context, d BankDownload) (added, doubtful int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("saving a bank download: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Writing comes first, so that the transaction waits for another writer instead of
	// failing at once.
	if _, err := tx.ExecContext(ctx,
		`UPDATE bank_account SET downloaded_at = ?, covered_until = coalesce(?, covered_until), download_error = NULL WHERE id = ?`,
		d.At.UTC().Format(tsLayout), nullDate(d.CoveredUntil), d.AccountID); err != nil {
		return 0, 0, fmt.Errorf("saving a bank download: %w", err)
	}
	stored, err := listBankTransactions(ctx, tx, ofBankAccount, d.AccountID)
	if err != nil {
		return 0, 0, err
	}
	fresh, doubtful := bank.NewTransactions(d.Transactions, stored)
	now := s.now().Format(tsLayout)
	for _, t := range fresh {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO bank_transaction (account_id, reference, booking_date, value_date, transaction_date,
			   amount, currency, direction, text, creditor_name, creditor_iban, debtor_name, debtor_iban,
			   bank_code, reference_number, exchange_rate, raw, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			d.AccountID, nullText(t.Reference), t.BookingDate.Format(dateLayout), nullDate(t.ValueDate), nullDate(t.TransactionDate),
			t.Amount, t.Currency, t.Direction, nullText(t.Text), nullText(t.CreditorName), nullText(t.CreditorIBAN), nullText(t.DebtorName), nullText(t.DebtorIBAN),
			nullText(t.BankCode), nullText(t.ReferenceNumber), nullText(t.ExchangeRate), t.Raw, now); err != nil {
			return 0, 0, fmt.Errorf("saving a bank transaction: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("saving a bank download: %w", err)
	}
	return len(fresh), doubtful, nil
}

// ListBankTransactions returns every Bank transaction of a Bank account, oldest first.
func (s *Store) ListBankTransactions(ctx context.Context, accountID int64) ([]bank.Transaction, error) {
	return listBankTransactions(ctx, s.db, ofBankAccount, accountID)
}

// ofBankAccount selects the Bank transactions of one Bank account, oldest first.
const ofBankAccount = `WHERE account_id = ? ORDER BY booking_date, id`

// querier is a database or a transaction on it.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// listBankTransactions reads the Bank transactions that selection, the end of the query,
// asks for.
func listBankTransactions(ctx context.Context, q querier, selection string, args ...any) ([]bank.Transaction, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT id, account_id, reference, booking_date, value_date, transaction_date, amount, currency, direction, text,
		        creditor_name, creditor_iban, debtor_name, debtor_iban, bank_code, reference_number, exchange_rate, raw
		 FROM bank_transaction `+selection, args...)
	if err != nil {
		return nil, fmt.Errorf("listing bank transactions: %w", err)
	}
	defer rows.Close()

	var out []bank.Transaction
	for rows.Next() {
		var (
			t                                                  bank.Transaction
			booking                                            string
			reference, value, transaction, text                sql.NullString
			creditorName, creditorIBAN, debtorName, debtorIBAN sql.NullString
			bankCode, referenceNumber, exchangeRate            sql.NullString
		)
		if err := rows.Scan(&t.ID, &t.AccountID, &reference, &booking, &value, &transaction, &t.Amount, &t.Currency, &t.Direction, &text,
			&creditorName, &creditorIBAN, &debtorName, &debtorIBAN, &bankCode, &referenceNumber, &exchangeRate, &t.Raw); err != nil {
			return nil, fmt.Errorf("listing bank transactions: %w", err)
		}
		for _, d := range []struct {
			text string
			to   *time.Time
		}{{booking, &t.BookingDate}, {value.String, &t.ValueDate}, {transaction.String, &t.TransactionDate}} {
			if d.text == "" {
				continue
			}
			if *d.to, err = time.Parse(dateLayout, d.text); err != nil {
				return nil, fmt.Errorf("parsing a date of a bank transaction: %w", err)
			}
		}
		t.Reference, t.Text = reference.String, text.String
		t.CreditorName, t.CreditorIBAN = creditorName.String, creditorIBAN.String
		t.DebtorName, t.DebtorIBAN = debtorName.String, debtorIBAN.String
		t.BankCode, t.ReferenceNumber, t.ExchangeRate = bankCode.String, referenceNumber.String, exchangeRate.String
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing bank transactions: %w", err)
	}
	return out, nil
}

// nullDate is the day of d, or NULL if it is zero.
func nullDate(d time.Time) sql.NullString {
	if d.IsZero() {
		return sql.NullString{}
	}
	return nullText(d.Format(dateLayout))
}
