# Host Life Ledger on the home mini-PC

Life Ledger runs on the **home mini-PC**, a Proxmox box that is always on, after leaving Azure (the company subscription closed). It costs €0 extra, and its storage was **proven by measurement**: real ext4, POSIX locks that conflict across processes, a consistent `VACUUM INTO`, and every acknowledged SQLite commit surviving an unclean power cut, on the host and in an unprivileged LXC ([#96](https://github.com/emepetres/life-ledger/issues/96)).

## Considered options

- **Fly.io** (~$2/mo): volumes are unreplicated, so no more durable than home and still needing offsite backup.
- **Oracle Always Free**: reclaims idle instances, which describes this app exactly.
- **Railway** ($5/mo): storage medium undocumented. Cloud Run, Cloudflare, Render, Koyeb and Vercel lack an always-on process or a POSIX block device.

## Consequences

- **The dev is the on-call operator**, knowingly: host and guest patching, a single drive with no spare, a couple of unclean power cuts a year, home ISP outages, and the public IPv4 at risk on a house or ISP change.
- **Availability is best-effort**; outages of hours are fine, but the app must come back on its own after a power cut.
- **RPO is 24 hours** (nightly offsite snapshot, ADR-0014).
- **Exactly one app instance.** SQLite is single-writer (ADR-0003); never run two.
- **The binary embeds tzdata** (`import _ "time/tzdata"`) and runs with `TZ=Europe/Madrid`, so "today" is the local day. The import looks unused: do not remove it.
- **Portability invariant**: the app stays a host-neutral image on public GHCR, its backup goes to any rclone remote, and no Proxmox-specific code enters the app. Moving means "restore the snapshot elsewhere, repoint DNS"; any successor host must pass the #96 storage probe first.
