# Phase 2 report, 20 December 2026

This continues [the first audit](audit-2026-12-20.md). Every finding below was confirmed by a failing test, a measurement or a browser run against a demo hotel. Nothing touched a real hotel, guest, payment or the production VPS.

**How it was run:** a 2 vCPU / 8 GB Linux container with Chrome for Testing 158 through Playwright 1.63. Go tests used the cgo dev SQLite driver (`-tags devsqlite`) because the Go module proxy is blocked there. CI runs the shipped pure-Go driver on every pull request.

## Pull requests

| PR | What | State |
|---|---|---|
| #107 | T93 manager can't give out more than they hold | **merged** (CI green, real driver) |
| #108 | T92/T57 dashboards never show a failed request as a figure; guest balances | **merged** (merged tree identical to the one CI passed) |
| #109 | T94 finish staff security | open, CI green |
| #110 | T95 booking indexes and server pages | open, CI green. Sits on #109 |
| #111 | T96 owner overview | open. Sits on #110. One CI run failed on a timing test (`TestCalendarBigHotel`: 309 ms against a 300 ms limit; it measures 3 ms here, and the second run of the same commit passed). The run was started again |
| #112 | T97 apps start once (recovers #69) | open. Sits on #111 |
| #113 | T98 reception and cashier scenarios; ask before checking into an uncleaned room | open. **Changes a front-desk rule: owner's OK needed** |
| #114 | T99 long outage, restart while offline, flapping line | open, test only |
| this PR | T100 load tool fixed, 100–1,000 hotel capacity test, this report | open |

Merge order: #109 → #110 → #111 → #112. #113, #114 and T100 are independent of each other.

## Defects found in phase 2

| # | Pri | Area | Defect | Proof | Fix |
|---|---|---|---|---|---|
| S1 | P0 | Security | A manager with "Manage staff" could sign out, unlock or clear the PIN of the owner, and delete a role stronger than their own | `TestManagerCannotInterfereThroughAPI`: 200 on main | #109 |
| S2 | P1 | Security | A staff change was checked against the permissions read when the request began. A change racing the owner's revoke could still save | `TestManageChecksFreshAndOneAtATime` | #109: re-read, one change at a time |
| S3 | P1 | Security | The front desk received the hotel's takings in `/today`, although "See reports, takings and profit" is admin-only | same API test | #109 |
| S4 | P2 | Security | Refused staff changes left no trace in the activity log | same | #109 |
| D1 | P1 | Database | The activity log stopped at 300 entries (staff and owner); bookings stopped at 1,000 per range | `TestAuditPagesReachTheOldestEntry`, `TestBookingsPagesHaveNoCap` | #110 |
| D2 | P1 | Database | No index on booking status or check-in/out times. Today took 86 ms on a 120,000-stay hotel | measured | #110: 0.3 ms |
| D3 | P2 | Database | Today's lists stopped at 500 rows without saying so | read; `arrivals_total` test | #110 |
| O1 | P1 | Owner | The overview put revenue and money received side by side with no explanation; no comparison, expenses, owing or shortages | screenshot before | #111 |
| P1 | P1 | Speed | Staff app and owner dashboard started twice, so every staff screen fetched its data twice (14 requests for 3 screens, now 7) | browser count | #112 |
| R1 | P1 | Reception | A guest could be checked straight into a room still dirty from the last guest, with no word | `TestBusyReceptionDay` | #113 (ask first) |
| R2 | P2 | Reception | Refused check-out didn't say what to do | same | #113 |
| L1 | P1 | Tooling | The load tool (`hmsload`) no longer worked: its sign-up predated T70 | running it | T100 |
| C1 | P1 | Capacity | Memory is about 0.9 MB per connected hotel (3× December 13). The VPS never lets go of a hotel's copy once opened | capacity test | open: see the capacity doc |
| K1 | P3 | Kitchen | Ticket states show as code words ("new", "preparing") | screenshot | open |
| X1 | P2 | Backlog | Another open PR, #106, uses the ID T92, which #108 already took | PR list | open: renumber #106 |

## Checked with no defect found

