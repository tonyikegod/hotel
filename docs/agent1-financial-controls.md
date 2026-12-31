# Financial controls • Agent 1 • 31 December 2026

Baseline 73fe327355b9f579bb089bcdc82a52f0f2ff12a1. The sole open PR at intake was #75. Keep it separate. Its 52 files include obsolete presentation work, an occupied platform migration number and merchant changes requiring an owner decision. See docs/agent2-release-evidence.md section 4. Preserve T192 recovery, T198 shift ownership, T200 bank allocations and T201 refund ceilings.

## Ownership

Read performance and safeguards in internal/hotel for MoneyOwed, offers, ReadBankFile and ledger aggregation. Tests live next to those functions. No changes to public pages, hotel rates, routing, access roles, shared schemas or the replication whitelist. No automatic matches, provider calls, new background jobs or second financial writer.

Accounts bank routes are registered in internal/staffapi/bank.go. Read, import and match require PermLedgerWrite. Agree and undo require PermLedgerPost. The hotel retains bank_statements, bank_lines and bank_matches. Invoices are managed under PermInvoiceManage. Existing approved journals, journal_lines, bookings, folio_lines, orders, order_payments, expenses and shift counts feed the books. See docs/accounting-contract-v1.md for the read-only preflight interface. An accepted preview is never authority to post.

## Gates

Compare against the original rules before merge. No migration. Revert the change to restore the former read paths. Real bank formats, reviewed financial policy, signed releases, pilot, physical devices and staging performance remain outstanding. No live provider or deployment authorization inferred.