package store

// White-box where it sets directly what would take many steps.

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/emepetres/life-ledger/internal/bank"
)

var bankValidUntil = time.Date(2027, 1, 17, 10, 0, 0, 0, time.UTC)

func openBankStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "expenses.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func connect(t *testing.T, s *Store, name, session string, accounts ...bank.Account) {
	t.Helper()
	c := bank.Connection{Bank: name, Country: "ES", SessionID: session, ValidUntil: bankValidUntil}
	if err := s.SaveBankConnection(context.Background(), c, accounts); err != nil {
		t.Fatalf("SaveBankConnection: %v", err)
	}
}

// bankAccounts lists the stored Bank accounts by their identification.
func bankAccounts(t *testing.T, s *Store) map[string]bank.Account {
	t.Helper()
	list, err := s.ListBankAccounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bank.Account{}
	for _, a := range list {
		out[a.IdentificationHash] = a
	}
	if len(out) != len(list) {
		t.Errorf("a Bank account is stored twice: %+v", list)
	}
	return out
}

func TestBankConnectionRoundTrip(t *testing.T) {
	s := openBankStore(t)
	connect(t, s, "Made-up Bank", "session-1",
		bank.Account{IdentificationHash: "h1", UID: "u1", IBAN: "ES001234", Currency: "EUR"},
		bank.Account{IdentificationHash: "h2", Currency: "XXX"})

	conns, err := s.ListBankConnections(context.Background())
	if err != nil || len(conns) != 1 {
		t.Fatalf("ListBankConnections = %+v, %v", conns, err)
	}
	want := bank.Connection{ID: conns[0].ID, Bank: "Made-up Bank", Country: "ES", SessionID: "session-1", ValidUntil: bankValidUntil, State: bank.Active, NotDownloadedSince: conns[0].NotDownloadedSince}
	if conns[0] != want {
		t.Errorf("connection = %+v, want %+v", conns[0], want)
	}
	got := bankAccounts(t, s)
	for hash, w := range map[string]bank.Account{
		"h1": {UID: "u1", IBAN: "ES001234", Currency: "EUR"},
		"h2": {Currency: "XXX"},
	} {
		w.ID, w.ConnectionID, w.Bank, w.IdentificationHash, w.Connected = got[hash].ID, conns[0].ID, "Made-up Bank", hash, true
		if got[hash] != w {
			t.Errorf("account %s = %+v, want %+v", hash, got[hash], w)
		}
	}
}

