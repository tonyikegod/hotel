# Agent A · T164 follow-up · draft review

Base d5e559cf422499a41f92d4891c428f5e5986bdc5 includes #199. Preserve #198 and the payment policy branch. No booking, rate, provider, migration or release changes. Ownership and outstanding controls are in accounting-contract-v1.md.

Go 1.24.6 linux/amd64, modernc SQLite 1.38.2. Run from repository root.

- 06 · TestNumberedRejectsOverflow reproduced three false balances on the old numbered function. Both sides now checked before numbering. This does not certify upstream calculations or period-wide sums.
- 07, 20, 24, 27 (partial) · TestAccountingV1Settlement rejects mismatched property and currency. A November advance debits POS 10,000,000 and credits guest control. December payout debits bank 9,850,000 and payment charges 150,000 and credits POS 10,000,000. Zero extra income. Reversal restores clearing, zero bank and fee. No provider involved.
- 01, 51, 53 (existing coverage) · TestMonthWorkedOutByHand and TestClosedMonthStaysAsItWas. Rerun with go test ./internal/hotel -run 'TestAccountingV1|TestNumbered|TestMonthWorkedOutByHand|TestClosedMonth'. Local pass. FuzzSettlementV1 supplies boundary seeds.
- 41–42 remain open. shiftPayments uses inclusive second timestamps for both sources. A later receipt can enter a closed detail list. Agree on immutable membership with the cashier owner and reserve replication schema before changing it. Do not infer historical membership.
- The other scenarios through 65 have no acceptance claim here. Pending B compatibility review, independent accounting review, migration allocation, idempotent domain writes, concurrency, AR, cash controls, offline/restore, performance, full CI and pilot. The 60-room speed run is exploratory under shared load. No production latency claim.

Review only. Roll back by reverting the code on a review branch. No data conversion. Investigate any rejected legacy entries instead of bypassing the guard. Do not merge or deploy without review.
