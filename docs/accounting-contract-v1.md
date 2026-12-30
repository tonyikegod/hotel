# Accounting v1 · review draft

This is a preflight contract for hotel modules. No extra posting route, approval, rate or provider connection is enabled. Only the authoritative hotel can write. Bind the Hotel and property to the same authenticated staff session, recheck permissions and resolve every reference against that hotel. Never accept the binding from an event. Platform administration does not confer access.

## Sources in Hotel.worked

All values below are signed NGN kobo. Debits are positive. Dates are hotel civil days, from inclusive to exclusive. Keep UTC source timestamps. Never use the daily display number as a persistent ID.

| Producer and identity within hotel | Recognition and controls |
|---|---|
| stayEntries, booking and night | Dr guests, Cr room income, charges and tax. Discounts reduce income. Cancellation fees use kept on check-in date. Free nights earn no room charge. Compare to bills. Preserve one booking for dated moves. |
| guestMoney, folio line ID | On receipt Dr cash, transfer or clearing, Cr guests. Advances remain guest credits. Refunds invert the pair. Voids leave the operational record. Verify against receipts. |
| saleEntries, order ID | Paid orders debit payment methods, room orders debit guest control. Credit sales and tax net of reductions. Check against outlet totals and room charges. |
| expenseEntries, expense ID | Dr category, Cr method on expense date. No supplier liability or stock costing implied. |
| shiftEntries, shift ID | Count difference only against cashdiff at close. A float is not a sale. Compare counted to expected. |
| postedEntries, journal ID | Approved lines on journal date. Opening via existing opening journal only. ReverseJournal links a compensating journal with a reason. |
| Inventory valuation, corporate allocations, payroll and assets | No automatic projection approved. B owns enterprise detail. Reconcile control totals before enabling writes. |

Operational profit follows bills and expenses. Statements include written journals. Cash flow includes clearing by existing policy. Use the individual bank ledger to verify a payout.

## Integration

AccountingEventV1 carries an opaque property/domain/ID/revision, source and posting days, mapping v1, NGN, optional opaque references and signed lines. ProjectAccountingV1 validates a candidate against the current chart and month. It returns an unsaved Journal. It does not authenticate, verify source evidence, reserve an ID or permit posting. SettlementV1 accepts only evidenced positive payouts. Example and reversal are executable in TestAccountingV1Settlement.

Before activation require a unique (property, domain, ID, revision, operation) and immutable payload comparison. Replay returns the same result, conflicting reuse fails. Revalidate policy, line mapping, references and month inside Hotel.write, store source link, checker distinct from maker, approval time, reason, audit and logChange atomically. Never call SaveJournal on retries without that link. A confirmation of an existing payment makes no entry. No second journal for operational events. Reversals use the original posted identity in an open month. Unknown evidence stays pending.

Read via Hotel.Statements (From, To, Upto, State, Trial, Balanced) or Hotel.Ledger (account, full opening and closing, Rows.Page/Size/Total). Scope to the caller's hotel. Propagate errors. Current APIs have no durable report revision, sync freshness or stable cursor. Display these as unknown on copies. A closed month uses ledger_closes and heldBack. Bring late changes forward explicitly. Keep prior snapshots on authorized reopening. No change to close policy.

A owns the preflight, books.numbered check and bank view. B needs to confirm mappings and fixtures before writers. Reserve append-only migrations and coordinate replica order, routes and permissions separately. No schema reserved here.