// Renewing goes on with the same Bank accounts: what Javi gave them and what was
// downloaded stays, the new ones are added, and the missing ones are kept.
func TestRenewingABankConnectionKeepsItsAccounts(t *testing.T) {
	s := openBankStore(t)
	connect(t, s, "Made-up Bank", "session-1",
		bank.Account{IdentificationHash: "stays", UID: "old-uid", IBAN: "ES001234", Currency: "EUR"},
		bank.Account{IdentificationHash: "goes", UID: "u2", IBAN: "ES005678", Currency: "EUR"})
	connect(t, s, "Another Bank", "session-x", bank.Account{IdentificationHash: "other", UID: "ux", Currency: "EUR"})
	for _, q := range []string{
		`UPDATE bank_account SET name = 'Joint', tag = 'home', covered_until = '2026-07-20', downloaded_at = '2026-07-21T04:00:00Z' WHERE identification_hash = 'stays'`,
		`UPDATE bank_account SET name = 'Savings', tag = 'work' WHERE identification_hash = 'goes'`,
		`UPDATE bank_connection SET state = 'ended', last_error = 'EXPIRED_SESSION' WHERE bank = 'Made-up Bank'`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	before := bankAccounts(t, s)

	// This time the bank does not give the IBAN.
	connect(t, s, "Made-up Bank", "session-2",
		bank.Account{IdentificationHash: "stays", UID: "new-uid", Currency: "EUR"},
		bank.Account{IdentificationHash: "new", UID: "u3", Currency: "EUR"})

	after := bankAccounts(t, s)
	stays := before["stays"]
	stays.UID = "new-uid"
	if after["stays"] != stays || stays.Name != "Joint" || stays.CoveredUntil.IsZero() || stays.DownloadedAt.IsZero() {
		t.Errorf("known account = %+v, want %+v", after["stays"], stays)
	}
	goes := before["goes"]
	goes.Connected = false
	if after["goes"] != goes {
		t.Errorf("account that no longer comes = %+v, want %+v", after["goes"], goes)
	}
	if !after["new"].Connected {
		t.Errorf("new account = %+v, want it connected", after["new"])
	}
	if after["other"] != before["other"] {
		t.Errorf("another bank's account changed: %+v, want %+v", after["other"], before["other"])
	}

	conns, err := s.ListBankConnections(context.Background())
	if err != nil || len(conns) != 2 {
		t.Fatalf("ListBankConnections = %+v, %v; want 2", conns, err)
	}
	if c := conns[1]; c.Bank != "Made-up Bank" || c.SessionID != "session-2" || c.State != bank.Active || c.LastError != "" {
		t.Errorf("renewed connection = %+v", c)
	}
}

// A connection is stored with all its Bank accounts or not at all.
func TestABankConnectionIsStoredWholeOrNotAtAll(t *testing.T) {
	s := openBankStore(t)
	err := s.SaveBankConnection(context.Background(),
		bank.Connection{Bank: "Made-up Bank", Country: "ES", SessionID: "s", ValidUntil: bankValidUntil},
		[]bank.Account{{IdentificationHash: "h1", Currency: "EUR"}, {Currency: "EUR"}})
	if err == nil {
		t.Fatal("an account without identification was stored")
	}
	conns, err := s.ListBankConnections(context.Background())
	if err != nil || len(conns) != 0 || len(bankAccounts(t, s)) != 0 {
		t.Errorf("something was stored: %+v, %v", conns, err)
	}
}

// A database that already has records gets the bank tables and keeps its records.
func TestBankMigrationLeavesTheRecordsAsTheyWere(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	sub, _ := fs.Sub(migrationsFS, "migrations")
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, sub)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO expense (id, date, amount, description, split, account, raw_text, created_at, updated_at, paid_by, settlement)
		 VALUES (7, '2026-07-01', 5000, 'cena', 1, 'home', '50 cena @home', '2026-07-01T10:00:00Z', '2026-07-02T10:00:00Z', 'carla', 0)`,
		`INSERT INTO income (id, date, amount, description, account, linked_expense_id, raw_text, created_at, updated_at, settlement)
		 VALUES (3, '2026-07-03', 100, 'x', NULL, 7, '+1 x', '2026-07-03T10:00:00Z', '2026-07-03T10:00:00Z', 0)`,
		`INSERT INTO forgiveness (id, date, amount, created_at) VALUES (2, '2026-07-04', 200, '2026-07-04T10:00:00Z')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("seeding: %v", err)
		}
	}
	before := dumpTables(t, db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open on a database with records: %v", err)
	}
	defer s.Close()
	if after := dumpTables(t, s.db); !reflect.DeepEqual(after, before) {
		t.Errorf("the records changed:\n%v\nwant\n%v", after, before)
	}
	connect(t, s, "Made-up Bank", "session-1", bank.Account{IdentificationHash: "h1", Currency: "EUR"})
}

