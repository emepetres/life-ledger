package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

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

// dateFilter is the window's condition on the date column, with its arguments.
func (w Window) dateFilter() (string, []any) {
	if w.To.IsZero() {
		return "date >= ?", []any{w.From.Format(dateLayout)}
	}
	return "date >= ? AND date <= ?", []any{w.From.Format(dateLayout), w.To.Format(dateLayout)}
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
	dates, args := w.dateFilter()
	return s.queryExpenses(ctx,
		`SELECT `+columns+` FROM expense
		 WHERE `+expenseTab(w.Shared)+` AND `+dates+`
		 ORDER BY date DESC, id DESC`, args...)
}

// ListIncomesWindow returns the incomes of the window, newest first as in
// ListIncomes. A Payback is selected by its Expense's date and tab, never by its
// own date, so it always comes with the Expense it is shown inside.
func (s *Store) ListIncomesWindow(ctx context.Context, w Window) ([]expense.Income, error) {
	dates, args := w.dateFilter()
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
	dates, args := w.dateFilter()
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
	var oldest sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT MIN(date) FROM (`+query+`)`).Scan(&oldest); err != nil {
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
