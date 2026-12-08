# Stored Expense record shape

A stored **Expense** keeps the **full amount actually paid**, as **integer minor units** of a single implied currency (EUR), plus a date, a required description, an optional free-text `account` and the verbatim `raw_text` of the entry line. Anything derived (halves, net cost, balances) is computed, never stored.

- **Integer minor units**, not float or decimal: exact arithmetic, no rounding-mode decisions.
- **Full amount paid**, never a share: later features (paybacks, the Shared tab) derive halves and nets from it without rounding rules leaking into storage.
- **`account` is an optional free-text tag**, not an enum, and NULL when omitted ("personal" is a display-time default). Avoids an account-management surface; promoting it to a controlled set is a clean later migration.
- **No currency column**: euro-only accounts; adding one with an `EUR` backfill later is non-destructive.
- **`raw_text` is retained** so records can be re-parsed if the entry syntax evolves (after an edit it holds the canonical line, ADR-0008).
