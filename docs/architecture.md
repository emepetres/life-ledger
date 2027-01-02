# Architecture

Life Ledger is a single, self-contained Go web service: one static binary that
serves server-rendered HTML enhanced with htmx, persists to an embedded SQLite
database, and guards everything behind a shared-password session. In the background it
downloads the Bank transactions of Javi's bank accounts once a day. This document
is the living map of the system — its modules, how a request flows through them,
and how it is deployed. It links out to the [ADRs](adr/) for the *why*; keep it
current as modules are added.

> Domain language lives in [GLOSSARY.md](../GLOSSARY.md). This document is
> structure and implementation; that one is vocabulary.

## Module map

The whole application ships as one binary (`cmd/life-ledger`); templates, static
assets, and DB migrations are all `go:embed`'d, so there are no sidecar files.

```
cmd/life-ledger/     Entrypoint: reads config from the environment, wires the
                     store + auth guard + server, starts net/http with timeouts
                     and, if the banks are configured, the daily downloads.
                     On SIGTERM it lets the requests in progress finish, cuts
                     the downloads and closes the store, in that order.
                     Embeds tzdata (import _ "time/tzdata") so "today" is correct
                     on a minimal container image (ADR-0010).
cmd/hashpw/          Dev helper: bcrypt-hash a password for LIFELEDGER_PASSWORD_HASH.

internal/expense/    Domain core. The free-text parser (raw line -> ParsedEntry)
                     and the Expense and Income records — two public types over a
                     shared unexported `entry` base; an Income is an expense-but-
                     negative, minus the Shared flag, and a Payback is an
                     Income linked to an Expense. An Expense also carries who
                     paid it (`PaidBy`) and whether it is a Settlement; the
                     Shared balance (`SharedBalance`) is derived from them
                     and from the Forgiveness records (ADR-0015, ADR-0016). The entry gate:
                     Submit(Intent, raw, today) parses the line and applies the
                     Intent's kind rules (add, add payback, edit expense, edit
                     income — an edit keeps the record's kind; the edit window
                     lives on the edit Intents), returning the ready-to-store
                     record or the save-gate errors. CalendarDay is the one
                     zone-free form of a date (UTC midnight): every date
                     comparison goes through it. Pure functions, no I/O —
                     the single source of parse and kind truth shared by the
                     add, edit, and preview paths. (ADR-0001, ADR-0002,
                     ADR-0008, ADR-0009)
internal/bank/       Domain of what is read from Javi's banks: Bank connection,
                     Bank account (with the label that tells it apart) and Bank
                     transaction. `NewTransactions` decides which downloaded
                     ones are new, and `ParseAmount` reads an exact amount.
                     No I/O, and it does not know the provider.
                     (ADR-0017)
internal/download/   The Downloader: brings the Bank transactions of each Bank
                     account from the provider to the store, in the background,
                     each account on its own and never one twice at once. Asks
                     from the covered day minus 7 days, or from 1 January 2026;
                     if the bank refuses so long a period, takes what it gives
                     and leaves the covered day before the gap. `Stop` cuts what
                     is running, which stores nothing; `Wait` is for the tests.
                     What is running is only in memory; the store has a download
                     as interrupted from its start until it ends. daily.go has
                     the schedule: `Run` looks each minute for the accounts
                     without a correct download since 06:00 in Madrid, whatever
                     the machine's zone, or whose last one failed, and
                     `RunDue` does one such pass. One that failed is tried
                     again after 2 hours, twice at most.
                     Reads are counted in the store before they are done, so
                     restarts do not pass the 4 a day that many banks allow. An
                     ended Bank connection is not read. `MissedDays` counts the
                     days without a correct download, for the banners. (ADR-0017)
internal/store/      Persistence. A repository over one SQLite file via the
                     pure-Go modernc.org/sqlite driver; owns the self-creating
                     startup path and embedded goose migrations, and sets the
                     WAL / foreign_keys / synchronous=FULL / busy_timeout
                     pragmas. Three tables for the ledger: `expense`, `income` and
                     `forgiveness` (income.linked_expense_id -> expense.id ON
                     DELETE CASCADE), and three apart for the banks (bank.go):
                     `bank_connection`, `bank_account` and `bank_transaction`.
                     A Bank connection is saved with its accounts in one
                     database transaction, and saving it again renews it. So is
                     a download, with its account's days (bankdownload.go).
                     Each Bank connection is read with since when its bank has
                     no correct download. It is
                     a thin per-table repository of per-record CRUD and two
                     sets of lists: List / ListIncomes / ListForgivenesses
                     read every record, for the Shared balance; their *Window
                     twins (page.go) read one tab between two dates, filtered
                     in SQL, a Payback going by its Expense's date. OldestDate
                     gives a tab's oldest date. The Bank tab has its own twins
                     of both. Netting and interleaving are
                     the server's job, not the store's. The binary has no backup
                     role (ADR-0003): it opens a local file and logs whether it
                     was "created new" or "opened existing".
                     (ADR-0003, ADR-0009)
internal/auth/       Access control. The protective middleware, the HMAC-signed
                     stateless session cookie (carrying which of the two users
                     logged in), and a per-IP in-memory login rate limiter.
                     (ADR-0004, ADR-0015)
internal/enablebanking/  The client for the Enable Banking API, the provider
                     that reads Bank accounts, and the only package that knows
                     it. Lists the banks of a country, starts a sign-in at one,
                     exchanges the code it gives for a session with its
                     accounts, and reads the booked transactions of an account
                     since a day, with all their pages and no balance. Signs each request with
                     a short-lived RS256 token; its base address can be
                     replaced, for tests. Its errors are safe to log: no URL,
                     key or provider's text. (ADR-0017)
internal/server/     HTTP surface. Routes and handlers for the home page,
                     add/preview, and one kind-qualified edit path plus delete
                     (/edit/{kind}/{id}, /delete/{kind}/{id}) — each rebuilds
                     the box's Intent (form hidden fields or route) and stores
                     whatever record expense.Submit returns, so preview and
                     save can't disagree; the pre-linked
                     payback start (/payback/{expenseID}), the two tabs (`/`
                     ordinary, `/shared` shared + settlements + forgivenesses + balance;
                     Carla is confined to the latter), `POST /forgive` (Javi only,
                     ADR-0016), login/logout, and the
                     unauthenticated health check. Every route is in one table
                     (`routes`); `carlaRoutes` lists the ones Carla can reach
                     and the rest answer her with 404. `/settings` (settings.go,
                     Javi only) shows his Bank connections with their accounts
                     and the banks that can be connected, and opens even if the
                     provider fails. It also saves the name and the Account tag
                     of a Bank account (`POST /settings/bank/accounts/{id}`).
                     connect.go connects and renews a bank:
                     `POST /settings/bank/connect` sends Javi to sign in with a
                     random state, kept in memory, valid once and for 30
                     minutes, and `GET /settings/bank/callback` takes him back
                     and always redirects to Settings with the result.
                     downloads.go starts the downloads then, shows how each goes
                     in Settings, and retries a first one that failed
                     (`POST /settings/bank/accounts/{id}/retry`). banktab.go is
                     the Bank tab (`GET /bank`, Javi only, read-only): the Bank
                     transactions of every Bank account, in the same pages as the
                     other tabs. bankwarning.go makes the banners about banks that need Javi, one for each
                     bank: from 15 days before its connection ends, once ended,
                     and after 3 days in a row without a correct download. They
                     are worked out on each page, and none is stored.
                     `chromeView` and the `header` template are the header
                     shared by every page, with those banners below it.
                     view.go assembles the net-first,
                     day-grouped feed (net cost derived at render time; stored
                     amount stays full) into one discriminated rowView; renders
                     html/template views and htmx fragments. The feed is one
                     page of the tab: page.go cuts it into windows of 60
                     calendar days back from today (`?page=N`, none for page 1,
                     which is open towards the future), and works out from a
                     record's date the page its actions return to (page 1
                     after deleting a Forgiveness). The Shared
                     balance still covers the whole history. (ADR-0009)
web/                 go:embed'd assets: templates/ (html/template sources) and
                     static/vendor/ (the version-pinned htmx script — no CDN).
```

