-- +goose Up
-- The bank tables, per ADR-0017: what is read from Javi's banks. They are apart from
-- the other tables, which do not change: a Bank transaction is neither an expense nor
-- an income. Dates and timestamps are ISO-8601 TEXT, and NULL is what the bank did
-- not give.
CREATE TABLE bank_connection (
  id          INTEGER PRIMARY KEY,
  bank        TEXT NOT NULL,                  -- the provider's name for the bank
  country     TEXT NOT NULL,                  -- two letters; with bank, identifies it
  session_id  TEXT NOT NULL,                  -- the provider's session, new on each renewal
  valid_until TEXT NOT NULL,                  -- when it ends, timestamp, UTC
  state       TEXT NOT NULL DEFAULT 'active', -- 'active', or 'ended' if it stopped before its time
  last_error  TEXT,                           -- a code, never the provider's words
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL,
  UNIQUE (bank, country)                      -- renewing changes the row
);

CREATE TABLE bank_account (
  id                  INTEGER PRIMARY KEY,
  connection_id       INTEGER NOT NULL REFERENCES bank_connection (id),
  identification_hash TEXT NOT NULL UNIQUE CHECK (identification_hash <> ''), -- the same after renewing
  uid                 TEXT,                       -- names it in the current session; NULL if it cannot be read
  iban                TEXT,
  currency            TEXT NOT NULL,              -- 'XXX' if it has several
  name                TEXT,                       -- given by Javi
  tag                 TEXT,                       -- Account tag, given by Javi, without '@'
  covered_until       TEXT,                       -- day up to which it is downloaded without gaps
  downloaded_at       TEXT,                       -- last correct download, timestamp, UTC
  download_error      TEXT,                       -- code of why the last download did not end well; NULL if it did
  read_at             TEXT,                       -- last time the bank was asked, timestamp, UTC
  reads               INTEGER NOT NULL DEFAULT 0, -- how many times on the day of read_at: banks limit them
  connected           INTEGER NOT NULL DEFAULT 1, -- 0 if the last renewal did not bring it
  created_at          TEXT NOT NULL
);

CREATE INDEX idx_bank_account_connection ON bank_account (connection_id);
-- NOCASE folds only ASCII, so the app compares tags too. This is the last defence.
CREATE UNIQUE INDEX idx_bank_account_tag ON bank_account (tag COLLATE NOCASE);

-- Rows are only added, never updated or deleted.
CREATE TABLE bank_transaction (
  id               INTEGER PRIMARY KEY,
  account_id       INTEGER NOT NULL REFERENCES bank_account (id),
  reference        TEXT,
  booking_date     TEXT    NOT NULL,
  value_date       TEXT,
  transaction_date TEXT,
  amount           INTEGER NOT NULL CHECK (amount >= 0), -- minor units of currency
  currency         TEXT    NOT NULL,
  direction        TEXT    NOT NULL CHECK (direction IN ('debit', 'credit')),
  text             TEXT,
  creditor_name    TEXT,
  creditor_iban    TEXT,
  debtor_name      TEXT,
  debtor_iban      TEXT,
  bank_code        TEXT,
  reference_number TEXT,
  exchange_rate    TEXT,
  raw              TEXT    NOT NULL,                     -- JSON as the provider returned it, without any balance
  created_at       TEXT    NOT NULL
);

CREATE INDEX idx_bank_transaction_date ON bank_transaction (booking_date DESC);
CREATE INDEX idx_bank_transaction_account_date ON bank_transaction (account_id, booking_date);
-- Not unique on purpose: banks omit, repeat and change references (ADR-0017).
CREATE INDEX idx_bank_transaction_reference ON bank_transaction (account_id, reference);

-- +goose Down
DROP TABLE bank_transaction;
DROP TABLE bank_account;
DROP TABLE bank_connection;
