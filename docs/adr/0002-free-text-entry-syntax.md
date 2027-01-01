# Free-text entry syntax and parse rules

A record is entered as one free-text line: `<amount> <description + floating markers>`. The amount is the first bare positive number (`.` or `,` decimal); `@tag` sets the account; `-N` (N days ago) or `DD/MM` sets the date (default today); whatever remains is the description. `+` (income, ADR-0009) and `=` (settlement, ADR-0015) extend this syntax.

Parse leniently and refuse to save only when the line is missing something required or is ambiguous: no amount, empty description, two date tokens, two `@account` tokens. A server-rendered live preview (htmx, the Go parser itself, no duplicate client parser) shows the resolved fields, and the server re-validates on submit so a no-JS post is gated too.

Deviations worth recording:

- **Amount first**, not description first: it is the one token that must be machine-read exactly.
- **`@` sigil for the account**, not a trailing comma: commas collide with natural descriptions and force positional order.
- **`-N` relative dates**: the common non-today case is one or two days back; the preview resolves it so counting is never trusted blind. A leading `-` is never a negative amount.
- **`DD/MM` resolves to the most recent occurrence at or before today** (logging a few days late is the norm); `DD/MM/YYYY` is the only way to name a future or year-old date. The exception is `29/02`: it resolves to the most recent 29 February that exists, even when that is more than a year old.
- **Description required**: an amount-only expense carries no information.
