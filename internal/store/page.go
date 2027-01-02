package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/emepetres/life-ledger/internal/bank"
	"github.com/emepetres/life-ledger/internal/expense"
)

// Window selects the records one tab lists between two calendar days, both
// included: the Shared tab when Shared is set, else the ordinary one.
type Window struct {
	Shared bool
	From   time.Time
	// To is the last day; zero leaves the window open towards the future.
	To time.Time
}

// dateFilter is the window's condition on a column with dates, with its arguments.
func (w Window) dateFilter(column string) (string, []any) {
	if w.To.IsZero() {
		return column + " >= ?", []any{w.From.Format(dateLayout)}
	}
	return column + " >= ? AND " + column + " <= ?", []any{w.From.Format(dateLayout), w.To.Format(dateLayout)}
}

// expenseTab is the condition placing an expense in a tab: the Shared tab lists
// the Shared expenses and the Settlements, the ordinary one the rest.
func expenseTab(shared bool) string {
	if shared {
		return "(split = 1 OR settlement = 1)"
	}
	return "split = 0 AND settlement = 0"
}

// incomeTab is the condition placing an income without a parent in a tab: a
// Settlement in the Shared one, a standalone income in the ordinary one.
func incomeTab(shared bool) string {
	if shared {
		return "linked_expense_id IS NULL AND settlement = 1"
	}
	return "linked_expense_id IS NULL AND settlement = 0"
}

// ListWindow returns the expenses of the window, newest first as in List.
func (s *Store) ListWindow(ctx context.Context, w Window) ([]expense.Expense, error) {
	dates, args := w.dateFilter("date")
	return s.queryExpenses(ctx,
		`SELECT `+columns+` FROM expense
		 WHERE `+expenseTab(w.Shared)+` AND `+dates+`
		 ORDER BY date DESC, id DESC`, args...)
}

// ListIncomesWindow returns the incomes of the window, newest first as in
// ListIncomes. A Payback is selected by its Expense's date and tab, never by its
// own date, so it always comes with the Expense it is shown inside.
func (s *Store) ListIncomesWindow(ctx context.Context, w Window) ([]expense.Income, error) {
	dates, args := w.dateFilter("date")
	// Not expenseTab: a Settlement is shown without Paybacks, so none is read for it.
	split := "0"
	if w.Shared {
		split = "1"
	}
	return s.queryIncomes(ctx,
		`SELECT `+incomeColumns+` FROM income
		 WHERE `+incomeTab(w.Shared)+` AND `+dates+`
		 UNION ALL
		 SELECT `+incomeColumns+` FROM income
		 WHERE linked_expense_id IN (
		   SELECT id FROM expense WHERE split = `+split+` AND settlement = 0 AND `+dates+`)
		 ORDER BY date DESC, id DESC`, append(args, args...)...)
}

// ListForgivenessesWindow returns the Forgivenesses between the window's days,
// newest first. They exist only in the Shared tab, so an ordinary window has none.
func (s *Store) ListForgivenessesWindow(ctx context.Context, w Window) ([]expense.Forgiveness, error) {
	if !w.Shared {
		return nil, nil
	}
	dates, args := w.dateFilter("date")
	return s.queryForgivenesses(ctx,
		`SELECT `+forgivenessColumns+` FROM forgiveness
		 WHERE `+dates+`
		 ORDER BY date DESC, id DESC`, args...)
}

// OldestDate returns the date of the oldest record a tab lists, and false when it
// lists none. Paybacks don't count: they are listed on their Expense's date.
func (s *Store) OldestDate(ctx context.Context, shared bool) (time.Time, bool, error) {
	query := `SELECT MIN(date) AS date FROM expense WHERE ` + expenseTab(shared) + `
		 UNION ALL
		 SELECT MIN(date) FROM income WHERE ` + incomeTab(shared)
	if shared {
		query += ` UNION ALL SELECT MIN(date) FROM forgiveness`
	}
	return s.oldest(ctx, `SELECT MIN(date) FROM (`+query+`)`)
}

// ListBankTransactionsWindow returns the Bank transactions of every Bank account between
// the window's days, newest first. They have their own tab, so Shared counts for nothing.
func (s *Store) ListBankTransactionsWindow(ctx context.Context, w Window) ([]bank.Transaction, error) {
	dates, args := w.dateFilter("booking_date")
	return listBankTransactions(ctx, s.db, `WHERE `+dates+` ORDER BY booking_date DESC, id DESC`, args...)
}

// OldestBankTransactionDate is OldestDate for the Bank tab.
func (s *Store) OldestBankTransactionDate(ctx context.Context) (time.Time, bool, error) {
	return s.oldest(ctx, `SELECT MIN(booking_date) FROM bank_transaction`)
}

// oldest reads the one date that query gives, and false when it is NULL.
func (s *Store) oldest(ctx context.Context, query string) (time.Time, bool, error) {
	var oldest sql.NullString
	if err := s.db.QueryRowContext(ctx, query).Scan(&oldest); err != nil {
		return time.Time{}, false, fmt.Errorf("reading oldest date: %w", err)
	}
	if !oldest.Valid {
		return time.Time{}, false, nil
	}
	d, err := time.Parse(dateLayout, oldest.String)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("parsing date %q: %w", oldest.String, err)
	}
	return d, true, nil
}
