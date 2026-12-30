# Core reliability: what is done, proved and waiting (Agent 2)

**30 December 2026. Base: main a83d5f7.** Work is on `feature/agent2-reliability`, in a draft pull request. Merging to main deploys to ghms.ng, so merging is the owner's decision. Prices, commercial settings, PR #75 and Agent 1's tasks were not touched.

"Proved here" means tests and measurements with made-up data. It is not a real hotel, a real VPS or real money.

## The eleven tasks

| Task | Before | Changed now | Evidence | Status | Still needed |
|---|---|---|---|---|---|
| T01 release | CI tests the pure-Go driver with the race checker and cross-builds; signing and verification exist | Built and started on real Windows and Linux machines | `drill.yml` run 52718824717; `TestInstallAndRollback`, `TestSigningSecretStaysPrivate` | External validation pending | Owner: approve a first tag, and set the signing key |
| T09 pilot | Checklist and `hms doctor` | Nothing | `docs/pilot-checklist.md` | Not started | Owner: a consenting hotel, staff, printer |
| T64, T176 room change | Whole-stay change works; design for a move from a date | Move from a date, on one booking and bill, built as one feature. The desk chooses the price, as today | `internal/hotel/room_moves_test.go`, `tools/uicheck/room_move.py`; [design](change-room-design.md) | Improved, CI pending | Accounting: look at how a changed stay is shown. T09 for a real check |
| T135 kitchen | The boards read the whole order history on every refresh | Look up only what they show; long history tested | `TestKitchenBoardsWithLongHistory`, `TestMeasureKitchen` | Improved, CI pending | – |
| T159 integrity | One-program race tests | Two programs on one database: last room, moves, a hold running out, cash taps, closing a shift. No fault found | `internal/hotel/integrity_test.go` | Improved, CI pending | T09 for a real check |
| T167 capacity | 10 rooms a hotel | 30 rooms a hotel, three runs at 1,000, commit and processor in the report | run 52716921625 | Complete with evidence for these sizes | – |
| T173 24 hours on a real VPS | Not started | Nothing | – | Not started | Owner: a staging VPS and a second machine |
| T174 drills | Not started | A drill anyone can run: hard stop in mid-booking twice, backup, restore, refusals | `tools/drill/drill.py`; run 52718824717 | External validation pending | Owner: a hotel PC and a VPS, a signed upgrade, pulling the plug |
| T177 memory limits | Own v2 group and the top only | Every group above the service, v1 groups, nonsense values, the operator's number kept within 16 to 20,000 | `TestMemoryForFollowsTheLimit` | Improved, CI pending | – |
| T185 room billing | Merged in #191, all new settings off | See below | `internal/cloud/room_billing_test.go` | Improved, CI pending | Owner: the prices, one real Paystack payment |

## Kitchen boards (T135)

Development SQLite driver, average of 20 calls, with finished orders of three dishes each.

| Finished orders | Board | Waiter's board | Served lately |
|---:|---:|---:|---:|
| 20,000 before | 7.2 ms | 22.9 ms | 7.6 ms |
| 100,000 before | 34.3 ms | 118.9 ms | 36.4 ms |
| 100,000 now | 0.03 ms | 0.03 ms | 0.03 ms |

Migration 0041 adds two indexes that hold only unfinished dishes and open orders, and replaces one. The board has no limit on purpose: an old ticket nobody finished must stay visible.

## Subscription billing (T185)

- A payment settles a bill only in naira and with the reference asked about.
- If a webhook can't be recorded, Paystack is asked to send it again.
- A reminder cut off by a crash goes out after 10 minutes, on the next run. Receipts and declined cards are kept until sent, for up to a week. If the SMS company had already taken the message, the owner can get it twice.
- System health compares bills, payments and hotels, and says what doesn't agree.
- The 14-month test now works out the expected money separately, room by room.
- Several runs at once with cards make one bill, one payment and one message per hotel.
- **Known limit:** a hotel PC that is offline is billed on the rooms it last sent. The owner should say if such a bill must wait.

## Capacity, shipped driver, held to 2 cores and 2 GB with no swap

GitHub's machines, 10 minutes each, 30 rooms a hotel, everything connected and working. Main at a83d5f7 plus the load tool's changes: **before** the fixes on this branch.

| Hotels | Booking, 95 in 100 | Page, 95 in 100 | Date search, 95 in 100 | Memory, most | Processor, of one core |
|---|---:|---:|---:|---:|---:|
| 100 | 90 ms | 1.9 ms | 1.4 ms | 153 MB | 7% |
| 500 | 22 ms | 3.3 ms | 2.0 ms | 605 MB | 30% |
| 1,000, run 1 | 124 ms | 6.5 ms | 4.7 ms | 1,166 MB | 47% |
| 1,000, run 2 | 21 ms | 2.8 ms | 2.3 ms | 1,176 MB | 31% |
| 1,000, run 3 | 20 ms | 2.8 ms | 2.3 ms | 1,161 MB | 33% |
| 1,000 connected, 5,000 registered | 16 ms | 5.2 ms | 1.2 ms | 1,884 MB | 34% |

Run 1 and the 100-hotel run were on another kind of processor. No run was killed for memory or had "database is locked". Run 2 logged four errors, all from visitors' pages that closed before they were finished.

With 1,000 connected and 5,000 registered, memory reached 1,884 MB of 2,048: over the 1.6 GB safety mark. **Use 4 GB for 1,000 connected hotels.** 2 GB is comfortable to about 500.

## Drill on real machines (T174)

GitHub's Windows and Linux machines, a build like the one we ship, a folder with a space and an accent in its name. Every booking the desk was told is saved was there after two hard stops, and after a restore into an empty folder. A folder with data and a damaged backup were refused. A hard stop is not a pulled plug.

## Shared contracts

- **Agent 1:** no change to what search reads.
- **Accounting:** no journal, folio or shift rule changed. For your attention: a payment in the same second just after a shift closes is in neither that shift nor the next; it is on the bill and in the day's figures.
- **Migrations taken:** hotel 0041 and 0042, cloud 0043. Renumber on rebase if another branch lands first.

## Honest score

No 9.8. Engineering and tests are strong; real-world proof is missing. Booking integrity 9, reliability 8.5, performance 9, recovery 8, security 8.5, operational maturity 5 until a hotel, a VPS and a real payment have been through it.