- **Two cashiers at once**, each tap sent 3 times together and some sent again later: bills, both shifts, the payments report, Today and the activity log agree **to the kobo**. Run 5 times with `-race` (`TestTwoCashiersReconcileToTheKobo`).
- **Refund, discount, void and reprint** reconcile, and a reprint records nothing (`TestRefundDiscountVoidReconcile`).
- **Two desks booking the last room at the same moment:** exactly one succeeds (`TestBusyReceptionDay`).
- **Long outage, restart while offline, flapping line:** the owner sees exactly the hotel PC's bookings and money (`TestLongOutageThenSyncOnce`, 3 runs with `-race`).
- **Every screen of every role** (7 roles × the screens each can open × 360–1920 px × light and dark): **924 screens, 0 findings** in `tools/uicheck`. It checks overlap, sideways scroll, 44 px targets, 14 px text, contrast, hidden controls, empty lists, layout shift, raw codes and console errors.

## Measurements

| What | Before | After |
|---|---|---|
| Today, 300 rooms / 120,000 stays | 86 ms | 0.3 ms |
| Guest bills (cashier) | 15 ms | 0.2 ms |
| API requests for 3 staff screens | 14 | 7 |
| 1,000 hotels on one core: CPU / booking p95 / memory | — | 17% / 18.7 ms / 912 MB |

Full capacity results: [capacity-2026-12-20.md](capacity-2026-12-20.md).

## Old pull requests

| PRs | Class | Evidence | Suggested action (owner's call) |
|---|---|---|---|
| #46, #48–#60 (T41, T37, T35, T21, T42, T39, T44, T43, T46, T45, T34, T38, T40, T09) | **Already implemented** | Every commit of each branch is already on `main` (GitHub compare: 0 ahead). The files that look "missing" are migrations renumbered on `main` and `internal/edge/disk_*.go`, moved to `internal/disk` | close |
| #68 | **Superseded** by #70 (the same 5 commits) | compare | close |
| #70 | **Partly implemented** | indexes → #110; compressed files → done another way in T87; paging → #110 for the activity log and bookings. Not yet taken: kitchen-board cap, one idle connection per VPS copy, `tools/speedcheck` | close after #110, open a small PR for the rest |
| #69 | **Still useful**, recovered | #112 | close after #112 |
| #73 (T53 unified design) | **Superseded / conflicting** | T87 and T62 rebuilt the same screens; 97 commits behind | close |
| #75 (hotel gateways), #76 (move to gethotel.ng) | **Conflicting, product decisions** | large (2,000+ lines), 97 behind; #76 renames the platform's domain | owner decides before anyone rebases |
| #92 (T79 state picker) | **Probably superseded** | T79 is ticked in BACKLOG; branch 45 behind | check on a phone, then close |
| #106 (photo publishing) | **Active** (2 behind), another agent | — | rename its T92 to a free ID |

No PR was closed or merged except #107 and #108, which the owner asked for.

## Ratings (out of 10)

A reviewer's judgement against the brief, for the areas looked at. These are not measurements, and **not 9.8**.

| Area | Phase 1 after | Phase 2 after (if the open PRs merge) | Holding it back |
|---|---|---|---|
| Owner dashboard | 7.5 | 8.5 | no week/year view, no CSV of the overview, listing performance on its own tab |
| Admin / manager | 8.0 | 8.8 | — |
| Front desk | 8.5 | 8.8 | dirty-room rule awaits the owner; group check-in and room moves don't check cleaning yet |
| Cashier | 8.5 | 9.0 | proven by tests; not yet on a real thermal printer |
| Housekeeping | 8.0 | 8.0 | not re-audited functionally in a browser |
| Restaurant, kitchen, store | — | 7.5 | screens pass uicheck; workflows not exercised in a browser; kitchen code words |
| Offline and recovery | — | 8.5 | VPS restart mid-push and a real PC power cut not tested |
| Security | 8.0 | 9.0 | no outside penetration test |
| Capacity | — | 8.0 for 1,000 hotels | memory per hotel; 5k–20k untested |

## Not done in phase 2

- **5,000–20,000 hotels:** needs a staging VPS and load machines (see the capacity doc).
- **Departments in a browser, end to end:** restaurant orders to the kitchen to the bill, store requisitions, night audit. They have their own Go tests and pass uicheck on every screen, but this audit did not drive them by hand.
- **Other long lists still capped:** guests, invoices (500), expenses (2,000), shifts (500), stock moves (200), maintenance (500).
- **Premium design pass on every form, receipt and report (priority 8):** uicheck passes everywhere. A screen-by-screen design review with before-and-after pictures was done only for the owner overview and the new dialogs.
