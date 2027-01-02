# Restore runbook — recover the database from a Drive snapshot

When a bad write, a corruption, a broken migration or a dead drive has damaged
the live database, this is how you put a known-good snapshot back. It is the
operator counterpart to the nightly offsite backup
([ADR-0014](../adr/0014-nightly-offsite-snapshot-to-google-drive.md)): the timer
*makes* dated snapshots on Google Drive; this runbook *promotes* one back into
production. It also covers the first real restore of a fresh guest
([mini-PC runbook](mini-pc/README.md), step 8).

Commands that run **on the box** (the Proxmox host or the `life-ledger` guest,
CT `101`) are `bash`; commands on the dev machine are `pwsh`
([AGENTS.md](../../AGENTS.md)). Run the `bash` blocks in the guest as root, for
example `ssh root@192.168.1.167` then `pct enter 101`.

> **Scope.** Data damage and box loss. The RPO is 24 hours (ADR-0014): the newest
> snapshot is at most one night old, so anything written since 03:00 is lost.

> **Dry-read 2026-10-04 against CT 101.** Unit and timer names, the
> `/var/lib/life-ledger` symlink into `/var/lib/private/life-ledger`, the dynamic
> uid lookup, `rclone`/`sqlite3` on the guest, listing and downloading
> `daily/` and `monthly/` through `gdrive:life-ledger`, the three-check gate (it
> passed on the newest daily, goose version 2, 85 expenses) and
> `LIFELEDGER_IMAGE` in the updater all matched. The stop/swap/start steps and the
> pin drop-in were read, not executed, so the live app stayed up.

## Names used below

| What | Value |
| --- | --- |
| App unit | `life-ledger.service` |
| Updater | `life-ledger-update.service` and `life-ledger-update.timer` |
| Live DB | `/var/lib/life-ledger/expenses.db` (a symlink into `/var/lib/private/life-ledger`, because of `DynamicUser`) |
| rclone remote | `gdrive:life-ledger`, config `/etc/life-ledger/rclone.conf` |
| Snapshots | `daily/YYYY-MM-DD.db.age`, `monthly/YYYY-MM.db.age`; restores also leave `pre-restore/` |
| Old snapshots | the same names without `.age`: unencrypted, from before the backup was encrypted |
| `age` public key | `AGE_RECIPIENT` in `/etc/life-ledger/backup.env` |
| `age` private key | only in the password manager (`AGE-SECRET-KEY-...`), never in a file on the box |

`pre-restore/` is outside `daily/`, so the nightly prune never touches it.

Opening an encrypted snapshot needs the private key. Step 1 asks for it and keeps
it in memory only. If you think that someone else is inside the box, do not type
the key there: rebuild the guest first.

## The one gate: is a migration implicated?

> **Did a database migration cause or contribute to the damage?**

