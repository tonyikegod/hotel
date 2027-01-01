# Finance: what was missing, what is built, what stays off (31 December 2026)

Tasks T225, T226 and T227, on main `4cdd867`. Every test uses made-up hotels.
No accountant has looked at it, no hotel has used it, and no score is claimed.

## The list

| Asked for | State | Where |
|---|---|---|
| One set of books (`Hotel.books`), statements, closing, bank check, companies, suppliers, orders, equipment, budgets | Was there, not rebuilt | `docs/finance-pinnacle-evidence.md` |
| Stock value and cost of what is used, beside today's books | DONE, comparison only | Accounts, Stock value; `stockvalue.go` |
| Posting stock value in the books | OFF. No button, no code posts it | needs questions 11 and 14 to 17 |
| Profit by department, approved sharing rules, what no rule covers shown apart, planned beside actual | DONE | Accounts, Departments; `profit.go` |
| A month's salaries by department, from a file or typed, reversed exactly | DONE. No tax or pension rate is known or checked | Accounts, Salaries; `payroll.go` |
| Goods that came without a bill, at the end of any day | DONE | Accounts, Suppliers, No bill yet; `received.go` |
| Company and supplier statements as PDF and CSV | DONE | the account's page; `party_pdf.go` |
| Equipment losing value for another reason, or moved to another place | PARTIAL. The place can be changed, but the old place isn't kept; a sudden loss of value is a journal by hand | |
| Several hotels in one report | BLOCKED | see below |
| Documents attached to records | BLOCKED | see below |
| Real bank files | BLOCKED: needs files a hotel agreed to share, with names removed | the bank list below |

## Stock value, in five rules

1. It starts from a count somebody signs, with what those goods cost. The
   quantities are the store's own; the costs are typed. Today's price is never
   offered, because it may not be what was paid.
2. A delivery on an order comes in at the order's price, all deliveries of a
   line together to the kobo. Any other delivery needs its cost typed. A cost
   is never changed: it is taken back with a reason and typed again.
3. What leaves takes the average cost of what is there. The last of an item
   takes every kobo that is left. One average for the hotel, so moving goods
   to the bar changes nothing.
4. A cancelled sale comes back at what it left with, in steps that add up.
   Goods sent back leave at the order's price; if the average has moved, the
   difference belongs to what was used.
5. An item with a delivery without a cost, more sold than there was, or
   movements that don't add up to the count is named with the reason and left
   out of every total, until the cost is typed or a new count is signed.

*Beside the books* then shows three figures: goods for the store as the books
count them now, the same if only what was used counted, and the difference in
profit. What one side has and the other hasn't is shown as such. The entry an
accountant would write is shown under it, and is not written.

## From event to ledger: what changed

| What happens | Debit | Credit | Shown to be right by |
|---|---|---|---|
| A month's salaries | Salaries, Employer Pension | Salaries Owed, PAYE, Pension, Housing Fund, Staff Advances | `TestPayrollByHand` |
| The same, reversed | the same accounts, turned round | | the same |
| Salaries paid out | Salaries Owed | Bank | a journal by hand |
| Signed count, cost of a delivery, sorting, sharing rule | none | | `TestStockValueBesideTheBooks` |
| Stock used, wasted, missing | none today | | the same |

Everything else is as in `docs/finance-pinnacle-evidence.md`.

## What was tried

- **By hand:** a drink from its first count to the last bottle; an order in
  two deliveries whose halves don't divide; three bottles worth 100 kobo given
  back one at a time (33, 34, 33); a bar and the rooms sharing diesel; two
  departments' salaries.
- **Against another way of working it out:** three hotels, 120 days each,
  about 550 movements each, checked every day against a second calculation in
  exact fractions that shares no code with the first. No difference.
- **Departments against the books:** five months with random costs, random
  rules, salaries and spreading, over whole months, part months and several
  months at once. The departments always add up to the net profit of the
  statements.
- **At once:** 40 tills selling and cancelling while the value is read; 20
  people typing the cost of one delivery: one is kept.
- **Copies:** the VPS copy, told everything twice, and a restored PC hold the
  same rows and give the same values.
