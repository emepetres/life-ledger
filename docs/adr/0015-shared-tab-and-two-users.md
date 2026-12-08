# Shared tab, payer, and two users

Javi used to keep expenses shared with Carla in a separate app and retype them. Now they live in a **Shared tab** (`/shared`), either **User** can register them, and the app derives the **Shared balance**. Vocabulary in [GLOSSARY.md](../../GLOSSARY.md).

- **The tab decides what a line becomes**, not a marker: a line typed in the Shared tab is shared, split 50/50, with the full amount stored and the half derived (odd cents round half up). The tab is a property of the Intent, so preview, add and edit can't disagree.
- **Reuse `expense.split` as "shared" and add `paid_by`** (default Javi), rather than a `kind` enum or a separate table: the smallest change that keeps every legacy row and existing path (paybacks, edit window, canonical line) valid. The cost is a column named `split` meaning "shared"; renaming it needs a SQLite table rebuild for no behavioural gain.
- **Balance is derived, never stored**: per shared expense the payer is owed half its net cost (paybacks are assumed received by the payer); settlements move it back.
- **A Settlement is a `=40 …` line in the Shared tab**, stored as an expense (Javi → Carla) or an income (Carla → Javi) flagged `settlement`, not in its own table: it is real money moving through Javi's accounts, so it counts in his totals, reusing the existing kinds and edit path. It is listed only in the Shared tab.
- **The payer is whoever types the line**, kept on edit: no new form control. A wrong payer is fixed by delete and re-add.
- **Two passwords, no user selector**: the password typed decides who logs in, carried in the signed cookie. With a selector Carla could pick Javi and read his private ledger.
- **Carla sees only the Shared tab**: anything outside it answers 404 to her as if it did not exist, and her adds are always shared and paid by her. Either user may edit or delete any shared record.
