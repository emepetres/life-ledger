# Running the app

How to start Life Ledger and sign in with a throwaway password, on an empty
database outside the repo. Run from the repo root.

```bash
export LIFELEDGER_PASSWORD_HASH="$(echo throwaway | go run ./cmd/hashpw)"
export LIFELEDGER_DB_PATH="$(mktemp -d)/expenses.db"
export LIFELEDGER_ADDR=127.0.0.1:8080
go run ./cmd/life-ledger
```

The last command keeps running: start it in the background. The app is ready when
<http://127.0.0.1:8080/health> answers 200. Templates and CSS are embedded in the
binary, so restart it to see a change.

## Sign in

Open <http://127.0.0.1:8080/login>, type `throwaway` in the only field, Password,
and press "Log in". It lands on `/`, signed in as Javi. The session is lost when
the app restarts.

Carla sees only the Shared tab (`/shared`). To sign in as her, also set
`LIFELEDGER_CARLA_PASSWORD_HASH` before starting, from a different password.

## Add data

The ledger starts empty. Type an entry line in the box on `/` and submit it, for
example `12.50 groceries @bankinter`. The syntax is in
[ADR-0002](../adr/0002-free-text-entry-syntax.md).