- **Refused:** approving your own count or rule when two people are needed,
  rules for a closed month, shares that aren't 100%, a month's salaries
  twice, more kept back than earned, a salary file with a column of names, a
  day to come. The database refuses changes to signed figures as well.
- **Broken on purpose:** 15 faults were put into the code. The tests first
  missed three; two got a test (`TestGivenBackInSteps`). The third changes
  nothing, because a second line of code guards the same thing.
- **In a browser,** 1280 and 390 pixels wide, with an accessibility check:
  `tools/uicheck/departments.py`, 0 wrong.

Found on the way and put right: a line cancelled from before recipes changed
the store's count without a movement in the stock journal; a very long company
name ran off later pages of its statement.

## Speed

On a shared test machine with the development database driver, not the one
hotels run. 60 rooms, 100,000 entries a year:

| | half of the times under | 95 of 100 under | aim |
|---|---|---|---|
| Profit by department, a month | 37 ms | 45 ms (slowest of 9) | 500 ms |
| A month's statements, older months closed | 198 ms | 239 ms (slowest of 9) | 500 ms |
| Stock value, 100,000 movements since a count | 419 ms | 568 ms | 1 s: met |
| Stock value, 1,000,000 movements since a count | 3.9 s | 4.5 s | 1 s: **not met** |
| Who is late, 100,000 open bills | 345 ms (was 1.4 s) | 485 ms (was 1.7 s) | 100 ms: **not met** |
| Goods without a bill | under 1 ms | under 1 ms | 100 ms |

Both reports that missed their aim were made quicker on 1 January 2027: see
[the newer figures](failure-register-t243.md).

A million movements without one signed count is several years of a busy bar.
Signing a count each month keeps it to that month. 100,000 bills all unpaid is
far more than a hotel has. Nothing was loosened to get these figures. Memory
and the real driver on 1 vCPU still have to be measured on a test server.

## Two things that need the owner first

**Several hotels in one report.** The system doesn't know that two hotels
belong together. It would need: the owner of each hotel agreeing in writing to
join a group and to leave it; who may see the group's report; one currency and
one financial year; the same chart of accounts, or a table between them; what
the hotels owe each other and how it is taken out; and that a hotel whose
month is still open or whose PC is offline is shown as missing, not as
nothing. Until then it stays unbuilt: guessing from a shared email address
would show one hotel's books to another.

**Documents attached to records.** Photos of rooms are stored today, bills are
not. It needs a limit per hotel, how long they are kept, whether they are
copied to the VPS on a slow line, and who may open them: a supplier's bill has
bank details on it.

## Before a real bank file is used

- The hotel agrees in writing that a copy may be used for testing.
- Names, account numbers and descriptions of people are taken out before the
  file leaves the hotel. It never goes into the repository.
- One file from each bank the pilot hotels use, with a month that has a
  charge, a reversal, and two equal amounts on one day.
- Read it in (Accounts, Bank), compare the closing balance with the bank's
  own, and count the lines. A match never writes anything in the books.

## Trying it at a hotel

1. The accountant answers the decisions and signs them
   (`docs/finance-pinnacle-decisions.md`), and two people are switched on.
2. Count the whole store at closing time. Sort the categories. Sign the count
   with costs from bills, not from memory.
3. For one month, order through Suppliers, and type the cost of every other
   delivery the same day. Look at Stock value each week: no item should stay
   unvalued.
4. Count again at the end of the month. Compare what is missing with what the
   manager expected, and the bar's percentage with the owner's own reckoning.
5. Write the salaries of one month from the accountant's own sheet, then
   compare PAYE and pension owed with it.
6. The accountant compares *Beside the books* with their own figures. Only
   when they agree for two months in a row is posting worth building.

## Switching over, and going back

Posting is not built, so there is nothing to switch on. When it is, it needs:
an approved date at the start of an open month; the signed count of that day
as an opening journal; from then on goods bought going to stock instead of
costs; and one switch that turns it off again from the next open month, with
the journals reversed, not deleted. Closed months are never rewritten.

Reverting this merge keeps the new tables, which the older program ignores. A
salary journal is an ordinary journal and stays in the books either way.
