# T164 · Procurement and owner review

Agent 2, 31 December 2026. Base 73fe327355b9f579bb089bcdc82a52f0f2ff12a1.
Checked merged #181, #204, #207, #229 and #232, the accounting roadmap,
contract v1, Agent A and B evidence and release notes. Only #75 was open
at claim. Its payment design is separate and remains untouched.

## Scope and controls

Own only isolated calculations in internal/financeops, a local review tool,
tests and this evidence. No production schema, permission, route or
replication change. Current GET /api/v1/accounts/summary and /journal under
the same prefix require report view. GET /api/v1/stock, GET /api/v1/stock/{id}/moves
and POST /api/v1/stock/{id}/move require stock management. stock_items has
an entered cost and REAL on_hand. stock_moves stores quantity and balance,
not immutable unit costs. Current POS recipe consumption and purchase
expenses stay authoritative. Never derive historical cost from today's price.

Reuse ReviewOrder, Open/Shadow.Apply, PeriodCharge, PayrollControl, Variance,
and report helpers. Existing tests include TestOrderHistory, TestWeightedAverage,
TestConservation and TestAnalyticalControls. No calls to SaveJournal. Hotel.books
is canonical. ProjectAccountingV1 preflight does not authorize AP or stock
posting. Before integration Agent 1 and the accountant must agree account
and department mappings, reversal identities, freshness, policy versions
and cutoff. Test replay, concurrent duplicate sources, failed allocations,
foreign scopes, dates, arithmetic boundaries and cancellation with fixtures.

## Run an offline review

From the repository root, in a private working directory or with a private
output path, run the following. Use a new filename to preserve prior evidence.

```sh
go run ./tools/financereview < tools/financereview/example.json > practice.html
go test -count=1 -race ./internal/financeops/... ./tools/financereview
go test -v -run TestStockMovementPagePlan ./internal/financeops
go test -run '^$' -bench 'BenchmarkCostWindows|BenchmarkShadow' -benchmem -benchtime=1x -cpu=2 ./internal/financeops
```

Open the local HTML. Look for ₦201,250 outstanding, ₦1,250 discrepancy,
an unbilled quantity, stock difference ₦0 and missing asset comparison.
Expand the bills and stores by keyboard. Review the evidence before acting.
The fixture intentionally disagrees. No automatic fix, posting or transfer.
Use only synthetic, deidentified examples. Edit a copy of the JSON and
retain a new revision. Do not host or email reports with private data.

### What is implemented

* ReviewPurchases replays one ordered event set per hotel. Supply distinct
  opaque actor IDs, receipt and document IDs and independently verified
  payment references. Request identity is one PO line. Service acceptance
  uses a service event. Returns here cover unbilled receipts only.
  ReviewOrder checks remaining accepted quantity and price before explicit
  invoice-level freight, tax and discount. Approval is separate. No tolerance
  or recoverability assumed. Due date is explicit even when terms are present.
  Deposit balances are separate. A dispute stays in AP aging. Reverse links
  to a prior credit, debit or payment in this window. Never infer a transfer.
  Tax shown is gross accepted invoice tax before notes, not a filing.
* ReviewCost consumes exact integer units, one property, policy, item and
  unit per replay. Use BaseUnits for exact conversions. Receipts need known
  costs. Transfers carry weighted cost. Split returns restore the original
  issue using cumulative half-up shares, including the final residual.
  Reason and checker required for waste, gains, losses and returns.
  Cost comparison = consumption net of returns + waste + count losses
  less purchases already expensed. Keep both bases separate. Quantity and
  kobo reconcile independently. AuditQuantities compares legacy decimal
  quantities and flags inbound cost evidence. Prior rounding is irreversible.
* ReviewAsset uses explicit full-month periods, month-end charges before
  impairment/disposal, prospective remaining life and separate transfers.
  A mid-month start convention is never guessed. DraftPayroll validates
  aggregate department totals and previews equal opposite dimensions for a
  reversal. No employee details or executable posting instructions.
  ReviewBudget keeps a later unapproved edit out of actual variance.
  CostRatios keeps missing denominators unknown. Existing report.Measure,
  Forecast, Evaluate and Finding.Review remain available for hosts.
* ReadControls uses one Hotel.Statements transaction for the authorized hotel.
  Inclusive review end becomes the next exclusive day. AP credit sign is
  inverted. Missing trial rows remain unknown. A single fixed-asset key is
  useful only if it represents the same perimeter. Never compare net carrying
  value to a gross account without allowing for accumulated depreciation.
  TestStatementControls posts only into a disposable test database, reopens
  it and reconciles AP to the actual chart. The offline tool itself never
  opens a hotel file. Its control inputs are synthetic.
* TestProcurementReplay and TestProcurementBoundaries cover retries across
  concurrent readers, normalized duplicate references across orders, service
  signoff, overdelivery, partial receipts and returns, reviews, disputes,
  notes, reversal, cutoff, wrong property and cancellation. A regression
  first accepted tax on a receipt. validShape now rejects it.
  TestReturnOriginalCost, TestLegacyDryRun, TestAssetTimeline,
  TestManagementControls and TestReview exercise arithmetic boundaries,
  missing values, closed dates, control mismatches, output escaping and
  bounded input. The tool caps input at 1 MiB, 300 purchase events and
  30 detail rows per section, rejecting overflow. No external assets or JS.
  Chromium 138 at 320, 390, 768 and 1280 CSS pixels with 100% and 200%
  root font size showed no horizontal overflow, console errors or network
  requests. Tab and Enter opened the invoice details. Example HTML 5,374 B.

### Measurements and limits

Shared linux/amd64 AMD EPYC 9V74, about 9.7 GiB visible, virtual 20 GiB
disk, Go 1.24.6 with two Go processors. SQLite 3.50.3 via modernc v1.38.2.
TestStockMovementPagePlan uses the actual migration and confirms SEARCH
stock_moves USING INDEX stock_moves_item (stock_item_id=? AND id>?) on a
bounded ascending page. No item/date index added. Calculations issue no SQL.

Deterministic receipt IDs from zero, 3 units costing 900 kobo each movement,
1,000 movements per window. Before and after preallocating event history
on the identical fixture. Single run, microseconds per window.

| Rows | Before p50 / p95 / p99 | After p50 / p95 / p99 | After total | Total bytes allocated before → after |
|---|---|---|---|---|
| 10k | 2650 / 7517 / 7517 | 2308 / 4105 / 4105 | 24 ms | 10,967,120 → 5,515,168 |
| 100k | 1807 / 5148 / 9536 | 700 / 3438 / 8093 | 131 ms | 107,540,752 → 53,021,232 |
| 1m | 1524 / 5851 / 9099 | 794 / 4384 / 7632 | 1465 ms | 1,075,675,376 → 530,485,552 |

These are CPU replay samples. Total includes ID generation. Allocated bytes
are cumulative, not peak resident memory. The 10k tail has only ten samples.
No comparison against an equivalent feature on main was possible.
BenchmarkShadow on base logic retains the entire source map and uses different
inputs. Do not compare its throughput to a window or deploy either in POS.

### Gate before activation

* Treat input as untrusted evidence. Actor labels cannot authenticate anyone.
  All event IDs must already be durable, immutable and unique per property.
  Duplicate evidence under a new identifier may evade replay checks.
  The offline tool is for trusted fixture authors, with no public endpoint.
  It cannot verify provenance, permission, UTC freshness or receipt-to-stock
  linkage across files. A control must cover the entire reviewed perimeter.
  AP has no brought-forward open bills in this version. Never reconcile an
  incomplete period as a complete balance. No claim of persistent audit,
  inter-process locking or authoritative settlement.
* Agent 1 and accounting owner must approve event and department mappings,
  permissions, capitalization, tax, tolerances, asset rules, valuation,
  count and return policies. Require signed openings, a physical count and
  accountant review of a parallel period before replacing purchase expensing.
  Need durable supplier master, approvals, multi-line allocations, GRNI,
  post-billing returns, deposit application, corrective notes, prior-period
  and asset history checkpoints, payroll reversal links and statutory review.
* Hotel and platform owners must implement scoped authorization and immutable
  audit plus logChange in one transaction, idempotency across windows, fresh
  role-gated report pages, full account groups, policy-aware alerts, budgets,
  payroll and export permissions. No portfolio aggregation. No new route or
  global backlog status. Concurrent #236 owns bank/ledger reads. #234 and
  #75 are outside this work. Coordinate shared README and backlog separately.
* Release owner must test upgrade, crash recovery, offline replay, cloud-copy
  parity and restored backups before any durable schema. Benchmark mixed
  POS, edge and bookings under 2 GiB, 200 active hotels and 1,000/5,000
  stress cohorts on authorized staging. Physical device and accounting
  pilots are outstanding. No live load or provider test performed.
* Rollback by reverting this isolated PR. No migrations, database writes
  from the tool, changes to historical amounts or production settings.
  Preserve source records and backups. For a future cutover, verify a
  WAL-consistent restore, replay parent-first, reconcile to the signed
  checkpoint and refuse activation on any unexplained difference.
