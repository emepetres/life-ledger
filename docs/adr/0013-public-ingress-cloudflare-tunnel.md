# Public ingress via Cloudflare Tunnel at `ledger.carnero.net`

Life Ledger is reached at **`https://ledger.carnero.net`** through a **remotely managed Cloudflare Tunnel**: `cloudflared` runs inside the `life-ledger` guest and dials out to Cloudflare's edge, which terminates TLS. No router port is opened, the home IP is never published, and the app binds `127.0.0.1:8080` only.

- **Tunnel, not port-forward + DDNS + Let's Encrypt**: no inbound port, no exposed home IP, no DDNS or ACME to run. The price is that Cloudflare sees plaintext traffic, accepted for a password-protected two-user app.
- **`cloudflared` in the app guest**, not a separate LXC or the Proxmox host: a separate guest would need a LAN rule into the app guest; the host would mix the hypervisor into the app's exposure. Moving the guest moves the ingress with it.
- **Remotely managed** (rule in the Cloudflare dashboard, one tunnel token on the box), not a locally managed `config.yml`: that needs the account-wide `cert.pem` and two artifacts to protect, for a single rule.
- **`cloudflared` auto-updates** via Cloudflare's apt repo: it is internet-facing and each release is supported for about a year.
- **No Cloudflare code in the app**: the login rate limit keys on the leftmost `X-Forwarded-For`; HTTP→HTTPS comes from the zone's *Always Use HTTPS*.
- **Cloudflare Access is deferred, not rejected**: the ready-made second gate if the login ever sees real attack traffic.
