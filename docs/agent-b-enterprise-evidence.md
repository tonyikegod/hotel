# T164 • Agent B • Enterprise accounting review

Base d5e559cf422499a41f92d4891c428f5e5986bdc5, 30 December 2026. Review branch. Merge authorized by owner. No activation.
PR 199 is included. Preserve dated moves in 198 and payment work in 75.
Reviewed the accounting roadmap and agent 1 and 2 completion notes.
The roadmap's early missing list predates the existing Statements and Closing screens.

## Boundaries and integration review

PR 201 merged with AccountingEventV1 and ProjectAccountingV1 preflight. No enterprise mapping has been approved. Its settlement fixture is for evidenced payouts. A supplier invoice is a different event. Treat confirmations of existing expenses and payments as evidence only. Never call SaveJournal from this package.

Before integration, agree the control accounts, posting and reversal evidence with A. Bind property to the authenticated Hotel, check staff permission and maker/checker, compare immutable inputs on property/domain/source/revision/operation replay and check the open month inside Hotel.write. Store source, authorization, audit and logChange atomically. Use signed NGN kobo and hotel civil dates with exclusive upper bound for reports. ReviewOrder uses an inclusive as-of day. Require source and policy revisions, a stable cursor and copy freshness for durable reports. Test the approved adapter and its fixtures on both sides. No migration number reserved.

Hotel.Books derives profit from the journal. Existing expense payments already affect it. Hotel.moveStock updates quantities, using round3 and REAL quantities. POS recipes and sale depletion remain authoritative. A typed item cost cannot establish the value of historical receipts. Keep purchase expensing until approved opening quantities, values, policy version, cutoff, closed history and sample control totals reconcile. No historical re-import.

## Changes and evidence

| Area | Branch implementation | Outstanding |
|---|---|---|
| B2 | internal/financeops/payables.go ReviewOrder and TestOrderHistory. One scoped line, partial receipts, rejected units, invoice price and quantity, retry checks, split applications, credits and days overdue | Supplier directory, permissions, cross-order uniqueness, advances, exceptions, returns, GRNI, atomic concurrent writes and AP control |
| B3 | stock.go Open, BaseUnits and Shadow.Apply. One replay per item, unit, property and policy. Caller supplies validated opening and event order. Half-up is a fixture convention. TestWeightedAverage and TestConservation use seed 164 and 100,000 steps | Durable source and policy binding, unknown openings, reviewed zero cost, recipe history, corrections, returns, count approval, offline replay, 90-day oracle and ledger tie. Replay memory grows with source count. Never attach to a live stream |
| B4–7 | analysis.go PeriodCharge, PayrollControl.Check, AllocationShares and Variance with TestAnalyticalControls. Full-period straight line, aggregate control, cumulative half-up by department ID and signed variance | Asset register, disposal, alternate methods, confidential imports, approvals, tax policy, room-night definitions, budgets and forecast persistence |
| B8 | Duplicate and conflicting references rejected for review | Evidence log, rule revisions, review history and false-positive study |
| B9 | internal/staffapi/web/accounts.js loadAccounts, acFetch, acRead, acFit and acMoney with accounts.html and accounts.css. Existing endpoints and tabs. Combine and TestIncompleteGroup cover pre-elimination arithmetic using caller-authorized IDs | Revision-consistent reads, real access checks, new domain screens, eliminations, export review, phone and tablet validation |

The two overview reads can straddle a server write. Request sequencing prevents an older date selection from taking over. Device load time conveys no sync guarantee. The shared shell, first-load assets, routes, permissions, books.go, storage, replication, BACKLOG and payments are unchanged. Coordinate any future shared changes first.

## Reproduce and decide

- Run node --test scripts/accounts-overview.test.cjs. Seven local tests passed for out-of-order requests, retry and kobo readouts. Gzip level 9 of the deferred CSS, JS and HTML measured 5,430, 9,596 and 9,361 bytes. Verify the separate staff cap in CI.
- Local browser binary missing and cloud preview connection refused. Check 320, 360, 390, 768, 1024 and 1366 px with large negative and positive figures, an empty month, failed refresh, arrow keys, discrepancy drilldown, keyboard focus and screen reader. Validate on physical devices.
- Initial CI 52757239500 stopped at formatting. Corrected in f198a3c, which passed gofmt and vet. Check final PR jobs separately. Run go test -count=1 -race -timeout 30m ./... and go test -bench=. -benchtime=1x -benchmem ./internal/financeops on isolated staging. BenchmarkShadow covers 100k and 1M receipts. BenchmarkFullMonth covers 10k assets. No throughput claim.
- Fixture SHA-256 for shadow_test.go is 26039ec65701b8d2934c6a96dc86359e3b81ea2728c861d24ad219b8dcf2092c. For analysis_test.go it is a8bf78b8528e6dff385b244452219551662fbf743d243624670c6d985096a166.
- Require full CI, independent accounting review, versioned opening approvals, old/new edge replay and restore, mixed booking/POS benchmarks, real 24-hour 2 GB soak, signed builds and consenting pilot. No tax rates or commercial changes. Remaining B11 cases are open unless covered by named tests.
- Rollback this draft by reverting its commits. No data conversion. Future stateful rollout needs a WAL-consistent backup, tested isolated restore and reconciliation of every subsequent source before cutover.

## Concurrent review with PR 205

Both drafts edit the three deferred Accounts files. The first local three-way merge exposed a CSS end-of-file conflict. Moving the overview rules before the existing 640px media query resolved it without copying the bank styles. The three files then merged cleanly against the reviewed #205 snapshot. The combined working copy passed all seven tests from scripts/accounts-overview.test.cjs and tools/uicheck/bank-preview.test.cjs. The three overview tests failed on the original base. Recheck after either head changes. Run tools/uicheck/accounts.py against an isolated demo build in light and dark modes before approval.

## Accounting v1 follow-up

Integrated the #201 base f9d0969. PreviewPurchase in internal/financeops/preflight.go consumes the read-only hotel preflight on a single matched invoice. TestPurchaseAgainstHotel opens a disposable hotel, previews a synthetic NGN 100,000 purchase twice, checks the inventory and AP lines and verifies empty books. It rejects an existing source, cross-property input, unsupported accounts, invalid references and mismatches. No HTTP route or payment writer. An authorized caller must still bind the real hotel and verify document identity, policy mapping, receipt history and existing expense links. No permission to turn on perpetual costing.

The Accounts breakdown reads operating result, profit before tax, income tax and net result directly from Statements. The chart retains Books activity. Reject disjoint date windows and mismatched cutoffs. A common date cannot guarantee a common revision. Reject invalid custom dates and hide stale ledger and daily-entry exports during period changes and failed loads. Seven Node tests cover these paths.
