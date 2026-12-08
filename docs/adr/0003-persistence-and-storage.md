# Persistence: SQLite on local disk, no backup role in the app

Records live in one **SQLite** file on the guest's **persistent local ext4** (ADR-0010), opened through the pure-Go **`modernc.org/sqlite`** driver, with the schema managed by **goose migrations embedded in the binary** and applied on startup. The app opens the file (creating it if absent, so local QA and CI need zero config) and does nothing else: **offsite backup lives outside the app** (ADR-0014).

- **SQLite** fits one process, two users and a handful of writes a day, and keeps local runs identical to production. Graduate to PostgreSQL only if the single-writer invariant breaks (several app instances or real write load).
- **`modernc.org/sqlite`** over the cgo `mattn/go-sqlite3`: a fully static binary with no C toolchain in CI; its speed penalty is irrelevant here.
- **Embedded migrations** keep the single deployable unit and make schema changes versioned instead of hand-rolled.
- **No in-app backup.** The Azure-era backup-on-write machinery was removed entirely, with no unused hook kept "in case"; git history keeps the old seam.
- **A missing DB fails loudly, outside the app.** The systemd unit has `AssertPathExists=` on the DB path, so a lost mount or wiped guest leaves the unit failed instead of starting an empty ledger that the nightly job would then upload. Restore and first bootstrap are manual runbook steps.
- **`synchronous=FULL`, set explicitly.** With a 24 h offsite RPO the local disk is the only copy of the day's writes; `NORMAL` survived a measured power cut but SQLite does not guarantee it in WAL mode, and one fsync per commit costs nothing at this volume.
- **Box-side scripts, not the app, own the fsync rule**: they `sync` any file they rely on; healthchecks.io, not a local status file, says whether last night's backup ran.