// dumpTables reads every row of the tables that hold Javi's records.
func dumpTables(t *testing.T, db *sql.DB) map[string][][]any {
	t.Helper()
	out := map[string][][]any{}
	for _, table := range []string{"expense", "income", "forgiveness"} {
		rows, err := db.Query(`SELECT * FROM ` + table + ` ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		out[table] = append(out[table], []any{strings.Join(cols, ",")})
		for rows.Next() {
			row, dest := make([]any, len(cols)), make([]any, len(cols))
			for i := range row {
				dest[i] = &row[i]
			}
			if err := rows.Scan(dest...); err != nil {
				t.Fatal(err)
			}
			out[table] = append(out[table], row)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
		if len(out[table]) != 2 {
			t.Fatalf("%s has %d rows, want 1", table, len(out[table])-1)
		}
	}
	return out
}

// The reference may repeat (ADR-0017), and every field that a bank may leave out
// can be missing.
func TestBankTransactionTableAllowsRepeatedAndMissingFields(t *testing.T) {
	s := openBankStore(t)
	connect(t, s, "Made-up Bank", "session-1", bank.Account{IdentificationHash: "h1", Currency: "EUR"})
	id := bankAccounts(t, s)["h1"].ID
	for range 2 {
		if _, err := s.db.Exec(`INSERT INTO bank_transaction (account_id, reference, booking_date, amount, currency, direction, raw, created_at)
			VALUES (?, 'same', '2026-07-01', 100, 'EUR', 'debit', '{}', '2026-07-21T04:00:00Z')`, id); err != nil {
			t.Fatal(err)
		}
	}
}

// A download is stored whole or not at all, with the days of its account.
func TestABankDownloadIsStoredWholeOrNotAtAll(t *testing.T) {
	ctx := context.Background()
	s := openBankStore(t)
	connect(t, s, "Made-up Bank", "session-1", bank.Account{IdentificationHash: "h1", UID: "u1", Currency: "EUR"})
	id := bankAccounts(t, s)["h1"].ID
	day := time.Date(2026, 7, 21, 0, 0, 0, 0, time.UTC)
	good := bank.Transaction{BookingDate: day, Amount: 1, Currency: "EUR", Direction: bank.Debit, Raw: "{}"}
	bad := good
	bad.Direction = "sideways"
	if err := s.StartBankDownload(ctx, id, day, 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SaveBankDownload(ctx, BankDownload{AccountID: id, At: day, CoveredUntil: day, Transactions: []bank.Transaction{good, bad}}); err == nil {
		t.Fatal("a Bank transaction without a direction was stored")
	}
	list, err := s.ListBankTransactions(ctx, id)
	if err != nil || len(list) != 0 {
		t.Errorf("stored %+v, %v; want nothing", list, err)
	}
	if a := bankAccounts(t, s)["h1"]; !a.CoveredUntil.IsZero() || !a.DownloadedAt.IsZero() || a.DownloadError != bank.DownloadInterrupted {
		t.Errorf("the account moved: %+v", a)
	}
}

// SQLite folds only ASCII letters, so the store compares the tags itself.
func TestATagNamesOnlyOneBankAccount(t *testing.T) {
	ctx := context.Background()
	s := openBankStore(t)
	connect(t, s, "Made-up Bank", "session-1",
		bank.Account{IdentificationHash: "h1", UID: "u1", Currency: "EUR"},
		bank.Account{IdentificationHash: "h2", UID: "u2", Currency: "EUR"})
	one, two := bankAccounts(t, s)["h1"].ID, bankAccounts(t, s)["h2"].ID

	if err := s.NameBankAccount(ctx, one, "Joint", "Niño"); err != nil {
		t.Fatal(err)
	}
	if err := s.NameBankAccount(ctx, two, "Kept", "work"); err != nil {
		t.Fatal(err)
	}
	for _, taken := range []string{"Niño", "niño", "NIÑO"} {
		if err := s.NameBankAccount(ctx, two, "Lost", taken); !errors.Is(err, ErrTagTaken) {
			t.Errorf("tag %s: %v, want ErrTagTaken", taken, err)
		}
	}
	if a := bankAccounts(t, s)["h2"]; a.Name != "Kept" || a.Tag != "work" {
		t.Errorf("a refused tag changed the account: %+v", a)
	}
	// Its own tag, in other letters, is not taken; and several may have none.
	if err := s.NameBankAccount(ctx, one, "Joint", "NIÑO"); err != nil {
		t.Errorf("changing the case of its own tag: %v", err)
	}
	for _, id := range []int64{one, two} {
		if err := s.NameBankAccount(ctx, id, "", ""); err != nil {
			t.Errorf("clearing the tag: %v", err)
		}
	}
	if err := s.NameBankAccount(ctx, 999, "x", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown account: %v, want ErrNotFound", err)
	}
}