### How the modules depend on each other

```mermaid
flowchart TD
    main["cmd/life-ledger<br/>(entrypoint + config)"]
    server["internal/server<br/>(HTTP handlers, templates)"]
    auth["internal/auth<br/>(guard, session, rate limit)"]
    store["internal/store<br/>(SQLite repository)"]
    expense["internal/expense<br/>(parser + Expense record)"]
    bank["internal/bank<br/>(Bank records)"]
    download["internal/download<br/>(background downloads)"]
    enablebanking["internal/enablebanking<br/>(bank provider client)"]
    web["web<br/>(embedded templates + htmx)"]

    main --> server
    main --> auth
    main --> store
    main --> enablebanking
    main --> download
    server --> auth
    server --> store
    server --> expense
    server --> bank
    server --> enablebanking
    server --> download
    server --> web
    download --> store
    download --> enablebanking
    download --> bank
    download --> expense
    enablebanking --> bank
    store --> expense
    store --> bank
```

`internal/expense` and `internal/bank` are the leaf domain packages — everything
depends inward on them, and they depend on nothing. The `server` package defines its own narrow `Store`
interface (the expense and income CRUD, create/delete of Forgivenesses, the full lists, their windowed twins, `OldestDate`, the Bank connections and accounts, and the list of the Bank tab) and `Downloads`, so the
HTTP layer depends on behaviour, not on the concrete SQLite store — which is what
lets the handlers be tested as a black box against a real temp-file store.