- **No** — a fat-finger delete, corruption, an app-logic bug, a dead drive. Take the
  [ordinary restore](#ordinary-restore).
- **Yes** — a migration itself mangled the data, or shipped alongside the bug.
  Take the [migration-is-the-bug](#migration-is-the-bug-pin-an-older-image)
  path: restoring old data under the *current* binary would re-run the bad
  migration on boot and damage it again.

## Ordinary restore

### 1. List the snapshots and download one

```bash
export RCLONE_CONFIG=/etc/life-ledger/rclone.conf
rclone lsl gdrive:life-ledger/daily      # newest 7 nights
rclone lsl gdrive:life-ledger/monthly    # month-ends, kept forever
SNAPSHOT=daily/2027-01-10.db.age         # the newest one that predates the damage
```

Then run this block as it is, for both kinds of snapshot. It leaves the database in
`/root/restore.db`. For a name that ends in `.age` it asks for the private key:
paste the `AGE-SECRET-KEY-...` line (nothing is shown) and press Enter.

```bash
rm -f /root/restore.db /root/restore.db.age
if [[ $SNAPSHOT == *.age ]]; then
  rclone copyto "gdrive:life-ledger/$SNAPSHOT" /root/restore.db.age &&
    read -rsp 'age private key: ' AGE_KEY && echo &&
    age -d -i <(printf '%s\n' "$AGE_KEY") -o /root/restore.db /root/restore.db.age &&
    echo "decrypted"
  unset AGE_KEY
  rm -f /root/restore.db.age
else
  rclone copyto "gdrive:life-ledger/$SNAPSHOT" /root/restore.db && echo "downloaded"
fi
```

It must end with `decrypted` or `downloaded`. `no identity matched` means that the
snapshot was encrypted for another key.

### 2. Run the same three-check gate on it

The same gate the nightly script applies before it uploads. Do not install a file
that fails it.

```bash
[[ $(sqlite3 /root/restore.db 'PRAGMA integrity_check') == ok ]] || echo "FAILED integrity_check"
sqlite3 /root/restore.db 'SELECT MAX(version_id) FROM goose_db_version'   # must be >= 1
sqlite3 /root/restore.db 'SELECT COUNT(*) FROM expense'                  # note this row count
```

It must open, report `ok`, and have a goose version of at least 1. If it fails,
pick an older snapshot.

### 3. Stop the app and the update timer

The app must not write during the swap, and the updater must not restart the unit
under you.

```bash
systemctl stop life-ledger-update.timer
systemctl stop life-ledger.service
```

### 4. Keep the current DB as a dated `pre-restore` copy, locally and on Drive

A wrong restore must itself be reversible. Copy the DB and its `-wal` and `-shm`
sidecars (the files that exist), then upload them as one encrypted archive. The
block is one `&&` chain, so nothing is uploaded if the encryption fails.

```bash
STAMP=$(date -u +%Y-%m-%dT%H%M%SZ)
KEEP=/root/pre-restore-$STAMP
AGE_RECIPIENT=$(sed -n 's/^AGE_RECIPIENT=//p' /etc/life-ledger/backup.env)
mkdir -p "$KEEP" &&
  cp -a /var/lib/private/life-ledger/expenses.db* "$KEEP/" &&
  tar -C "$KEEP" -cf "$KEEP.tar" . &&
  age -r "$AGE_RECIPIENT" -o "$KEEP.tar.age" "$KEEP.tar" &&
  rclone copyto "$KEEP.tar.age" "gdrive:life-ledger/pre-restore/$STAMP.tar.age" &&
  rclone lsl gdrive:life-ledger/pre-restore      # confirm it landed
rm -f "$KEEP.tar" "$KEEP.tar.age"
```

The plain copy stays in `/root/pre-restore-<stamp>` on the box: delete it when you
are sure of the restore. To open the one on Drive, download it and decrypt it as in
step 1, and extract the result with `tar -xf`.

If the drive is dead and there is no live DB to keep, skip this step.

### 5. Install the snapshot and remove the sidecars

Ownership comes from the unit's `StateDirectory`: the directory belongs to the
app's dynamic uid, and the file must match it. The stale `-wal`/`-shm` belong to
the old DB and must go, or SQLite would replay them onto the snapshot.

Work through `/var/lib/life-ledger`, not `/var/lib/private/life-ledger`: on a
running guest it is the symlink into the private directory, and on a fresh guest
(where the unit has never started) it is the plain directory `bootstrap.sh`
created, which systemd moves into `/var/lib/private` and chowns on the first
start. `/var/lib/private/life-ledger` does not exist yet on a fresh guest.

The block is one `&&` chain so a missing or empty `/root/restore.db`, or a failed
`cd`, stops it before the `rm`.

```bash
test -s /root/restore.db &&
  cd /var/lib/life-ledger &&
  uid=$(stat -c %u .) &&
  rm -f expenses.db expenses.db-wal expenses.db-shm &&
  install -o "$uid" -g "$uid" -m 0644 /root/restore.db expenses.db &&
  rm /root/restore.db
```

### 6. Start the unit and verify

```bash
systemctl start life-ledger.service
sleep 4
curl -fsS http://127.0.0.1:8080/health          # ok
sqlite3 -readonly /var/lib/life-ledger/expenses.db 'SELECT COUNT(*) FROM expense'   # the count from step 2
systemctl start life-ledger-update.timer
```

Then check the data in the UI at `https://ledger.carnero.net`, and run
`systemctl start life-ledger-backup.service` so Drive holds the restored state
tonight. A restored box with a failing unit is usually a missing DB:
`life-ledger.service` has `AssertPathExists=` on the DB path (ADR-0003), so a
restore that left no file there leaves the unit *failed* instead of starting an
empty ledger.

## Migration-is-the-bug: pin an older image

Migration implicated. You need **code that never had the bad migration**, carrying
**old data**. Never split the two: start the old binary only on the old data.

**1. Pick the snapshot and an image SHA, both from before the bad migration.**
Images are tagged by `github.sha`
(`ghcr.io/emepetres/life-ledger:<sha>`). Nothing records which SHA was live when a
snapshot was taken, so correlate by hand: match the snapshot's date against the git
history to find a commit from before the bad migration merged.

Not every commit has an image: docs-only and deploy-only pushes publish nothing,
tags use the **full 40-character** SHA, and `ghcr-cleanup.yml` keeps only the 10
newest versions. Pick from the tags that actually exist:

```bash
crane ls ghcr.io/emepetres/life-ledger      # full-SHA tags still on GHCR
```

If no surviving tag predates the bad migration, build one from that commit and
push it by hand before continuing. While a pin is in place the cleanup can still
delete the pinned version once 10 newer builds exist, after which every updater
run fails on `crane digest`: revert the pin (step 6) before that happens.

**2. Do the ordinary restore steps 1–5** (download, gate, stop the app and the
timer, keep the `pre-restore` copy, install the snapshot). Stop *before* step 6:
the unit stays stopped.

**3. Pin the updater to the old image with a systemd drop-in.** The updater
already honours `LIFELEDGER_IMAGE`.

```bash
OLD_SHA=<git sha from before the bad migration>
mkdir -p /etc/systemd/system/life-ledger-update.service.d
cat >/etc/systemd/system/life-ledger-update.service.d/pin.conf <<EOF
[Service]
Environment=LIFELEDGER_IMAGE=ghcr.io/emepetres/life-ledger:$OLD_SHA
EOF
systemctl daemon-reload
rm -f /var/lib/life-ledger-updater/failed.digest   # a past failed digest would be skipped
systemctl start life-ledger-update.service         # swaps the binary, restarts the unit, checks /health
journalctl -u life-ledger-update -n 30             # "updated to sha256:..."
```

The old binary boots on the old snapshot, sees its own schema version, and goose
is a no-op. **Do not run `goose down`** on the live schema.

**4. Keep the pin and restart the timer** (`systemctl start life-ledger-update.timer`).
With the pin in place the timer sees an unchanged digest and does nothing, so the
bad `:latest` is not pulled again.

**5. Verify** as in ordinary step 6.

**6. Revert the pin once a fixed image is on `:latest`.** Until then the box runs
old code, and you lose whatever good code shipped with the bad migration.

```bash
rm /etc/systemd/system/life-ledger-update.service.d/pin.conf
systemctl daemon-reload
systemctl start life-ledger-update.service        # pulls :latest (the fix) and swaps it in
```

## Restoring onto a fresh guest

A new or wiped guest has no DB, so `life-ledger.service` will not start. Run the
ordinary restore from step 1, skipping steps 3 and 4 (there is nothing to stop or
keep). The first start needs the guest bootstrapped (it installs `age` and
`rclone`) and `rclone.conf` in place ([mini-PC runbook](mini-pc/README.md), step 7).
An encrypted snapshot also needs the `age` private key from the password manager:
nothing on the old box can replace it. Put `HEALTHCHECK_URL` and `AGE_RECIPIENT`
back in `backup.env` before you run the backup again.

## Why it is shaped this way

[ADR-0014](../adr/0014-nightly-offsite-snapshot-to-google-drive.md) for the backup
design and its accepted risks, [ADR-0003](../adr/0003-persistence-and-storage.md)
for why a missing DB fails loudly, and
[ADR-0011](../adr/0011-runtime-lxc-static-binary.md) for the updater.
