# Life Ledger

Javi's personal register of expenses and incomes, entered as free text, with a tab shared with Carla and the movements downloaded from his bank accounts.

## Language

### Records

**Expense**:
A single stored spending record. Carries a date, an **Amount**, a description, a **Payer**, and optional markers.
_Avoid_: Transaction, entry, movement

**Income**:
A stored record of money received; structurally an Expense that subtracts from the totals instead of adding to them. Never **Shared**.
_Avoid_: Credit, refund, deposit

**Payback**:
An Income linked to a specific Expense: money received back against something Javi fronted. Its date and **Account** are its own, independent of the Expense. An Income without that link is a standalone income.
_Avoid_: Repayment, settlement, reimbursement

**Amount**:
The full amount actually paid for an Expense (or received for an Income), never reduced by paybacks or halving.
_Avoid_: Price, cost, total

**Net cost** (derived):
An Expense's Amount minus its Paybacks; negative when over-repaid. Never stored.
_Avoid_: Balance, remainder, owed

**Account** (tag):
An optional free-text label naming which account or card a record was paid from (personal, work, common, home); "personal" when blank. Any text is valid. Javi can give a tag to at most one **Bank account**, to say which real account it stands for.
_Avoid_: Wallet, source, card

### Shared tab

**User**:
One of the two people the app knows: **Javi**, the owner, and **Carla**, his partner, who only sees the Shared tab.
_Avoid_: Account (taken), member, partner

**Shared** (flag):
Marks an Expense as split 50/50 between the two Users, whoever paid it. The Amount stays the full amount paid.
_Avoid_: Split, halved, half

**Payer**:
The User who paid an Expense; Javi for every expense that predates the Shared tab.
_Avoid_: Owner, author

**Shared balance** (derived):
Who owes whom, and how much: for each Shared expense the Payer is owed half its **Net cost**, and **Settlements** and **Forgiveness** move it back. Never stored.
_Avoid_: Debt, total owed

**Settlement**:
Real money moving between the two Users to settle the Shared balance. Not Shared and not halved: it only moves the balance, and counts in Javi's totals.
_Avoid_: Repayment, payback (that is linked to an Expense)

**Forgiveness**:
Javi giving up some or all of what Carla owes him, without money moving. It lowers the Shared balance but is neither an Expense nor an Income and does not count in Javi's totals.
_Avoid_: Write-off, debt cancellation, waiver, settlement (that moves real money)

### Bank

**Bank account**:
A real account at a bank that Javi holds, alone or jointly, connected so its movements are downloaded automatically. Only Javi sees it, even when it is joint. Not the **Account** tag.
_Avoid_: Account (taken by the tag), connection, feed

**Bank connection**:
The permission to read one bank's Bank accounts, which Javi gives by signing in at the bank. It lasts a limited time, and he **renews** it by signing in again. The Bank accounts and their Bank transactions outlive it.
_Avoid_: Link, session, consent

**Bank transaction**:
A movement downloaded from a Bank account, kept exactly as the bank reported it. Neither an Expense nor an Income, and counts in no totals.
_Avoid_: Movement, transaction (alone), expense, statement line

### Entry

**Canonical entry line**:
A record rendered back into entry syntax from its stored fields, with an absolute date, so it re-parses to the same record. What fills the box when editing.
_Avoid_: Raw text, verbatim line

**Intent**:
What the user is doing with an entry line (adding a record, adding a Payback to an Expense, or editing an existing record); it decides which kind of record the line may become.
_Avoid_: Mode, action, context