## Request flow

A typical "add an expense" round-trip:

```mermaid
sequenceDiagram
    participant B as Browser (htmx)
    participant M as auth.Middleware
    participant H as server handler
    participant P as expense.Parse
    participant S as store (SQLite)

    Note over B,S: As the user types — live preview
    B->>M: POST /preview (raw line)
    M->>H: session cookie valid → pass
    H->>P: Parse(raw, now)
    P-->>H: ParsedEntry (+ save-gate result)
    H-->>B: rendered preview fragment (200)

    Note over B,S: On submit — save
    B->>M: POST /add (raw line)
    M->>H: session valid → pass
    H->>P: Parse(raw, now)
    P-->>H: valid?
    alt save gate fails
        H-->>B: re-render form with errors (422)
    else valid
        H->>S: Create(expense)
        S-->>H: ok
        H-->>B: 303 redirect to the page of the record (Post/Redirect/Get)
    end
```

Two invariants worth noting:

- **One parser, three callers.** `/preview`, `/add`, and `/edit` all run the same
  `expense.Parse`, so the live preview shows exactly what would be stored, and the
  server re-validates the save gate even if a no-JS client skips the preview.
- **Auth is a gate, not a decoration.** The guard middleware wraps the whole mux;
  only `/login`, `/health`, and `/static/` bypass it (ADR-0004). Behind it, a new
  route is closed to Carla until it is added to her list (ADR-0015).

Reading a bank, from signing in to the next renewal (ADR-0017):

```mermaid
sequenceDiagram
    participant B as Javi's browser
    participant H as server handler
    participant E as Enable Banking
    participant D as download.Downloader
    participant S as store (SQLite)

    Note over B,S: Connect or renew, from Settings or from a banner
    B->>H: POST /settings/bank/connect (bank, country)
    H->>E: start a sign-in, with a random state
    H-->>B: 303 to the bank's sign-in
    B->>H: GET /settings/bank/callback (code, state)
    H->>E: exchange the code for a session and its accounts
    H->>S: SaveBankConnection
    H->>D: Start(accounts), in the background
    H-->>B: 303 to Settings

    Note over D,S: Then, and every day at 06:00 in Madrid
    D->>E: booked transactions since the covered day minus 7
    D->>S: SaveBankDownload (only the new ones, all or nothing)

    Note over B,S: On every page that Javi opens
    B->>H: GET any page
    H->>S: ListBankConnections
    H-->>B: page, with a banner for each bank that needs him
```

