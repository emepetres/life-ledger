# Access model and auth

Life Ledger holds personal financial data on the public internet, so it requires **real authentication**, enforced **in-app** with **one bcrypt-hashed password per User** (ADR-0015) and a **signed stateless session cookie**. TLS is terminated by Cloudflare (ADR-0013); the app has no redirect code.

- **Real auth, not an unguessable URL** (splittypie's stance): URLs leak via history, referrers and logs, and can't be rotated without breaking the bookmark.
- **In-app, not a platform auth layer**: the same login path runs locally and in production, and the security lives in the repo. A platform layer (e.g. Cloudflare Access) stays available *on top*.
- **Passwords, not OAuth**: two known users; an IdP redirect dance is out of proportion to the threat.
- **Login form + signed cookie, not HTTP Basic**: real logout, fits htmx, credential sent once.
- **Stateless cookie, no sessions table**: "log out everywhere" means rotating the signing key; per-session revocation doesn't matter here. 30-day sliding expiry.
- **Brute force**: bcrypt plus a light per-IP in-memory rate limit on the login POST; no hard lockout (self-lockout risk).
- **`Secure` cookie flag is env-conditional**: always-on silently breaks login over `http://localhost`. `HttpOnly` and `SameSite=Lax` are always set.
- **CSRF tokens consciously deferred**: `SameSite=Lax` closes the practical vector for a same-origin app with two known users.
- Only `/login`, `/health` and static assets bypass the session check.
