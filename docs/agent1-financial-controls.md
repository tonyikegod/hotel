# Financial controls • Agent 1 • 31 December 2026

Baseline 73fe327355b9f579bb089bcdc82a52f0f2ff12a1. The sole open PR at intake was #75. Keep it separate. Its 52 files include obsolete presentation work, an occupied platform migration number and merchant changes requiring an owner decision. See docs/agent2-release-evidence.md section 4. Preserve T192 recovery, T198 shift ownership, T200 bank allocations and T201 refund ceilings.

## Ownership

Read performance and safeguards in internal/hotel for MoneyOwed, offers, ReadBankFile and ledger aggregation. Tests live next to those functions. No changes to public pages, hotel rates, routing, access roles, shared schemas or the replication whitelist. No automatic matches, provider calls, new background jobs or second financial writer.

Accounts bank routes are registered in internal/staffapi/bank.go. Read, import and match require PermLedgerWrite. Agree and undo require PermLedgerPost. The hotel retains bank_statements, bank_lines and bank_matches. Invoices are managed under PermInvoiceManage. Existing approved journals, journal_lines, bookings, folio_lines, orders, order_payments, expenses and shift counts feed the books. See docs/accounting-contract-v1.md for the read-only preflight interface. An accepted preview is never authority to post.

## Gates

Compare against the original rules before merge. No migration. Revert the change to restore the former read paths. Real bank formats, reviewed financial policy, signed releases, pilot, physical devices and staging performance remain outstanding. No live provider or deployment authorization inferred. A main merge may trigger the existing automatic update.
## Audit and handoff

| Source and business date | Current effect and control | Status |
|---|---|---|
| Booking ID and night, including room moves | Debit guest control and credit the room type on that segment. Last night takes the remainder. Holds earn nothing. | Existing. See TestMonthWorkedOutByHand and booking_rooms |
| Cancellation or no-show with retained fee | Guest control against cancellation income on planned arrival. No second room sale. | Existing. Accountant to confirm timing |
| Folio charge, discount, cancelled POS charge | Guest against other income, discount or bar void on local entry day. Tax follows the stay rule and accumulated rounding. | Existing. Discount and tax policy review pending |
| Nonvoid payment or refund, folio line ID | Money or clearing against guest control on local receipt day. Refund reverses signs. T201 limits refunds and payment voids. Original shift remains linked under T198. | Existing. Provider pilot pending |
| Closed order ID, local closing day | Split payments, charged guest amount, missing payment clearing and discounts against outlet sales and included tax. Voids excluded. | Existing. TestSaleTotalsMatchEveryOrder |
| Expense ID and expense date | Expense against payment method. No second inventory posting for purchase or recipe consumption. | Existing. Perpetual change blocked on policy |
| Shift ID and count day | Only the difference reaches cash over/short. Opening float and transfers are not income. | Existing. Safe and petty cash workflows partial |
| Posted journal ID and accounting date | Approved lines, opening position or linked compensating reversal. A settlement preflight only validates. Confirmation of existing money adds no entry. | Existing. Durable proposal idempotency, attachments, versions, cost centres and recurring drafts partial |
| Closed period ID, boundary and affected business day | Preserve snapshots. Held changes appear only through explicit correction. Reopen the latest with a reason. | Existing. New 35-close regression includes leap day |
| Bank line, source kind and ID | Allocation only. Review by a second authorized user. No journal generated. | Existing. Real anonymized formats and audit sign-off blocked |

Journal proposal contract remains AccountingEventV1 → ProjectAccountingV1. Bind the property from the authenticated session, never from the imported data. Pin mapping, civil date, opaque source ID, revision and exact signed kobo. Approved changes and reversals must use the original journal workflow. The preflight does not reserve an ID. Agent 2 must wait for transactional uniqueness, stored payload equality, dimension mapping, permissions, independent authorization and replication before using it to write. Do not use a display number as identity.

## Operator and threat checks

