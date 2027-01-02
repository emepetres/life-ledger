# Life Ledger

Personal expense register — a single free-text line becomes a stored **Expense**
on the server, listed, edited, and deleted. See [GLOSSARY.md](GLOSSARY.md) for the
domain language and [issue #9](https://github.com/emepetres/life-ledger/issues/9)
for the full feature spec.

## Run locally

Requires [Go](https://go.dev/dl/) 1.26+. No external services.

The ledger is guarded by a password per user — Javi's, and optionally Carla's, who sees only the Shared tab (ADR-0004, ADR-0015) — enforced in-app and
identical locally and in production. So that the app boots, first generate a
bcrypt hash of your chosen password and set it in the environment — the plaintext
is never stored:

```pwsh
$Env:LIFELEDGER_PASSWORD_HASH = "$(make -s hash-password)"   # prompts for the password
make run                                                       # or: go run ./cmd/life-ledger
```

Then open <http://localhost:8080>, log in, and start entering expenses. The
health probe at `/health`, the login page, and static assets are reachable
without a session; everything else requires one.

### Configuration

| Env var                    | Default       | Meaning                                                                                                                                                                                                               |
| -------------------------- | ------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `LIFELEDGER_ADDR`          | `:8080`       | Listen address (`host:port` or `:port`).                                                                                                                                                                              |
| `LIFELEDGER_DB_PATH`       | `./data/expenses.db` | SQLite database file; created (with its parent directory) if absent, opened as-is otherwise.                                                                                                                                            |
| `LIFELEDGER_BANK_APP_ID`   | _(optional)_  | Id of the application registered at Enable Banking, the provider that reads bank accounts (ADR-0017). The bank features need this, `LIFELEDGER_BANK_KEY_PATH` and `LIFELEDGER_PUBLIC_URL`: if one is missing or wrong, the app logs why and starts with them off. |
| `LIFELEDGER_BANK_KEY_PATH` | _(optional)_  | File with that application's RSA private key, in PEM format. |
| `LIFELEDGER_CARLA_PASSWORD_HASH` | _(optional)_ | bcrypt hash of Carla's password. Unset, only Javi can log in. Carla sees only the Shared tab (ADR-0015). |
| `LIFELEDGER_PASSWORD_HASH` | _(required)_  | bcrypt hash of Javi's password (generate with `make hash-password`). The app won't boot without it.                                                                                                               |
| `LIFELEDGER_PUBLIC_URL`    | _(optional)_  | Address the app is reached at, such as `https://ledger.carnero.net`, for the bank to send Javi back to. |
| `LIFELEDGER_SECURE_COOKIE` | `false`       | Sets the session cookie's `Secure` flag. Leave off for local `http://localhost`; set `true` in production (HTTPS).                                                                                                    |
| `LIFELEDGER_SESSION_KEY`   | _(ephemeral)_ | Session-cookie signing secret. **Required** when `LIFELEDGER_SECURE_COOKIE=true` (production). Left unset for local QA, a random key is generated per boot (sessions drop on restart). Rotating it logs everyone out. |

```pwsh
$Env:LIFELEDGER_ADDR = "127.0.0.1:9000"; go run ./cmd/life-ledger
```

## Build

Produces a single fully-static binary (cgo disabled), ready for a `FROM scratch`
container image:

```pwsh
make build        # -> bin/life-ledger

# Linux container target from any dev OS:
$Env:CGO_ENABLED = 0; $Env:GOOS = "linux"; $Env:GOARCH = "amd64"
go build -o bin/life-ledger ./cmd/life-ledger
```

Templates and static assets (including the vendored, version-pinned htmx script)
are embedded via `go:embed`, so the binary is self-contained — no CDN, no
sidecar files.

The container image is built the same way (`docker build .`, or `make docker-build`):
a multi-stage Dockerfile compiles the static binary and drops it into a
distroless image (ADR-0011).

## Deploy

Life Ledger runs on the home mini-PC (ADR-0010, ADR-0011) and is shipped by
GitHub Actions. To deploy, merge to `main`:

1. The gated CI/CD workflow runs the tests, then publishes the image to
   `ghcr.io/emepetres/life-ledger` (`:<sha>` and `:latest`) when image-affecting
   files changed.
2. The box's updater polls GHCR and swaps in the new binary, rolling back if
   `/health` fails. The new version is live about 5 minutes after the image is published.

`ghcr-cleanup.yml` prunes old package versions weekly, keeping the 10 newest.

Setting up the box (guest, tunnel, secrets, backup, restore) is covered by the
[mini-PC runbook](docs/deployment/mini-pc/README.md); copy
[`.env.example`](.env.example) to `.env` as the operator file for it. The overall
system — modules, request flow, and deployment topology — is in
[docs/architecture.md](docs/architecture.md).

## Test

```pwsh
make test         # or: go test ./...
make check        # what CI runs: gofmt, go vet and the tests
```

Correctness lives at two seams (see the spec): pure-function parser unit tests
(future slice) and black-box HTTP-boundary tests via `net/http/httptest`.

## Layout

```
cmd/life-ledger/     entrypoint (reads config, wires auth, starts the server)
cmd/hashpw/          helper: bcrypt-hash a password for LIFELEDGER_PASSWORD_HASH
internal/server/     HTTP handlers: Expenses, Shared and Bank tabs, Settings, add/edit/delete, login/logout, health
internal/auth/       session cookie, rate limiter, and the protective middleware
internal/enablebanking/  client for the provider that reads bank accounts
internal/bank/       Bank records, and which downloaded transactions are new
internal/download/   background and daily downloads of the Bank accounts
internal/store/      SQLite persistence (self-creating, embedded migrations)
internal/expense/    free-text entry parser and the Expense record
web/                 go:embed'd templates and static assets
  templates/         html/template sources
  static/vendor/     vendored, version-pinned third-party assets (htmx)
```
