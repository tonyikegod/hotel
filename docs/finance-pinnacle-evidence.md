# Companies, suppliers, orders, equipment and budgets: what is shown (31 December 2026)

Tasks T222 and T223, on main `b954b67`. All tests use made-up hotels. No
accountant has looked at it, no real hotel has used it, and no score is
claimed.

## How it fits the books that were there

There is still one journal, worked out from the hotel's own records
(`Hotel.books`). Company and supplier records are one more kind of record it
reads, so statements, closing, bank matching, QuickBooks and the restore all
have them without a second ledger. Depreciation and equipment sold are
ordinary journals.

| What happens | Debit | Credit | Shown to be right by |
|---|---|---|---|
| Guest's bill charged to a company | Companies owing | That guest's account | `TestCompanyAccountWorkedOutByHand` |
| Company pays, keeping tax back | Bank, tax credit | Companies owing | the same |
| Credit note to a company | Discounts | Companies owing | `TestAccountsAgreeWithTheBooksWhateverHappens` |
| Written off | Bad debts | Companies owing | `TestAgeingEdges` |
| Supplier's bill | What it was for | Suppliers | `TestSupplierBillsCountOnce` |
| Supplier paid, tax kept back | Suppliers | Bank, tax to pay over | the same |
| Supplier's credit | Suppliers | What it was for | the same |
| Owed from before | none: it is in the opening balances | | `TestAgeingEdges` |
| Order, delivery, budget, decision on a shortage | none | | `TestOrderDeliveryAndBill`, `TestShiftDecision` |
| A month's depreciation | Depreciation | Depreciation to date | `TestEquipmentWorkedOutByHand` |
| Equipment sold | Bank, depreciation to date, loss | Cost, gain | the same |

## What was tried

- **By hand:** a company's stay, a supplier's month, a generator from purchase
  to sale; every figure compared to the kobo.
- **At random:** four months of random trading with 60 random company and
  supplier records each. Debits equal credits, assets equal debts and owner's
  money, the reports agree with the books, and each name adds up to its
  account on every seventh day. Closing the month changes nothing. The VPS
  copy and a PC restored from it hold the same rows.
- **At once:** 20 desks charging one company at its limit; 12 deliveries on one
  order.
- **Refused:** over the limit without leave, the same supplier's invoice twice,
  one bill paid twice while the first waits, a writer approving their own work,
  anything dated in a closed month, changing what was approved (the database
  refuses too), numbers too large.
- **Broken on purpose:** six faults put into the code; the tests found five.
  The sixth (the debt not leaving the guest's own account) got a check of its
  own.
- **In a browser,** 1280 and 390 pixels wide: `tools/uicheck/credit.py` and
  `planning.py`, with an accessibility check. They found refusals shown as
  "something went wrong"; `TestEveryRefusalIsShown` now covers every one,
  and put right an older one for rooms with Do not disturb.

## State

| | |
|---|---|
| Built, waits for an accountant and a hotel | company accounts, limits, due dates, ageing, statements; supplier accounts, bills, payments, credits; orders and deliveries; equipment; budgets; decisions on shortages |
| Built after this, see `finance-final-gap-closure.md` | stock value for comparison, profit by department, salaries by department, statements as PDF |
| Kept off | posting stock value in the books, tax rates |
| Not built | several hotels in one report, documents attached to records |
| Needs people | `docs/finance-pinnacle-decisions.md`, real bank files, two weeks at one hotel |

## Trying it at a hotel

1. Have the accountant answer the decisions, and switch on two people.
2. Enter two companies and two suppliers. Use them for two weeks beside the
   hotel's own notebook.
3. Compare: each statement with the company's or supplier's own, "Who is late"
   with the notebook, the balance sheet with the accountant's.
4. Close the month only when all agree.

## Going back

Nobody can charge a company until a limit is set, so a hotel that doesn't use
it sees no change in its figures. Reverting the merge keeps the new tables;
the older program ignores them. If a hotel has already used them, its older
program would show those guests as owing again and leave the supplier records
out of the statements, so undo or settle them first.