## Deployment topology

Deployed on the home mini-PC (Proxmox) in an unprivileged LXC guest, `life-ledger`
(CT 101), as one static binary under systemd (ADR-0010, ADR-0011). GitHub Actions
publishes the image to GHCR; a timer on the guest pulls new digests and swaps the
binary. Public traffic arrives through an outbound-only Cloudflare Tunnel at
`ledger.carnero.net` (ADR-0013): the guest has no inbound firewall rules. The DB
is a SQLite file on the guest's local ext4 (ADR-0003), and a nightly box-side job
snapshots it to Google Drive (ADR-0014).

```mermaid
flowchart LR
    dev["Developer"]

    subgraph GH["GitHub"]
        main["Merge to main"]
        cicd["ci-cd.yml<br/>test → publish (gated)"]
        ghcr["GHCR<br/>ghcr.io/emepetres/life-ledger<br/>:sha + :latest"]
    end

    subgraph BOX["Home mini-PC — Proxmox, LXC guest life-ledger"]
        updater["life-ledger-update.timer<br/>every 5 min: digest poll,<br/>swap, /health check, rollback"]
        unit["life-ledger.service<br/>static binary :8080"]
        db[("expenses.db<br/>SQLite on local ext4")]
        cfd["cloudflared.service<br/>outbound tunnel"]
        backup["life-ledger-backup.timer<br/>03:00 Europe/Madrid<br/>VACUUM INTO → gate → age → rclone"]
    end

    bankapi["Enable Banking API"]
    edge["Cloudflare edge<br/>TLS, ledger.carnero.net"]
    browser["Browser"]
    drive["Google Drive<br/>daily/ (7 days) + monthly/ (kept)"]
    hc["healthchecks.io"]

    dev -->|"git push / PR"| main
    main --> cicd
    cicd -->|"push image"| ghcr
    updater -->|"poll :latest, pull on change"| ghcr
    updater -->|"swap binary, restart"| unit
    unit --- db
    unit --> cfd
    unit -->|"Bank transactions, daily 06:00"| bankapi
    cfd -->|"outbound tunnel"| edge
    edge --> browser
    backup -->|"read snapshot"| db
    backup -->|"upload encrypted (rclone, drive.file)"| drive
    backup -->|"start / ok / fail ping"| hc
```

- **CI/CD** (`ci-cd.yml`): one gated workflow — tests run on every PR and push to
  main; publish (image to GHCR as `:<sha>` and `:latest`) runs only on push to
  main, only after tests pass and only when image-affecting files changed.
  `ghcr-cleanup.yml` prunes the package weekly, keeping the 10 newest versions.
  Nothing in CI reaches the box: it only publishes.
- **Updater** (`life-ledger-update`, ADR-0011): every 5 minutes it compares the
  `:latest` digest with the last good one, extracts the binary from the image,
  swaps it in, and polls `/health`. A failing digest is rolled back and not
  retried.
- **Ingress** (`cloudflared`, ADR-0013): TLS ends at Cloudflare's edge; the tunnel
  forwards to `127.0.0.1:8080`. The guest's firewall allows DNS, the gateway and
  the internet outbound, and drops the rest of the LAN.
- **Nightly backup** (`life-ledger-backup`, ADR-0014): a snapshot with
  `VACUUM INTO`, gated on `integrity_check` and the migration version, encrypted
  with `age` and uploaded to Google Drive as `daily/YYYY-MM-DD.db.age` (plus
  `monthly/YYYY-MM.db.age` on the 1st). The box has only the public key
  (`AGE_RECIPIENT` in `backup.env`); without it the run fails and uploads nothing.
  Dailies older than 7 days are pruned; month-ends are kept. healthchecks.io
  emails on a missed night or a failed run. Recovery is operator-driven via the
  **[restore runbook](deployment/restore-runbook.md)**.
