# GHMS engineering review · 27 December 2026

**T159 · Draft for review.** The first priority is a guest who chooses a room, understands the bill and pays once. This branch changes that journey, public discovery and the owner overview. It does not release a new build, change the live site or establish a competitive ranking.

## Scope and evidence

Started at [f497480](https://github.com/tonyikegod/hotel/commit/f497480b9298eeb7b6d279990f3ae72f1471cac5) after the Telegram desk merge. Reviewed the repository rules, backlog, operator guide, workflows, recent changes, existing design captures, public handlers and templates, payment tables, holds, replication and tests. The [base CI run](https://github.com/tonyikegod/hotel/actions/runs/52094717011) passed. Integrated [#171](https://github.com/tonyikegod/hotel/pull/171) at ae34801 after it landed during this review. Its crawl, facility and proxy changes are upstream work. Integrated [#172](https://github.com/tonyikegod/hotel/pull/172) at 5b74f15 to keep the help centre. It took task number T158, so this work is now T159. The existing branch and screenshot paths retain the original number. Separate jobs and older payments work were not imported. T01 release sign-off and T09 hardware and provider checks remain open.

The read-only [GHMS homepage](https://ghms.ng/) returned HTTP 200 and 46,866 bytes of HTML in the sample. The page advertised 7,998 properties across Nigeria. This includes directory records. No independent count of available rooms, transactions or unique hotels was made. There was no access to private production metrics or databases.

Comparison sources were the public [Booking.com home](https://www.booking.com/), [Lagos listings](https://www.booking.com/city/ng/lagos.html), [Hotels.ng home](https://hotels.ng/), [Lagos listings](https://hotels.ng/hotels-in-lagos) and [sample property](https://hotels.ng/hotel/HN350983S-florence-hotel-and-suites). These are snapshots of visible interfaces. Content varies by date, user, language and device. A dash means that the sample cannot answer the question. No competitor accounts, reservations or payments were used.

### Feature comparison

| Capability | GHMS evidence including this branch | Booking.com sample | Hotels.ng sample | What still needs proof or work |
|---|---|---|---|---|
| Destination | Hotel, area, city, state, nearby, saved hotels and shared local aliases | Destination input | City and hotel input, conversational prompt | Nigerian query set, spelling and landmark coverage |
| Stay dates | Home and results pass dates to the property | Date range at search | Date selection | Availability across results |
| Party | Adults and children through hold and registration | Adults, children and rooms | — | Multi-room allocation, policy for child ages |
| Budget | Registered properties with known base nightly rates in range | Price controls | Price bands | Comparable total for the selected stay |
| Sorting | Price either way, guest score, name and distance when located | Price and review ordering | Price options | Stable pagination under catalogue updates |
| Facilities | Displayed on property and guide pages | Facility filters | Amenities and areas | Searchable, consistently verified amenities |
| Reviews | Checkout invitation, owner response, moderation, count and 5-point scale | Scores and counts | Reviews on property | Audit removed reviews and invitation coverage |
| Map | Area search uses a radius, labelled rates where available | Map discovery | Area navigation | Exact bounds, overlapping markers, slow tile fallback |
| Property information | Photo gallery, rooms, directions, policies, phone, sharing | Property cards and details | Photos, amenities and policies | Missing data, realistic photos, source dates |
| Room choice | Free counts, occupancy guard, later availability, desk groups | Room selector | Listed room categories | Atomic public multi-room reservations |
| Checkout | Itemised total, cancellation text, three methods when enabled | — | — | Time to book and task completion rates |
| Help and changes | Hotel contact, guest links, cancellation requests and receipts | — | Phone and WhatsApp | Recovery after losing the payment page, case history |
| Distribution | Directory and bookable hotels distinguished, indexed guide pages | City landing pages | City and area landing pages | Search Console coverage, sampled canonical URLs and duplicate checks |
| Offline, staff, owner and admin | Local property operations, replication, reporting and moderation | — | — | Separate operational acceptance tests, no competitor inference |
| Performance, reliability and security | Local tests and directory benchmark below | — | — | Identical device, location, network, dataset and timing protocol where comparable |

## What changed and why

| Area and code | Finding | Branch behaviour | Remaining risk |
|---|---|---|---|
| Checkout · internal/cloud/public.go, templates/hotel.html, platform_web/hotel.css, server.go | A disabled online choice could fall through to pay at hotel. Guests could lose details on errors. | Explicit unavailable payment returns 409. Unknown or repeated methods return 400. The legacy missing field retains pay at hotel. Show dates, party, room charge, taxes, total and cancellation terms before payment. Reopen the relevant room on correction. | A new request can still be created. The conflict screen does not resume a hosted checkout. |
| Settlement · internal/cloud/control.go, payments.go, paystack.go, templates/pay_status.html | An amount floor admitted overpayment. Two starts could use the same held booking. A late delivery could overwrite an outcome. | One conditional SQLite insert per tenant and booking for Paystack. Both verification and signed charge events require success, matching reference, positive exact kobo amount and NGN. A failed database operation can request webhook retry. Final transitions require a still-paid row. Pending no longer implies no debit. | Review mismatches manually. No automatic refund or guarantee across different methods and request IDs. Measure the conditional insert with a large payment history. |
| Holds · internal/hotel/bookings.go, internal/link/link.go, internal/edge/link.go | Party size was absent from public holds. Availability could change before submission. | Check capacity and submitted quote in the authoritative write transaction. Match request replay against guest, dates, party and room type. Reuse existing registration columns. Multi-guest holds use hold_party. | Legacy clients can omit the quote. A single guest on an older PC lacks the extra price check. |
| Discovery · internal/cloud/directory.go, guide_home.go, platform_web/index.html, app.css, app.js, map.js, internal/guide/search.go | Place aliases were inconsistent. Missing rates could look cheap. The map ignored the visible extent. Nearby search copied listings repeatedly. | Pass dates and party through ordinary result links. Add price and rating controls, explicit sort ahead of featured placement, review counts, map prices and a radius from the visible corners. Reuse the private directory snapshot. | This radius can include results just outside the map. Explicit price, score or radius filters omit guide-only records. The directory does not promise free rooms for selected dates. |
| Owner · internal/cloud/owner_web/index.html, owner.js, owner_transfers.js | Out-of-order, failed or incomplete reads could mix periods or suggest zero activity. | Tie views to requests, invalidate on logout, separate real zero from missing amounts and retain same-period data with a warning. Load bookings and cancellation requests together. | Other portals and all reports still need equivalent failure testing. |

No schema, whitelist, rate, tax, settlement split, refund rule, subscription, credential or dependency change. Control data remains on the VPS. Cloud hotels write to their own SQLite files. For edge hotels the PC still holds and confirms rooms, logs changes in the same transaction and replicates to the VPS. A stale replica cannot approve a booking. Check [Paystack verification](https://paystack.com/docs/payments/verify-payments/) and [webhook handling](https://paystack.com/docs/payments/webhooks/) when exercising a test account.

## Verification evidence

### Browser checks

Chromium on Linux, local test hotel and simulated provider. The public home, results, hotel and open checkout were checked at 320, 360, 390, 430, 768, 1024, 1280, 1440 and 1920 CSS pixels. The final sweep showed no horizontal page overflow or console errors. An earlier run exposed a null dashboard value on a month change. The corrected run completed login, month failure and logout. These checks do not establish real Android, Safari or assistive technology support.

Reproduce with a locally seeded hotel offering a double at ₦45,000 and a suite at ₦75,000 per night with zero taxes. Choose two nights, two adults and one child. Search with a ₦40,000–₦45,000 starting price filter. Open the hotel and check that the double is too small. Reserve the suite at the hotel for ₦150,000. Check the owner overview, switch month with a failed response and verify that earlier figures disappear. The successful reservation used test data and no live payment.

| Previous checkout · 360 px | Proposed checkout · 360 px | Search · 360 px |
|---|---|---|
| ![Previous form](design/shots/t158/before.png) | ![Stay details and total ahead of payment](design/shots/t158/after.png) | ![Home search with dates and party](design/shots/t158/home.png) |

[Desktop checkout at 1280 px](design/shots/t158/desktop.png). These captures show the one-night default and empty fields for comparison. The two-night walkthrough used a separate stay.

### Repeating the guest and owner path

With the existing UI tooling (Python 3 with Playwright and Chromium on PATH or Playwright's installed browser), run the opt-in integration test from the project root.

```sh
go test -count=1 -tags uicheck -run '^TestGuestBrowser$' -v ./internal/e2e
```

The browser can only book at the temporary test server. The test waits for the listing to appear after the cover upload. The first attempt without this setup failed because the directory was still empty. The corrected test passed. It exercises the family booking, seven owner views, incomplete month data and logout from three tabs. This longer sequence exposed references to cleared occupancy and transfer data during view removal. The corrected templates passed repeated sign-in and sign-out without browser errors.

Separate checks at 390 and 1280 pixels passed for saving, reloading and removing a hotel, selecting a map price, opening the matching popup, retaining budget and party after zooming and searching the area, and entering the guest form by keyboard. Tile images were substituted locally. These checks do not assess live map coverage.

### Repeatable nearby benchmark

Linux amd64, Go 1.27.5, AMD EPYC 9V74, same executor, five runs per version. The test uses 400 synthetic in-memory listings and an empty text query with coordinates. Run in each checkout with the production driver.

```sh
GOMAXPROCS=2 go test -run '^$' -bench '^BenchmarkNearby400$' -benchmem -benchtime=1s -count=5 ./internal/cloud
```

| Median per search | f497480 | T159 before upstream integration |
|---|---:|---:|
| Allocations | 417 | 6 |
| Allocated bytes | 631,425 | 172,624 |
| Elapsed | 7.493 ms | 2.008 ms |
| Observed elapsed range | 4.099–10.858 ms | 1.665–2.429 ms |

Allocation volume fell about 73%. Regression tests and builds competed for CPU, so elapsed time is noisy. This measures neither end-to-end latency nor a competitor. Repeat in isolation on the target VPS before setting a latency budget.

### Follow-up against main after the help centre merge

For a quieter comparison, compile the two cloud test binaries separately with `go test -c ./internal/cloud`. Run each with `GOMAXPROCS=2` and `-test.run '^$' -test.bench '^BenchmarkNearby400$' -test.benchmem -test.benchtime=1s` six times, alternating which runs first. No competing builds. Against main at 5b74f15, the integrated checkout branch at 9656e86 took a median **0.373 ms** versus **0.735 ms**. Median allocations were 6 versus 417, with approximately 173 KB versus 631 KB allocated per request.

A separate Chromium 151 comparison used six alternating cold visits per URL on a 390 × 844 viewport, 2× device scale, 4× CPU slowdown, 120 ms simulated latency and 2 Mbps down. Each run used a fresh context and a local test hotel with two room types, one generated test cover and no production proxy. Measure the latest largest-contentful-paint entry after load, fonts ready and an additional 850 ms. Transfer bytes sum navigation and resource timing entries. These are synthetic medians, not field percentiles. The runs compare main with a trial of the loading strategy adopted here.

| Public screen | Main LCP | Trial LCP | Main transfer | Trial transfer |
|---|---:|---:|---:|---:|
| Home | 710 ms | 714 ms | 245,612 B | 166,833 B |
| Find one hotel | 1,072 ms | 1,120 ms | 175,408 B | 178,514 B |
| Hotel | 336 ms | 386 ms | 54,478 B | 57,978 B |

Before the loading adjustment, a separate run of the new hotel screen took 502 ms versus 304 ms for its control. The hotel now embeds the same trusted stylesheet for up to four room types and five gallery photos. Larger pages use the versioned asset. The homepage no longer prefetches the full stylesheet for other pages. Deferred directory scripts have lower download priority. Each of the home and small property examples saved one request versus the first attempt. The revised home transferred about 32% fewer bytes than main. The trial did not beat main on median paint time. Check warm visits, actual hotel photography and production compression before drawing wider conclusions.

### Cashier concurrency incident

One run of TestTwoCashiersReconcileToTheKobo timed out at the 20-minute package deadline even though other runs had passed. Eight readers each held an open bill cursor and requested a second connection for the last closed day. That exhausted the hotel's eight-connection pool. The original code also failed the new TestFolioWithOneConnection with a context deadline after two seconds.

In internal/hotel/folio.go the bill line query now includes the last closed date in the same SQLite statement. This keeps the lines and date in one snapshot and removes the nested connection request. The pool size, ledger calculations, day-close rules and data remain unchanged. Both the new one-connection test in internal/hotel/hotel_test.go and the existing two-cashier test passed five consecutive repetitions after the change.

```sh
go test -count=5 -timeout 90s -run '^TestFolioWithOneConnection$|^TestTwoCashiersReconcileToTheKobo$' ./internal/hotel ./internal/e2e
```

### Regression checks

- Go formatting and vet are clean after T157 integration. Module tidy and verification, syntax checks for changed JavaScript and all 11 Node tests passed during the work. Linux amd64, Linux arm64 and Windows amd64 built without cgo. Cross-compilation does not test native installation.
- After upstream integration the full production-driver suite without race instrumentation passed in 21 packages, including cloud, hotel and e2e. All three cross-builds passed again.
- With the development SQLite driver, the full race run passed in 21 packages. With the production driver, 17 focused race tests passed across cloud and e2e, including retries, offline and reconnect, payment while offline, transfer, checkout, sharing and page size. These runs preceded the upstream integration. The complete production-driver race check remains a merge gate. See [PR checks](https://github.com/tonyikegod/hotel/pull/173/checks) for the final revision.
- An earlier full run found a missing share address and a 55,387-byte slideshow page. Restoring sharing and moving room styles to a fingerprinted stylesheet brought that fixture to 47,613 bytes. An intermediate home page was still 50,044 bytes and failed. Removing repeated markup restored the budget. Both host forms are tested for stylesheet delivery.
- New coverage lives in internal/cloud/control_test.go and landing_test.go, internal/e2e/checkout_test.go, e2e_test.go and payments_test.go, and tools/uicheck/owner-figures.test.cjs. Tests inspect one payment row under replay, the folio amount and zero balance, registration counts, invalid choices, capacity, changed price, empty and stale owner states. Local Paystack responses are synthetic. No live account, messages, recovery hardware, map tiles or paid services were exercised.

```sh
gofmt -l .
go vet ./...
go mod tidy -diff
go mod verify
node --test tools/uicheck/*.test.cjs
go test -count=1 -timeout 30m ./...
go test -count=1 -race -timeout 30m ./...
```

## Evidence scorecard

Target 9/10 on each dimension. Scores are withheld until the relevant gate has a recorded result, a representative sample and a repeatable rubric. A local test pass alone cannot be translated into a competitive score. For a comparative claim record device, geography, task, date, failures and distributions for each service. Treat private reliability data as unknown unless audited independently.

| Dimension | Evidence so far | Next gate |
|---|---|---|
| Visual quality | Checkout and search captures | Review real properties with long names, weak photos, no photos and dark mode |
| Mobile experience | Nine widths and a completed simulated stay | Repeat on low-memory Android and iOS with keyboard open |
| Accessibility | Labels, error messages, responsive totals | Keyboard, zoom, contrast, VoiceOver and TalkBack across every step |
| Search accuracy | VI alias, missing-rate and radius examples | Measure top-five relevance on a labelled Nigerian locality and typo set |
| Search flexibility | Budget, score, distance and sorting | Accommodate amenities, policies and occupancy combinations |
| Hotel discovery | Directory and joined properties are distinguished | Measure unsuccessful searches and nearby alternatives with real listings |
| Map usability | Price labels and radius calculation | Verify exact bounds, clusters, no location, tile failure and list equivalence |
| Hotel information quality | Existing photos, contact and rules | Audit duplicates, coordinate accuracy and dated policy provenance |
| Room selection | Single-room capacity checked by hotel | Allocate multiple rooms atomically or release all on failure |
| Booking usability | Itemised total and retained fields | Measure completion, errors and time on scripted stays |
| Payment reliability | Exact verification, repeat and race fixtures | Reconcile provider sandbox, interrupted checkout and late charges |
| Guest self-service | Status refresh, links, receipts and requests | Test lost link recovery, amendments, cancellation and refund visibility |
| Review integrity | Existing checkout invitation and moderation | Trace one eligible checkout to one publication and audited removal |
| Security | Method checks, rate limit and existing scoped handlers | Independent role and tenant boundary review, including exports and media |
| Data correctness | Registration and folio assertions | Compare daily totals and replication across retries and clock changes |
| Performance | Nearby allocations, HTML budgets | Track p75 LCP, INP and CLS and p95 API latency on the target hardware |
| Offline reliability | Edge booking and payment reconnect tests | Power-cut pilot with queue drain and no double sale |
| Hotel management functionality | Existing desk, groups, housekeeping, POS, kitchen and stock | Complete a multi-shift pilot including reversals and reconciliation |
| Owner experience | Stale, zero, loading and logout tests | Verify every report and export against source figures |
| System administration | Upstream admin lists and directory tools | Exercise moderation, permissions, audit and recovery workflows |
| Maintainability | Existing Go modules, no new dependencies or migrations | Review change boundaries and upgrade documentation on clean machines |
| Automated test coverage | Go integration and Node state checks | Put the guest browser journey and connection failures into CI |
| Disaster recovery | Existing snapshot, restore and backup tests | Restore to a blank PC, compare ledger and sequence, record time and loss |

## Priorities and acceptance criteria

| Phase | Priority and state | Exit criteria and dependencies |
|---|---|---|
| 1 · Audit and correctness | P0 · this draft | Green final race CI. Verify signed sandbox replay, overpayment, late success after expiry and concurrent attempts across methods. Ensure one ledger entry or a visible exception with an owner and reference. |
| 2 · Discovery | P1 · partial | Same stay and filters survive links and back navigation. Accurate amenities, scores, aliases and map results on controlled data. Avoid opening each tenant database for every query. |
| 3 · Reservations | P1 · partial | Agree adult and child policy. Price multiple rooms by night and tax at the authoritative hotel. Race the last room and interrupt the connection at each step. No partial sale. |
| 4 · Guest confidence | P1 · partial | Recover a lost checkout safely, expose private history and handle cancellation, refunds and review moderation with a traceable decision. Obtain approval before changing any refund rule. |
| 5 · Operations | P1 · owner overview only | Desk, kitchen, housekeeping, owner and platform roles each complete a shift with failures injected. Reports and exports reconcile to the ledger with access controls intact. |
| 6 · Performance and security | P0 before release · partial | Run the real-driver small-VPS load scenario and measure resource peaks. Test tenant separation, proxy setup, access revocation and accessible mobile use. Compare public tasks on the same network. |
| 7 · Recovery and release | P0 before release · pending | Pass CI. Install on Windows and Linux. Restore a backup on a clean machine, verify counts and reconnect a previously offline hotel. Record rollback and release sign-off under T01/T09. |
| 8 · Intelligence | P2 · deferred | Establish an evaluation set and privacy limits first. Accept assistance only when it improves measured relevance without inventing prices, capacity or amenities. |

**Next review.** Test payment interruptions and changed quotes on a paired PC with test credentials. Pilot the updated PC first, then the VPS. Older PCs must reject a group instead of silently recording one guest. Before rollback, pause new online checkouts and reconcile open holds and outstanding provider references. Restore the prior binaries with their matching assets and verify pending delivery. Never erase transactions or restore an old database over live financial records to undo a UI change.

Owner decisions remain for live provider and hardware pilots, any new refund automation, age-based pricing or multi-room policies, paid services, and a production release. No such action was taken.
