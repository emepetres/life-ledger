# Nightly offsite snapshot to Google Drive

A **box-side script and systemd timer** (03:00 Europe/Madrid, `Persistent=true`) takes a `VACUUM INTO` snapshot of the database, checks it, and uploads it with **`rclone`** to Google Drive. The app plays no part (ADR-0003). Restore is an operator action in the [restore runbook](../deployment/restore-runbook.md).

- **Integrity gate before the copy**: upload only if the snapshot opens, `PRAGMA integrity_check` is `ok` and the migration version is ≥ 1. A blind copy would replicate corruption into every daily; a failing gate uploads nothing and prunes nothing.
- **Retention: 7 dailies, month-ends forever.** On the 1st the run also writes `monthly/<previous month>.db`. Storage is cents, so keeping month-ends is a look-back choice, not a cost one.
- **Prune inside the script, not by a remote lifecycle rule**: a lifecycle rule keeps deleting when the job stops and degrades to zero backups; a script prune degrades to stale-but-present. So "7 days" is 7–9 in practice.
- **Encrypted with `age` after the gate** *(decided 2027-01-02, not built yet)*: the database will hold bank data (ADR-0017), with other people's names and IBANs. The box has only the public key, so it can write snapshots but not read them. Without that key the run fails and uploads nothing: it never falls back to an unencrypted copy.
- **healthchecks.io as dead-man's switch**: start/success/fail pings, emailing on a failure or a missed night, including when the whole box is down.
- **Google Drive, not B2/R2**: already paid for and watched; no new account or bill. Moving off it is an rclone config change. The OAuth client must be published *In production* with the `drive.file` scope; left in *Testing*, its token expires in 7 days and the backup silently dies.
- **Runs as the app's dynamic user**, so no root-owned `-wal`/`-shm` appears beside the DB.

## Accepted risks

- **RPO of 24 hours**: a disk failure loses up to a day of writes. Per-write offsite shipping would put a backup role back in the app.
- **Snapshots from before the encryption stay unencrypted**: they hold no bank data. A compromise of the Google account or the box's token exposes them.
- **Losing the private key loses every encrypted snapshot.** It lives only in the password manager.
- **The snapshot→commit link is not recorded**: if a migration is the bug, the operator correlates dates with git history by hand.
