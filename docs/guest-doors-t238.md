# Guest pages against the 20-phase brief (T238, 31 December 2026)

The owner's brief asks for an audit, then improvements, without rebuilding what works. Started from `94313a2`. No migration, no new dependency, no change to money, bookings, claims or replication.

## What was wrong, and what happens now

| Found | Before | Now |
|---|---|---|
| Addresses in the brief that people type: `/hotels/lagos`, `/hotels/lagos/ikeja`, `/hotels/abuja`, `/hotels/port-harcourt`, `/hotels/near/abuja-airport` | 404 in plain text. `/hotels/lagos` and `/hotels/near/abuja-airport` also failed on the live site | 301 to the one address the place has; "near" is a search. Unknown places get our own page with a search box |
| `/find` jumped as it loaded: the script folded the search bar after the page was drawn | Layout shift 0.27 to 0.65 | 0.013 or less |
| `/saved` jumped (Lighthouse) | 0.106 | 0.000 |
| The bar at the foot of a phone | Explore, Saved, List hotel, More; nothing marked on state and hotel pages; no way to the map | Home, Explore, Map, Saved, Account; the page one is on is marked |
| Less data | Nothing | On `/saved`, or when the browser sends `Save-Data`: small photos, no destination pictures, maps wait for a tap |
| Clearing what the phone keeps | Not possible for a guest | On `/saved`. Saved hotels stay |
| Map buttons | 30 px | 44 px |
| Site map index | No dates | The true last change of each piece |
| Sorting | No "Most reviewed" | Offered once hotels have ratings |
| Download limits | HTML only | `TestFirstVisitStaysSmall` also fails over 50 KB of script or 30 KB of styles, packed |

If the script never arrives, a tap on the dates still shows the plain fields; without JavaScript they all show.

## Measured

Lighthouse, phone profile, middle of three runs, 20,000 made-up hotels, gzip in front as Caddy does, same machine. SEO 66 on search and saved pages is on purpose: they say noindex.

| Page | Performance | Accessibility | Best practices | SEO | FCP ms | LCP ms | CLS | KB |
|---|---|---|---|---|---|---|---|---|
| Home | 100 → 100 | 100 | 100 | 100 | 1041 → 911 | 1049 → 1056 | .003 → .000 | 199 → 199 |
| Search | **83 → 100** | 100 | 100 | 66 | 912 → 916 | 1668 → 1669 | **.336 → .000** | 103 → 104 |
| States | 100 → 100 | 100 | 100 | 100 | 912 → 1020 | 912 → 1020 | .000 | 100 → 101 |
| Lagos | 100 → 100 | 100 | 100 | 100 | 907 → 904 | 1588 → 1582 | .000 | 103 → 103 |
| A hotel | 100 → 100 | 100 | 100 | 100 | 1056 → 1059 | 1733 → 1739 | .000 | 193 → 193 |
| Saved | **97 → 100** | 100 | 100 | 66 | 904 → 907 | 1656 → 907 | **.106 → .000** | 74 → 75 |

The first-paint target of 1 second is met on four pages and missed by 20 to 60 ms on two; differences of about 100 ms between runs are noise. A program finds only part of accessibility faults.

Server time in ms: first request after a change to the directory / middle / 95 of 100. One visitor at a time, development SQLite driver, two processors, not the VPS.

| Hotels | Memory | Home | State list | Town list | Search a town | Search a name | Search a facility |
|---|---|---|---|---|---|---|---|
| 10,000 | 65 MB | 23 / 4.9 / 6.9 | 77 / 5.6 / 8.1 | 9 / 5.7 / 9.0 | 6 / 5.8 / 7.3 | 8 / 7.3 / 8.5 | 5 / 5.0 / 6.1 |
| 50,000 | 101 MB | 79 / 5.0 / 7.3 | 412 / 6.6 / 10.7 | 7 / 7.2 / 10.9 | 7 / 6.3 / 7.7 | 23 / 16.7 / 23.2 | 6 / 7.4 / 10.6 |
| 100,000 | 150 MB | 146 / 7.8 / 8.5 | 742 / 6.6 / 7.7 | 8 / 8.1 / 11.3 | 7 / 6.6 / 8.2 | 33 / 23.1 / 34.3 | 10 / 9.3 / 12.6 |
| 500,000 | 465 MB | 4049 / 6.5 / 8.4 | 6293 / 13.4 / 21.6 | 27 / 29.3 / 51.2 | 21 / 13.5 / 24.1 | 282 / 180 / 239 | 16 / 18.3 / 50.1 |

At 500,000 hotels the first page after a change waits 4 to 6 seconds: totals would have to be worked out in the background before the directory gets near that size. Today it has about 8,000. This was not a load test with many visitors at once.

## The brief, phase by phase

"Built" means found in the code with tests from earlier work; it was not all tested again here.

| Phase | State |
|---|---|
| 1 Audit | Done for the guest side. Staff, owner and console screens: read in the earlier evidence only |
| 2 Speed | Built; targets above. Brotli needs a Caddy plugin or a new dependency: zstd is now on beside gzip in the example Caddyfile. HTTP/3 comes with Caddy. The time from Nigeria can't be measured here |
| 3 Device caching | Built; less data and clearing added. IndexedDB isn't used: nothing needs it |
| 4 Design | Built. The colours in use differ slightly from the suggested palette and were kept, being the existing identity in every screen |
| 5 Phones | Built; bar at the foot changed |
| 6 Home page | Built |
| 7 Search | Built. Not offered: "best value" (no fair rule yet), star category, airport pickup, family rooms (hotels aren't asked) |
| 8 Pages of lists | Built |
| 9 Map | Built. No hotel had a checked position on 31 December (T232), so distances reach few |
| 10, 11 Cards and hotel pages | Built |
| 12 SEO | Built; addresses and dates added. No landmark pages: without checked positions they would be thin |
| 13 Pictures | JPEG in two sizes and WebP for our own. AVIF or WebP for hotels' photos needs a new dependency: the owner's decision (T121) |
| 14 Claims | Built and untouched |
| 15 Payments | Paystack. Direct payment to each hotel has a staging foundation only (#234); Flutterwave, Kora, OPay and Moniepoint are not built and need accounts and contracts |
| 16 Trust | Built |
| 17 Console | Built (T230) |
| 18 Security | Built; not reviewed again here |
| 19 Tests | Chromium at 13 widths from 320 to 3840 px. Not Safari, Firefox, Edge or real phones |
| 20 Delivery | This branch |

No competitor was measured, so nothing here says GHMS beats one.

## To repeat

```
HMS_MAPSPEED=20000 HMS_MAPSERVE=localhost:8090 go test -timeout 1h -run TestMapSpeed ./internal/cloud &
python3 tools/uicheck/guest_doors.py http://localhost:8090
```

Tests: `internal/cloud/place_address_test.go`.

## Going back

There is no migration, so the program from before can be put back as it is, or the merge undone with `git revert -m 1 <merge>`. The 301 addresses stay valid either way, but browsers remember them.

| Search | Map | Account | Data and storage |
|---|---|---|---|
| ![Search](design/shots/t238/find-360.webp) | ![Map](design/shots/t238/map-360.webp) | ![Account](design/shots/t238/account-360.webp) | ![Saved](design/shots/t238/saved-360.webp) |
