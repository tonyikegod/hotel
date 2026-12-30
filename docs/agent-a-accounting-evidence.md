# Agent A · T164 follow-up · draft review

Base d5e559cf422499a41f92d4891c428f5e5986bdc5 includes #199. Preserve #198 and the payment policy branch. No booking, rate, provider, migration or release changes. Ownership and outstanding controls are in accounting-contract-v1.md.

Go 1.24.6 linux/amd64, modernc SQLite 1.38.2. Run from repository root.

- 06 · TestNumberedRejectsOverflow reproduced three false balances on the old numbered function. Both sides now checked before numbering. This does not certify upstream calculations or period-wide sums.
- 07, 20, 24, 27 (partial) · TestAccountingV1Settlement rejects mismatched property and currency. A November advance debits POS 10,000,000 and credits guest control. December payout debits bank 9,850,000 and payment charges 150,000 and credits POS 10,000,000. Zero extra income. Reversal restores clearing, zero bank and fee. No provider involved.
- 01, 51, 53 (existing coverage) · TestMonthWorkedOutByHand and TestClosedMonthStaysAsItWas. Rerun with go test ./internal/hotel -run 'TestAccountingV1|TestNumbered|TestMonthWorkedOutByHand|TestClosedMonth'. Local pass. FuzzSettlementV1 supplies boundary seeds.
- 41–42 remain open. shiftPayments uses inclusive second timestamps for both sources. A later receipt can enter a closed detail list. Agree on immutable membership with the cashier owner and reserve replication schema before changing it. Do not infer historical membership.
- The other scenarios through 65 have no acceptance claim here. Pending B compatibility review, independent accounting review, migration allocation, idempotent domain writes, concurrency, AR, cash controls, offline/restore, performance, full CI and pilot. The 60-room speed run is exploratory under shared load. No production latency claim.

Review only. Roll back by reverting the code on a review branch. No data conversion. Investigate any rejected legacy entries instead of bypassing the guard. Do not merge or deploy without review.

## A2 · read-only bank check on top of #201

Ownership limited to Accounts lazy assets, documentation and UI tests. No new endpoint or storage. Revert this change to remove the check. The browser never submits a statement. The preview uses the active transfer account only and requires ledger.write in the report UI. Date validation follows the selected period. The file cannot prove property, currency, origin or completeness. A review of the source statement remains necessary.

- 02, 04–06, 08–10 and 63 (preview only) · node --test tools/uicheck/bank-preview.test.cjs passed four groups including 100,000 synthetic rows and rejection of 100,001. Not a committed import benchmark.
- Run python3 tools/uicheck/accounts.py --hms ./hms --width 390 and again at 1280. Local Chrome Headless Shell 151 via Playwright, synthetic offline edge, 17 checks passed at each width before a final result-label wording edit. No console or layout failures. No real device claim. go test ./internal/staffapi passed and CGO_ENABLED=0 go build ./cmd/hms succeeded.
- Baseline HMS_LEDGER_SPEED=1 go test -run '^TestLedgerSpeed$' -v ./internal/hotel on a shared runner, 60 rooms, 100,740 entries/year. Observed medians in ms were 19,211 unclosed month, 616 current month after 35 closes, 4,637 year and 200 cash page. Concurrent compilation affected timing. These are neither p95 nor a candidate comparison. Targets unproved. Local race suite reported cmd/icons generated-image mismatches under Go 1.24.6. CI uses Go 1.27. No generated icons changed.