- **Secrets**: `LIFELEDGER_PASSWORD_HASH` and `LIFELEDGER_SESSION_KEY` live in
  `/etc/life-ledger/app.env` (root-only); the tunnel token and the backup keys have
  their own files so the app process never sees them. The bank provider's private
  key is `/etc/life-ledger/bank-key.pem` (root-only), handed to the app as a systemd
  credential at `LIFELEDGER_BANK_KEY_PATH`; without the file the unit still starts,
  and the app gets a text that is not a key. The password manager is
  canonical. Setup: [mini-PC runbook](deployment/mini-pc/README.md).

## Configuration surface

| Env var | Set by | Purpose |
| --- | --- | --- |
| `LIFELEDGER_ADDR` | default `:8080` | Listen address. |
| `LIFELEDGER_DB_PATH` | unit → `/var/lib/life-ledger/expenses.db` | SQLite file on the guest's local disk. |
| `LIFELEDGER_PASSWORD_HASH` | `app.env` | bcrypt hash of Javi's password (required). |
| `LIFELEDGER_CARLA_PASSWORD_HASH` | `app.env` | bcrypt hash of Carla's password (optional; she sees only the Shared tab, ADR-0015). |
| `LIFELEDGER_SESSION_KEY` | `app.env` | Session-cookie signing secret (required in prod). |
| `LIFELEDGER_SECURE_COOKIE` | unit → `true` | `Secure` flag on the session cookie. |
| `LIFELEDGER_BANK_APP_ID` | optional | Id of the application at the bank provider (ADR-0017). Without this and the next two, or if one is wrong, the app logs why and the bank features are off. |
| `LIFELEDGER_BANK_KEY_PATH` | optional | File with that application's RSA private key, in PEM format. |
| `LIFELEDGER_PUBLIC_URL` | optional | Public address of the app, for the bank to send Javi back to. |
| `TZ` | unit → `Europe/Madrid` | Selects the embedded zoneinfo so "today" is the local day. |

## Decision record

- [ADR-0001](adr/0001-stored-expense-record-shape.md) — stored Expense record shape
- [ADR-0002](adr/0002-free-text-entry-syntax.md) — free-text entry syntax
- [ADR-0003](adr/0003-persistence-and-storage.md) — persistence: SQLite on local disk, no backup role in the app
- [ADR-0004](adr/0004-access-model-auth.md) — access model / auth
- [ADR-0008](adr/0008-canonical-entry-line-edit.md) — canonical entry line on edit; edits capped at 12 months
- [ADR-0009](adr/0009-income-and-paybacks.md) — income & paybacks: record shape, entry syntax, net cost
- [ADR-0010](adr/0010-host-home-mini-pc.md) — host on the home mini-PC (leaving Azure); best-effort availability, 24 h RPO, portability invariant
- [ADR-0011](adr/0011-runtime-lxc-static-binary.md) — run the static binary in an unprivileged LXC, pulled from the GHCR image
- [ADR-0013](adr/0013-public-ingress-cloudflare-tunnel.md) — public ingress via Cloudflare Tunnel at `ledger.carnero.net`
- [ADR-0014](adr/0014-nightly-offsite-snapshot-to-google-drive.md) — nightly offsite snapshot to Google Drive
- [ADR-0015](adr/0015-shared-tab-and-two-users.md) — Shared tab, payer and two users
- [ADR-0016](adr/0016-forgiveness-of-shared-balance.md) — Forgiveness of the Shared balance: Javi gives up what Carla owes, in its own table
- [ADR-0017](adr/0017-reading-bank-accounts.md) — reading bank accounts through Enable Banking, in a Bank tab only for Javi

Operational runbooks live in [docs/deployment/](deployment/): the [mini-PC runbook](deployment/mini-pc/README.md) and the [restore runbook](deployment/restore-runbook.md).
