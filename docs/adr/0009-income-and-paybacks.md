# Income and paybacks

When I front a group ticket and the others pay me back, the expense must net down without breaking ADR-0001's "full amount paid" rule. An **Income** is a record that subtracts from totals; a **Payback** is an Income linked to one Expense (`linked_expense_id` set, `ON DELETE CASCADE`). **Net cost** = paid − Σ linked paybacks, derived at render time and never stored; it may go negative (over-repaid), and that is not gated.

- **Separate `income` table**, not a negative row in `expense`: `expense` keeps its full-amount invariant untouched and the feature is purely additive. Reuse happens in code (shared parser and a shared embedded base struct), not in the table. Amounts stay positive magnitudes; the table carries the meaning, not the sign.
- **Entry: a leading `+`** before the amount (`+30 Bob's share @bbva`) marks an income; everything else in ADR-0002 is unchanged. The payback link is never typed: a per-row "+ payback" action opens the entry box pre-linked.
- **An edit keeps the record's kind and link.** Editing an expense with a `+` line, or an income without one, is refused at the save gate, not converted: converting would move the row between tables, change its id, and cascade-delete paybacks on a typo. To change kind, delete and re-add. An edit never re-parents a payback, and a payback line must keep its `+`.
- **Over-repayment is ungated**: capping Σ paybacks at the paid amount would need expected-share tracking, which is out of scope.
- **Display is net-first; storage stays full.** A fronted expense shows its net cost with the paid amount struck through and its paybacks expandable. Whatever nets against an expense (paybacks, an over-repaid net) shows green with a `−`; a standalone income shows blue with no `−`, because it nets against nothing on screen. The day total is the net cost of expenses only, so a one-off income never moves it.
- **The store stays a thin per-table repository**: two reads (expenses, incomes) stitched in memory by the server. The list reads one page of a tab, filtered in SQL, where a Payback is selected by its Expense's date and tab; only the Shared balance reads every record; net cost is a display concept, not a storage one.

Out of scope: who-owes-what tracking, reporting over net cost, multi-currency paybacks.
