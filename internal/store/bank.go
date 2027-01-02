package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
)

// SaveBankConnection stores a Bank connection that was just made, with the Bank
// accounts that came with it, all or nothing. If the bank was connected already, this
// renews it: accounts are recognised by their IdentificationHash, those known keep
// what Javi gave them and how far they are downloaded, and those that did not come
// stay, as not connected. It only reads what the provider gives: the IDs, the state
// and what Javi sets are ignored.
func (s *Store) SaveBankConnection(ctx context.Context, c bank.Connection, accounts []bank.Account) error {
	// The transaction writes first, so that it waits for another writer instead of
	// failing at once.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("saving bank connection: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := s.now().Format(tsLayout)
	var id int64
	err = tx.QueryRowContext(ctx,
		`INSERT INTO bank_connection (bank, country, session_id, valid_until, state, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (bank, country) DO UPDATE SET
		   session_id = excluded.session_id, valid_until = excluded.valid_until,
		   state = excluded.state, last_error = NULL, updated_at = excluded.updated_at
		 RETURNING id`,
		c.Bank, c.Country, c.SessionID, c.ValidUntil.UTC().Format(tsLayout), bank.Active, now, now).Scan(&id)
	if err != nil {
		return fmt.Errorf("saving bank connection: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE bank_account SET connected = 0 WHERE connection_id = ?`, id); err != nil {
		return fmt.Errorf("saving bank connection: %w", err)
	}
	for _, a := range accounts {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO bank_account (connection_id, identification_hash, uid, iban, currency, connected, created_at)
			 VALUES (?, ?, ?, ?, ?, 1, ?)
			 ON CONFLICT (identification_hash) DO UPDATE SET
			   connection_id = excluded.connection_id, uid = excluded.uid,
			   iban = coalesce(excluded.iban, iban), currency = excluded.currency, connected = 1`,
			id, a.IdentificationHash, nullText(a.UID), nullText(a.IBAN), a.Currency, now)
		if err != nil {
			return fmt.Errorf("saving bank account: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("saving bank connection: %w", err)
	}
	return nil
}

// ListBankConnections returns every Bank connection, by bank.
func (s *Store) ListBankConnections(ctx context.Context) ([]bank.Connection, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, bank, country, session_id, valid_until, state, last_error,
		        (SELECT min(coalesce(a.downloaded_at, a.created_at)) FROM bank_account a
		         WHERE a.connection_id = bank_connection.id AND a.connected = 1 AND a.uid IS NOT NULL)
		 FROM bank_connection ORDER BY bank COLLATE NOCASE, country, id`)
	if err != nil {
		return nil, fmt.Errorf("listing bank connections: %w", err)
	}
	defer rows.Close()

	var out []bank.Connection
	for rows.Next() {
		var (
			c                bank.Connection
			until            string
			lastError, since sql.NullString
		)
		if err := rows.Scan(&c.ID, &c.Bank, &c.Country, &c.SessionID, &until, &c.State, &lastError, &since); err != nil {
			return nil, fmt.Errorf("listing bank connections: %w", err)
		}
		if c.ValidUntil, err = time.Parse(tsLayout, until); err != nil {
			return nil, fmt.Errorf("parsing valid_until: %w", err)
		}
		if since.Valid {
			if c.NotDownloadedSince, err = time.Parse(tsLayout, since.String); err != nil {
				return nil, fmt.Errorf("parsing the last download of a bank: %w", err)
			}
		}
		c.LastError = lastError.String
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing bank connections: %w", err)
	}
	return out, nil
}

// ListBankAccounts returns every Bank account, also those not connected, in the order
// they were first stored.
func (s *Store) ListBankAccounts(ctx context.Context) ([]bank.Account, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT a.id, a.connection_id, c.bank, a.identification_hash, a.uid, a.iban, a.currency,
		        a.name, a.tag, a.covered_until, a.downloaded_at, a.download_error, a.read_at, a.reads, a.connected
		 FROM bank_account a JOIN bank_connection c ON c.id = a.connection_id ORDER BY a.id`)
	if err != nil {
		return nil, fmt.Errorf("listing bank accounts: %w", err)
	}
	defer rows.Close()

	var out []bank.Account
	for rows.Next() {
		var (
			a                                                                  bank.Account
			uid, iban, name, tag, covered, downloadedAt, downloadError, readAt sql.NullString
		)
		if err := rows.Scan(&a.ID, &a.ConnectionID, &a.Bank, &a.IdentificationHash, &uid, &iban, &a.Currency,
			&name, &tag, &covered, &downloadedAt, &downloadError, &readAt, &a.Reads, &a.Connected); err != nil {
			return nil, fmt.Errorf("listing bank accounts: %w", err)
		}
		a.UID, a.IBAN, a.Name, a.Tag = uid.String, iban.String, name.String, tag.String
		a.DownloadError = downloadError.String
		if covered.Valid {
			if a.CoveredUntil, err = time.Parse(dateLayout, covered.String); err != nil {
				return nil, fmt.Errorf("parsing covered_until: %w", err)
			}
		}
		if downloadedAt.Valid {
			if a.DownloadedAt, err = time.Parse(tsLayout, downloadedAt.String); err != nil {
				return nil, fmt.Errorf("parsing downloaded_at: %w", err)
			}
		}
		if readAt.Valid {
			if a.ReadAt, err = time.Parse(tsLayout, readAt.String); err != nil {
				return nil, fmt.Errorf("parsing read_at: %w", err)
			}
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing bank accounts: %w", err)
	}
	return out, nil
}

// ErrTagTaken is a tag that another Bank account has.
var ErrTagTaken = errors.New("another Bank account has that tag")

// NameBankAccount sets the name and the Account tag of a Bank account, either of them
// "" for none. It fails with ErrTagTaken, changing nothing, if another one has the tag,
// without regard to case, and with ErrNotFound for an unknown id.
func (s *Store) NameBankAccount(ctx context.Context, id int64, name, tag string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("naming a bank account: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Writing comes first, so that the transaction waits for another writer instead of
	// failing at once, and no other tag can change meanwhile.
	res, err := tx.ExecContext(ctx, `UPDATE bank_account SET name = ?, tag = NULL WHERE id = ?`, nullText(name), id)
	if err != nil {
		return fmt.Errorf("naming a bank account: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("naming a bank account: %w", err)
	} else if n == 0 {
		return ErrNotFound
	}
	if tag != "" {
		taken, err := tagTaken(ctx, tx, tag)
		if err != nil {
			return err
		}
		if taken {
			return ErrTagTaken
		}
		if _, err := tx.ExecContext(ctx, `UPDATE bank_account SET tag = ? WHERE id = ?`, tag, id); err != nil {
			return fmt.Errorf("naming a bank account: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("naming a bank account: %w", err)
	}
	return nil
}

// tagTaken reports whether a Bank account has the tag. It compares here because SQLite
// folds the case of ASCII letters only.
func tagTaken(ctx context.Context, q querier, tag string) (bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT tag FROM bank_account WHERE tag IS NOT NULL`)
	if err != nil {
		return false, fmt.Errorf("reading the tags: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var other string
		if err := rows.Scan(&other); err != nil {
			return false, fmt.Errorf("reading the tags: %w", err)
		}
		if strings.EqualFold(other, tag) {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("reading the tags: %w", err)
	}
	return false, nil
}

// nullText is s, or NULL if it is empty.
func nullText(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }
