# T164 • Agent B • Period reporting and review

Draft B6–8 on d5e559cf422499a41f92d4891c428f5e5986bdc5. Independent of the files in #204. No changes to #201, #198, #199, shared areas, migrations, permissions or production reports. These are isolated calculations on synthetic inputs. No new reporting source, accounting entry, approved policy or activation.

## Ownership and acceptance

- internal/financeops/report/metrics.go Measure only accepts matching property, local date interval [From, To), zone and policy. Use approved net room revenue divided by sold room nights for ADR and by available nights for RevPAR. Occupancy divides sold by available. TRevPAR uses total eligible operating revenue. GOP subtracts approved operating expenses. GOPPAR divides GOP by available nights. Nil means unavailable. Revenue and expense classification, room moves, complimentary nights, out-of-service exclusions and refunds require a reviewed snapshot. Do not calculate from mutable room assignments. TestSameScope checks missing denominators, signed results, mismatches and overflow.
- cash.go Forecast treats each scheduled instalment as one stable source. Confirmed and estimated movements are separate known subtotals. A missing feed or opening invalidates all projected closes. An unknown amount invalidates its date and subsequent closes. No actuals or automatic actions. TestProjectedCash covers sorting, retry, conflicts and unknown flows.
- review.go Evaluate and Finding.Review handle explicitly configured thresholds, evidence keys, dismiss, confirm and reopen. TestReview covers a legitimate stock adjustment and replay. The composite key is a deduplication input. The future authorized transaction must enforce uniqueness and version checks. No accusations or notifications.
- report_test.go SHA-256 524070ff527c80b092802a9016b794464eee52d7ff576fabcd586d53a291e483. Run go test -race ./internal/financeops/report and go test -bench=Pipeline -benchmem ./internal/financeops/report. The benchmark exercises 50,000 metric sets per iteration. No performance result claimed.

## Gates

Await final CI, accountant-approved definitions, authenticated property and source binding, a stable report revision from A, bounded feed extraction and drilldown, real budget approvals, durable audit, independent reconciliation, false-positive measurement, mixed workload tests, signed releases, 24-hour 2 GB staging and hotel pilot. No shared code edits until coordinated. Revert this branch's commit to remove the package without touching hotel records.
