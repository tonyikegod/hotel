# Accounting engine: audit and roadmap

27 December 2026, task T164. This is phase 0 of the accounting brief: what
the system had, what it lacked, what was decided, and what comes next.

## 1. What was there

| Area | Before T164 |
|---|---|
| Double entry | Yes. `books.go` works the journal out from bills, orders, expenses and shifts. Nothing is typed twice and each entry balances to the kobo |
| Trial balance | Movements of a period only: no opening or closing balances |
| Checks | Rooms, bar, other charges, expenses and money received are compared with the reports |
| QuickBooks | Online (CSV) and Desktop (IIF), no day sent twice, corrections for what changed |
| Cash shifts | Float, expected, counted, difference posted to Cash Over and Short |
| Missing | Balance sheet, cash flow, opening balances, written journals, account pages, closing a month, equity, equipment, loans, suppliers, stock value, bank matching, budgets |

## 2. Findings

1. **Two profit figures could appear.** Reports → Profit counts bills and
   expenses. Accounts also counts written journals (depreciation, loan
   interest). Both are right for what they say; the reports are unchanged
   (owner decision 2). Accounts is the full one.
2. **Past days can move.** A stay's price is spread over its nights, so
   changing a stay changes nights already past. Closing the day doesn't stop
   that. Closing a month in Accounts now holds the closed figures still.
3. **Guest accounts are one figure**, what guests owe less what they paid
   ahead. The balance sheet now splits it booking by booking.
4. **Card and online money** stays in a clearing account until someone
   records the bank's payout. Nothing did that before.
5. **Stock is not valued.** `stock_items.cost_kobo` is one typed cost and
   quantities are fractions (REAL). What is bought counts as a cost when it is
   recorded as an expense. The statements say so.
6. **An expense has no supplier and is always paid at once.** Buying on
   credit needs a journal until phase 6.
7. **Speed.** The journal is worked out on each request. A year of 100,000
   entries takes about half a second here; with closed months only the open
   ones are worked out.

## 3. The main decision: one source of truth

The brief asks whether to replace the worked-out journal with a stored one.
**We kept it worked out, and stored only what can't be.**

- Daily work is never copied into a second ledger, so the two can't disagree,
  nothing has to be moved over, and no income rule changes.
- Written journals are stored in `journals` and `journal_lines`. Once posted,
  the code never changes them and database triggers refuse to.
- Closing a month stores its figures (`ledger_closes`). From then on those are
  the figures. If the records behind them change, `heldBack` adds an entry
  that keeps the month as it was closed, and the difference waits to be
  brought into an open month with one journal.
- Every report, export and page reads one function, `Hotel.books`.

## 4. The phases

| Phase | Scope | State |
|---|---|---|
| 0 | Audit and design | This document |
| 1 | Accounts (125+ ready-made, own accounts, switch off) and posting | Built, T164. Accounts have kinds, not parent accounts. No import of a whole chart |
| 2 | Opening balances, written journals, general ledger | Built, T164. No journals that repeat by themselves |
| 3 | Trial balance, profit and loss, balance sheet, cash flow, equity | Built, T164. No filter by department |
| 4 | Bank statements and matching | Next. Import with column mapping, suggested matches, person confirms |
| 5 | Companies on credit, invoices due, ageing | After 4. Builds on `invoices.go` and `owed.go` |
| 6 | Suppliers, purchase orders, bills, ageing | After 4 |
| 7 | Weighted average stock value, cost of sales | After 6. **Changes when a cost counts: needs the owner and an accountant** |
| 8 | Safe, denominations, petty cash vouchers | After 4 |
| 9 | Equipment register, depreciation by itself | Can be built any time |
| 10 | Payroll journal, tax reports | **Rates must come from an accountant, never from us** |
| 11 | Profit by department, GOPPAR, TRevPAR | After 7 |
| 12 | Budgets and forecasts | After 11 |
| 13 | Unusual activity alerts | After 6 |
| 14 | Money section in the owner dashboard | Can be built any time |
| 15 | Several hotels together | After 14 |
| 16 | Load test on a staging server | Needs a server that isn't ghms.ng |
| 17 | An accountant's review, a pilot hotel | Needs people |

Part of section 25 of the brief, closing and reopening months, came early
because the balance sheet depends on it.

Each phase: its own task, branch, tests that include figures worked out by
hand, and pull request.

## 5. Tests

- A whole month worked out on paper (`TestMonthWorkedOutByHand`): 22 figures.
- Random months with random journals, closed and copied to the VPS
  (`TestStatementsWhateverHappens`): debits equal credits, assets equal debts
  plus owner's money, cash flow meets the balance sheet, each account's page
  ends at the trial balance, closing changes nothing, the copy agrees.
- What must be refused (`TestJournalRules`), also by the database itself.
- `tools/uicheck/accounts.py` does an accountant's first morning in a browser.

## 6. Speed, measured

`HMS_LEDGER_SPEED=1 go test -run TestLedgerSpeed -v ./internal/hotel`: 60
rooms, three years, 100,740 entries in a year. Measured on 30 December 2026
with the **real** driver on a shared GitHub machine, before and after T199,
in the same run. Middle of several runs, in milliseconds. The VPS itself has
not been measured.

| | Before | After | Goal |
|---|---|---|---|
| Post a journal | 10 | 10 | |
| One account, one month | 52 | 52 | |
| Last month's statements | 152 | 137 | 500 |
| This month's statements, earlier months closed | 117 | 104 | 1,000 |
| A whole year's statements | 1,392 | 1,167 | 2,000 |
| This month's statements, nothing closed in three years | 1,858 | 1,147 | 1,000 (missed) |
| Closing screen, 35 months closed | 2,019 | 1,282 | |

What changed: balances no longer read every past order. The database groups
the orders that are alike and each group is worked out once
(`books_totals.go`). `TestSaleTotalsMatchEveryOrder` holds it to the same
kobo as reading each order, by day, account and guest. Lists and the period
on the screen still read every entry. Closing months keeps the screens
quickest.

Not tested: 1 million entries, 200 or 1,000 hotels at once, booking while
reports run.

## 7. For an accountant to confirm

1. Room income counts night by night, not when money comes in.
2. Money kept from a cancelled booking counts on the arrival day.
3. Buying food and drinks is a running cost until stock is valued. A hotel can
   file that account under cost of sales.
4. Card and online money waiting for the bank counts as money in the cash flow.
5. Which expenses hold VAT that can be claimed back. The system claims none.

No score is given here. The brief asks for 9.8 out of 10 only after a
qualified accountant and a pilot hotel have checked the figures.
