#!/usr/bin/env bash
# Tests of the nightly backup (ADR-0014), against a local directory standing in
# for Google Drive. Not part of `make check`: it needs age, rclone and sqlite3.
#
#   make test-backup
#
# Only the clock and the healthcheck pings are faked; age, rclone and sqlite3
# are the real ones.
set -euo pipefail
script=$(cd "$(dirname "$0")/../guest" && pwd)/life-ledger-backup.sh
for tool in age age-keygen rclone sqlite3; do
  command -v "$tool" >/dev/null || { echo "missing tool: $tool" >&2; exit 1; }
done

root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
checks=0
failures=0
check() { # check <what must hold> <command...>
  checks=$((checks + 1))
  if "${@:2}"; then echo "  ok: $1"; else echo "  FAILED: $1"; failures=$((failures + 1)); fi
}

mkdir "$root/bin"
cat >"$root/bin/curl" <<'SH'
#!/usr/bin/env bash
echo "${!#}" >>"$PINGS"
SH
cat >"$root/bin/date" <<'SH'
#!/usr/bin/env bash
if [[ $1 == -d ]]; then exec /usr/bin/date -d "$TODAY $2" "${@:3}"; fi
exec /usr/bin/date -d "$TODAY" "$@"
SH
chmod +x "$root/bin/"*

age-keygen -o "$root/key.txt" 2>/dev/null
public_key=$(age-keygen -y "$root/key.txt")
public_key_line=("AGE_RECIPIENT=$public_key")

# A fresh box and an empty remote.
scenario() {
  echo "$1"
  box=$root/box
  remote=$root/remote/life-ledger
  rm -rf "$box" "$root/remote"
  mkdir -p "$box/run" "$box/creds" "$remote"
  printf '[drive]\ntype = alias\nremote = %s\n' "$root/remote" >"$box/creds/rclone.conf"
  : >"$box/pings"
  sqlite3 "$box/expenses.db" \
    "CREATE TABLE goose_db_version(version_id INTEGER); INSERT INTO goose_db_version VALUES (4);
     CREATE TABLE expense(concept TEXT); INSERT INTO expense VALUES ('made-up concept');"
}

# backup <today> [VAR=value...]: run the script and keep its exit code in $code.
# Later assignments win over the defaults.
backup() {
  code=0
  env PATH="$root/bin:$PATH" TODAY="$1" PINGS="$box/pings" \
    DB_PATH="$box/expenses.db" BACKUP_REMOTE=drive:life-ledger HEALTHCHECK_URL=http://hc \
    RUNTIME_DIRECTORY="$box/run" CREDENTIALS_DIRECTORY="$box/creds" \
    "${public_key_line[@]}" "${@:2}" bash "$script" >"$box/log" 2>&1 || code=$?
}

uploaded() { (cd "$remote" && find . -type f -printf '%P\n' | sort | paste -sd' '); }
uploaded_is() { [[ $(uploaded) == "$1" ]] || { echo "    on the remote: $(uploaded)"; return 1; }; }
last_ping_is() { [[ $(tail -n 1 "$box/pings") == "$1" ]]; }
exited_ok() { [[ $code == 0 ]] || { cat "$box/log"; return 1; }; }
exited_with_error() { [[ $code != 0 ]]; }
is_encrypted() { [[ $(head -c 21 "$1") == age-encryption.org/v1 ]]; }
decrypts_to_the_same_data() {
  rm -f "$root/restored.db"
  age -d -i "$root/key.txt" -o "$root/restored.db" "$1" &&
    diff <(sqlite3 "$box/expenses.db" .dump) <(sqlite3 "$root/restored.db" .dump)
}

scenario "an ordinary night"
backup 2027-01-10
check "the run succeeds" exited_ok
check "only the encrypted daily is uploaded" uploaded_is "daily/2027-01-10.db.age"
check "the daily is encrypted" is_encrypted "$remote/daily/2027-01-10.db.age"
check "the daily decrypts to the same data" decrypts_to_the_same_data "$remote/daily/2027-01-10.db.age"
check "success is pinged" last_ping_is http://hc

scenario "the 1st of the month"
backup 2027-02-01
check "the run succeeds" exited_ok
check "an encrypted month-end goes up too" uploaded_is "daily/2027-02-01.db.age monthly/2027-01.db.age"
check "the month-end decrypts to the same data" decrypts_to_the_same_data "$remote/monthly/2027-01.db.age"

refused() {
  check "the run exits with an error" exited_with_error
  check "the failure is pinged" last_ping_is http://hc/fail
  check "nothing is uploaded" uploaded_is ""
}

scenario "without the public key"
public_key_line=()
backup 2027-02-01
public_key_line=("AGE_RECIPIENT=$public_key")
refused
scenario "with an empty public key"
backup 2027-02-01 AGE_RECIPIENT=
refused
scenario "when the encryption fails"
backup 2027-02-01 AGE_RECIPIENT=age1notakey
refused
scenario "when the integrity gate trips"
sqlite3 "$box/expenses.db" 'DELETE FROM goose_db_version'
backup 2027-02-01
refused

scenario "retention"
mkdir -p "$remote/daily" "$remote/monthly"
for f in daily/old.db daily/old.db.age monthly/old.db monthly/old.db.age; do
  touch -d '8 days ago' "$remote/$f"
done
touch -d '6 days ago' "$remote/daily/recent.db" "$remote/daily/recent.db.age"
backup 2027-01-10
check "only dailies older than 7 days go, encrypted or not" uploaded_is \
  "daily/2027-01-10.db.age daily/recent.db daily/recent.db.age monthly/old.db monthly/old.db.age"

echo "$checks checks, $failures failed"
((failures == 0))
