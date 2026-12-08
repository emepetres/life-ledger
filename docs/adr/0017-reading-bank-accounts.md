# Reading bank accounts

**Status:** proposed. The bank-data provider and the storage shape are not decided yet.

Javi wants the movements of his real bank accounts in the app, downloaded automatically instead of being typed in. They are kept apart from what he enters by hand, so that a later feature can match them to his Expenses and Incomes. Vocabulary in [GLOSSARY.md](../../GLOSSARY.md) (**Bank account**, **Bank transaction**, **Account**).

## Decision

| Aspect | Decision |
| --- | --- |
| Ownership | Bank accounts belong to Javi only. Carla has none and cannot see them. |
| What is kept | Only booked movements, not pending ones. Each Bank transaction is kept exactly as the bank reported it and is never changed by the user. |
| Totals | A Bank transaction is neither an Expense nor an Income. It counts in no totals and not in the Shared balance. |
| Listing | Only in a Bank tab, visible only to Javi. |
| Connection | A connection to a bank lasts a limited time and must be renewed by Javi signing in at the bank again. The Bank tab warns before it lapses and offers to reconnect. |
| Out of scope | Matching Bank transactions to Expenses and Incomes is a later feature. |

## Why this and not the alternatives

- **Kept apart, not turned into Expenses**: Javi's hand-entered Expenses and Incomes already count the same money, so storing a downloaded movement as an Expense would count it twice. They stay a separate, read-only record until they can be matched.
- **Kept verbatim**: the bank's report is the reference that later matching compares against, so it must not drift with user edits.
- **Booked only**: a pending movement can still change or disappear, so it is not a stable record to keep.
