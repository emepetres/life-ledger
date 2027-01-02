# Reading bank accounts

**Status:** accepted on 2027-01-02.

Javi wants the movements of his real bank accounts in the app, downloaded automatically instead of being typed in. They are kept apart from what he enters by hand, so that a later feature can match them to his Expenses and Incomes. Vocabulary in [GLOSSARY.md](../../GLOSSARY.md) (**Bank account**, **Bank transaction**, **Bank connection**, **Account**).

## Decision

| Aspect | Decision |
| --- | --- |
| Ownership | Only Javi sees Bank accounts, also the ones he holds jointly. Carla cannot reach them. |
| Provider | Enable Banking, with a free application limited to Javi's own linked accounts. |
| Who downloads | The app itself, once a day. The first download starts as soon as a bank is connected. |
| What is kept | Booked movements from 1 January 2026, not pending ones. Every field the bank gives, including the other party's name and IBAN, but no balances. Never edited or deleted by the user. |
| Repeats | Recognised by reference, date and amount, and then by date, amount and text, counting occurrences. In doubt, both are kept. The reference is not a unique key. |
| Totals | A Bank transaction is neither an Expense nor an Income. It counts in no totals and not in the Shared balance. |
| Listing | Only in a Bank tab, visible only to Javi, read-only and without day totals. |
| Connection | A Bank connection lasts a limited time and Javi renews it from the app. A banner on every page warns him from 15 days before, once it has ended, and after 3 days in a row without a correct download. What was downloaded stays when a connection ends. |
| Account tag | Each Bank account has a name and an optional Account tag, unique among Bank accounts. It changes nothing in Expenses or Shared: later matching will use it. |
| Private key | In a root-only file on the box. Without it the app starts, with the bank features off. |
| Out of scope | Matching Bank transactions to Expenses and Incomes is a later feature. |

## Why this and not the alternatives

- **Kept apart, not turned into Expenses**: Javi's hand-entered Expenses and Incomes already count the same money, so storing a downloaded movement as an Expense would count it twice. They stay a separate, read-only record until they can be matched.
- **Kept verbatim**: the bank's report is the reference that later matching compares against, so it must not drift with user edits.
- **Booked only**: a pending movement can still change or disappear, so it is not a stable record to keep.
- **In the app, not in a GitHub workflow**: a workflow cannot reach the database, and would need a machine login and the bank key outside the box.
- **No unique key on the reference**: the provider says that some banks omit, repeat or change it. A visible duplicate is better than a movement lost in silence.
- **Not month by month**: many banks open the full history only for about an hour after signing in, and then only the last 90 days.
- **No day totals**: a transfer between two of Javi's own accounts would distort them.

## Consequences

- The database now holds other people's names and IBANs, so the nightly snapshot is encrypted before the first real movement is stored (ADR-0014).
- The app calls an outside service for the first time.