- T200 accepts a UTF-8 CSV, at most 2 MiB and 5,000 rows. Use one Date and either Amount or Debit and Credit. Quote amounts containing commas. Keep every running balance, or use an export without that column. If the displayed opening differs from the bank, stop and inspect the file. Do not edit a total just to make it pass. Suggestions require human review even with a matching slip. Reject overlap, wrong account, double allocation and stale evidence. Comma, tab and semicolon are tested separately. Raw-file digest is unchanged. Reviewed templates and normalized cross-format identity remain open.
- MoneyOwed is still the operational 30-day list. ReviewReceivables is a separate internal read of the canonical guest control as of an inclusive hotel-local day. It accepts only explicitly supplied, property-bound unpaid items for that day. Ageing shows current, 1–30, 31–60, 61–90 and over 90 days. Disputed balances are separate. Unknown due dates are unclassified. Advances stay separate and unassigned control is signed. No inference from a printed invoice, no credit limit, collections or write-off. An authorized terms source, historical dispute versions, approval, statement export and customer allocation persistence remain open.
- No new HTTP routes, migrations, copied secrets, background tasks or UI. The hotel PC remains authoritative. No new cloud write path. Existing edge replication and restore remain in place. No UI screenshots for a backend change. Operator rollback restores the previous executable with the same schema. Previously stored statements are not rewritten. For an actual recovery, restore a verified WAL-consistent backup to an isolated instance and compare closed trial balances, invoice snapshots and bank allocations before cutover.
- Accountant and hotel owner must verify revenue timing, void and reversal evidence, settlement fees, clearing as cash, VAT treatment, recoverability, supplier control, opening figures, close/reopen and ageing terms. Hotel operator must pilot real bank exports and verify scope, audit and restore. Infrastructure owner must approve concurrent booking, 2 GB load and soak testing. #234 is independent merchant staging work. No routing decisions here.

## Reproduction and measurements

Run python3 tools/finance/owed_sql.py from the repository root. Local x86_64, Python 3.12.16, SQLite 3.55.0, temporary file, synthetic tables, deterministic cycle with 10 lines per booking, 900 eligible stays. Alternating baseline and candidate, 100 warm samples each, nearest-rank milliseconds. All output rows compared including charges, discounts, payments, refunds and bar totals. SQLite uses bookings_status and bookings_check_out for disjoint IDs, then primary keys and a booking index for folio lines. Two queries in one read transaction replace a list plus three reads per eligible stay. Peak process RSS 15,232 KiB. These are query-level measurements only. Hardware quota and physical disk model unavailable.

| Folio lines | Baseline p50 / p95 / p99 | Candidate p50 / p95 / p99 |
|---|---|---|
| 10,000 | 21.06 / 32.07 / 46.25 | 12.60 / 18.99 / 22.55 |
| 100,000 | 17.96 / 31.54 / 36.09 | 10.05 / 19.69 / 26.68 |
| 1,000,000 | 34.67 / 62.88 / 73.59 | 11.34 / 19.58 / 41.44 |

Run go test -race -count=1 ./internal/hotel and go test -bench BenchmarkBankReview -benchmem ./internal/hotel. For the existing full speed fixture run HMS_LEDGER_SPEED=1 go test -v -run '^TestLedgerSpeed$' ./internal/hotel. New tests cover ambiguous CSV, running balances, original offer parity, live folio parity, cancellation, ageing boundaries, wrong property, duplicate evidence, overflow, historical cutoff, advances and 35 closes. See PR checks for executed results. End-to-end performance, signed deployment, independent sign-off, backup drill and provider validation cannot be inferred from these tests.

The isolated [financial comparison run](https://github.com/tonyikegod/hotel/actions/runs/52907650112) uses the same Go fixture for 73fe327 and 23de7ec on a single shared runner. The workflow and synthetic timing harness live on measurement branch ci/financial-read-comparison-236 only. The 23de7ec setup uses the earlier grouped OR query for MoneyOwed. The final SQL script tests the additional index change. See the run log for measured tails, memory and any timeouts. Neither run is a contracted server tier or real pilot.
