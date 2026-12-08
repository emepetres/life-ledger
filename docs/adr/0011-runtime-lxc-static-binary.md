# Run the static binary in an unprivileged LXC, pulled from the GHCR image

On the mini-PC (ADR-0010), Life Ledger runs as a **plain systemd service in an unprivileged Debian LXC** (`life-ledger`), with **no container runtime**. The GHCR image stays the build artifact: a timer in the guest polls `:latest` by digest, extracts the binary with `crane`, swaps it in, restarts the unit and rolls back if `/health` fails.

## Considered options

- **Docker/Podman inside the LXC**: unsupported by Proxmox and broken by past AppArmor/runc regressions; with one operator that fragility is a recurring cost.
- **Proxmox native OCI→LXC** (tech preview): every update destroys and recreates the guest.
- **VM + Docker**: the supported path, but a second OS to patch, ~0.5–1 GB RAM, and its disk was not covered by the storage probe.

## Consequences

- **The process runs the binary, not the image**, so it is not byte-identical to what CI tested. The guest supplies what distroless gave: CA certificates, a non-root `DynamicUser`, a read-only root. Do not "fix" this back to Docker without revisiting the reasons above.
- **Secrets** live in root-only files in the guest; the password manager holds the canonical copy. The backup keys must never exist only on the box.
- **Network**: the guest gets outbound internet, DNS and the gateway, and is denied the rest of the LAN.
- **Auto-start chain**: BIOS power restore → Proxmox → guest `onboot` → unit `Restart=always`.
