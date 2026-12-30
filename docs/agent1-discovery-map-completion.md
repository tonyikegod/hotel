# Agent 1: discovery, maps, mobile and property content

Base: main `a83d5f7` (30 Dec 2026). Pull requests: #192 (T63) and the one
carrying this file (maps evidence, T144 hardening, T146 benchmark, T175 pilot
kit).

Status words:
- **Verified:** already implemented, and the tests below prove it.
- **Improved:** changed in these pull requests, with tests.
- **Owner gate:** needs real reviewers, devices or data.
- **Complete:** with real-world evidence.

No task here is "Complete": every one that needs real hotels, real phones or
real reviewers still waits for them.

## Task status

| Task | Status | Evidence | What is left |
|---|---|---|---|
| T111 OSM candidates | Verified | `TestLocateClasses`, `TestLocateRunAppliesSafelyAndUndoes`, `TestLocatePauseStopAndPilot`, `TestLocateRetriesThenGivesUp`, `TestLocateResultsMoveBetweenServers` | Owner gate: the T175 pilot |
| T139 address mistakes | Verified, plus new cases | `TestLocatePilotMistakes` (Abuja/Suleja, same-name streets, second street, annex, "Address:" prefix, link road, expressway); new `TestLocateMoreAddressCases` (same name in another state, landmark hotel, missing state and street number, street named like a town, record not changed) | Owner gate: the pilot |
| T140 Overture compare | Verified | `TestCompareOverture` (changes nothing), `TestOvertureAgainstOurMap` | Owner gate: a run on an approved Overture extract |
| T141 Overture proposals | Verified | `TestOvertureRun`, `TestOvertureCloserLook` | Owner gate: the pilot |
| T142 national map | Verified | `TestMapCountsAreas`, `TestEveryHotelHasOneOutcome`, `TestWaitingCountsHotelsOnce`, `TestStreetOnlyPositionIsNotAPlaceToGoTo`, `TestNearWithoutPositions`, `TestDamagedMapFallsBack`, `TestOurMapIsServedAndKept` | Owner gate: the pilot; real phones |
| T143 conflicts | Verified | `TestOvertureCloserLook`, `TestOneApprovalForAHotel`, `TestADecisionOnAnOldScreenIsRefused`, `TestAPlacedHotelIsOnlyChangedOnPurpose` | Owner gate: the pilot |
| T144 hotel-sent links | Improved | `TestHotelSendsItsPlace`; new `TestPlaceLinkOnceUnderRacesAndSaysHow`; `TestPlaceLinkPage` now checks the evidence | Owner gate: outreach to real hotels, with the owner's approved recipients |
| T145 Pin desk | Verified | `TestPinDesk`, `TestOneApprovalForAHotel`, `TestADecisionOnAnOldScreenIsRefused` | Owner gate: the pilot |
| T146 console speed | Improved (measured) | new `TestMapConsoleSpeed` (below) | Run once on the VPS with the production driver |
| T166 truthful search | Verified | `TestNoBookingsHereIsSaidPlainly`, `TestSearchByDates` (stale hotel not called free), `TestDatedResultsAreSmall`, `TestSeveralRoomsPaidAtTheHotel`, `TestSeveralRoomsPaidOnline`, `TestSeveralRoomsAtAHotelWithItsOwnPC` | Real bookings belong to Agent 2 and the owner |
| T175 200-hotel pilot | Improved (tooling) | new `hms locate pilot-sample` / `pilot-report`, `TestPilotSampleAndReport`, `docs/map-pilot.md` | Owner gate: 2 reviewers, approval to read the published list, and about 2 days of checking |
| T181 nearby by itself | Verified | `TestNearbyLooksByItself`, `TestNearIsInTrueOrderInEightCities`; browser check (below) | Owner gate: a real Android phone and iPhone |
| T182 compact search | Verified | `TestCompactHomeSearch`; browser check at 12 widths, with no script, by keyboard (below) | Firefox and Safari: browsers can't be installed here; real phones |
| T63 staff photos and rules | Improved | #192: `TestStaffManagesBookingPageContent`, `TestHotelPCBookingPageContentNeedsInternet`, access matrix; browser check | Real phones; a real hotel PC on a real line |

## What changed in these pull requests

### T144: hotel-sent links

- **How the pin got there.** The link page now says how the pin was placed:
  - the phone's own location, with how close the phone said it was;
  - by hand;
  - numbers typed or a map link pasted;
  - the address search.

  The person approving sees it in the evidence. It is evidence only. Every
  position still waits as "Sent by the hotel", and nothing is approved
  automatically.
- **Used once.** The link is used up with `UPDATE … WHERE used_at=''` in the
  same transaction as the proposal, so two taps or two phones can't both send.
  The new race test passed before this change too, because SQLite already
  serialises the writes. The condition is a second guard, not a fix of a seen
  failure.
- **Bad input.** NaN and infinite positions are refused in the store, not
  only in the form parser.
- **Bad tokens.** These all find nothing:
  - an empty token;
  - a short or long one;
  - one in upper case;
  - one with a path;
  - all zeros.

### T146: console speed

Command:

```bash
HMS_MAPBENCH=11000,20000 go test -run TestMapConsoleSpeed -v ./internal/guide/
```

Measured on 30 Dec here: 2 vCPU, the cgo test driver (`-tags devsqlite`),
30 runs each.

| Read | 11,000 hotels p50 / p95 / p99 | 20,000 hotels p50 / p95 / p99 |
|---|---|---|
| States | 21 / 34 / 34 ms | 43 / 45 / 47 ms |
| Proposals, first page | 11 / 15 / 15 ms | 20 / 21 / 25 ms |
| Proposals, high in Lagos | 4 / 4 / 5 ms | 7 / 11 / 11 ms |
| Proposals, page 40 | 22 / 25 / 27 ms | 31 / 37 / 38 ms |
| Ready to check | 3 / 3 / 4 ms | 6 / 7 / 7 ms |
| Coverage, public | 35 / 41 / 41 ms | 70 / 96 / 100 ms |
| Coverage list, not located | 46 / 58 / 64 ms | 95 / 124 / 134 ms |
| Pin desk, next hotel | 11 / 17 / 17 ms | 20 / 21 / 21 ms |

The test seeded 16,500 proposals for 11,000 hotels and 30,000 for 20,000.

- **Target.** Every read is under the 200 ms p95 target at 20,000 hotels.
  Every read is under 100 ms at 11,000.
- **No repeated look-ups.** No query plan shows a search done again for each
  hotel ("CORRELATED").
- **Production driver.** The production driver (pure-Go modernc) is usually
  slower than the cgo driver used here. Run the same command once on the VPS
  before calling T146 done.
- **Hand-off.** Agent 2 owns the whole-server load test. This command is the
  map part to hand them.

### T175: pilot kit

`hms locate pilot-sample` and `pilot-report`, with the reviewer guide in
`docs/map-pilot.md`:

- **The sample.** The same seed always gives the same list. It is spread
  across stands and states, and holds no phone numbers.
- **Reviews.** Answers outside the verdict list are refused.
- **Counting.** Disagreements count as inconclusive, and every percentage
  shows its count.
- **Read only.** Drawing the sample changes nothing (the test proves it).

### T63: photos and house rules from the staff app (#192)

See the pull request. In short:

- **Who.** A new admin-only permission `content.manage`. It adds six routes;
  no existing access-matrix line changed.
- **Checks.** The same photo checks as the owner dashboard.
- **What staff can change.** Rules save on their own column. Staff can't
  touch prices, rooms or the owner's words.
- **Hotel PC.** Changes go to ghms.ng at once. Offline the screen says
  "nothing was changed" and offers "Send again". Nothing is queued.

## Browser checks (Chromium only; emulation, not real phones)

| Check | Result |
|---|---|
| Home search at 320, 360, 390, 412, 430, 600, 768, 1024, 1280, 1440, 1920 and 2560 px | No sideways scroll. One line first; "Add dates and guests" opens the rest. No tap target under 40 px. No script errors |
| Home search with script off | Dates and guests show; the search goes to `/find?q=…&check_in=…` |
| Keyboard order on the home page | Skip link → menu → place → Use my location → Search → Add dates and guests |
| Nearby, location allowed | Explains that the location isn't kept. Sends the position once, in a POST body (never in the address). The server never logs it |
| Nearby, location refused | Says how to turn location on. Not asked again in that tab. Nothing is sent |
| Nearby, permission left unanswered (headless) | Same as refused |
| Staff "Booking page" screen at 1280 and 390 px | Upload; duplicate refused (no retry offered); upload while offline, then "Send again" works; label; remove with confirmation; no sideways scroll; no script errors |
| Front desk opening the staff "Booking page" screen | Taken to their own home. The server answers 403 |

**Not done here:**
- Firefox and Safari (WebKit): the browsers can't be downloaded in this
  workspace.
- Real Android Chrome and iPhone Safari: these need the owner's devices.

## Acceptance scenarios (the brief's 55)

| # | Scenario | Test |
|---|---|---|
| 1 | Original address preserved | `TestLocateMoreAddressCases` (record unchanged) |
| 2 | Abuja/FCT vs Suleja | `TestLocatePilotMistakes` |
| 3 | Same-name streets | `TestLocatePilotMistakes` (Unity Close, Sanyaolu Street); `TestLocateMoreAddressCases` (Ibadan Road) |
| 4 | Duplicate brand across states | `TestLocateMoreAddressCases` (Harmony Hotel) |
| 5 | Landmark mistaken for hotel | `TestLocateMoreAddressCases` (opposite Sheraton); `TestLocatePilotMistakes` (behind Conoil) |
| 6 | Contradictory phone or address | `TestOvertureCloserLook`; `TestLocatePilotMistakes` (Number Eleven: conflict) |
| 7 | Ambiguous multiple candidates | `TestLocatePilotMistakes` (Harmony, Peace: conflict); `TestWaitingCountsHotelsOnce` |
| 8 | Missing town or state | `TestLocateMoreAddressCases`; `TestLocatePilotMistakes` (Capital Rest) |
| 9 | Street-only never a building | `TestStreetOnlyPositionIsNotAPlaceToGoTo`; `TestLocateMoreAddressCases` |
| 10 | Overture compare changes nothing | `TestCompareOverture` |
| 11 | Resume without duplicates | `TestLocatePauseStopAndPilot`, `TestLocateRetriesThenGivesUp` |
| 12 | Rollback keeps approved positions | `TestLocateRunAppliesSafelyAndUndoes`, `TestAPlacedHotelIsOnlyChangedOnPurpose` |
| 13–15 | Counts: national, unlocated, state and town | `TestEveryHotelHasOneOutcome`, `TestMapCountsAreas`, `TestWaitingCountsHotelsOnce` |
| 16–18 | Building pin, no pin for street or town, no fake distance | `TestStreetOnlyPositionIsNotAPlaceToGoTo`, `TestNearWithoutPositions`, `TestNearIsInTrueOrderInEightCities` |
| 19 | Slow or damaged map | `TestDamagedMapFallsBack` |
| 20 | Bounded map results | `TestMapCountsAreas`, `TestDatedResultsAreSmall` |
| 21–24 | Reviewer races, stale decision, rejected not shown as approved, history | `TestOneApprovalForAHotel`, `TestADecisionOnAnOldScreenIsRefused`, `TestAPlacedHotelIsOnlyChangedOnPurpose`, `TestPinDesk` |
| 25 | Unauthorised reviewer refused | `TestPlaceLinkPage` (finance refused), `TestPositionsInTheConsole` |
| 26–30 | Link expired, replayed, concurrent, bound to its hotel, never approved automatically | `TestHotelSendsItsPlace`, `TestPlaceLinkOnceUnderRacesAndSaysHow`, `TestPlaceLinkPage` |
| 31–32 | Console paging, totals and speed | `TestPositionsToCheckStartFromThePositions`, `TestPositionScreensStayQuick`, `TestMapConsoleSpeed` |
| 33–43 | Search: directory-only, cloud, edge online and offline, sold out, party too big, several rooms, stale, failed refresh, empty states, quote | `TestSearchByDates`, `TestNoBookingsHereIsSaidPlainly`, `TestSeveralRooms*`, `TestDatedResultsAreSmall`, `TestEdgeHotelOnlineOfflineBooking` |
| 44–48 | Nearby: first visit, refused, once per tab, not kept or logged, no jump | `TestNearbyLooksByItself`; browser check above |
| 49–51 | Compact form, keyboard, no script, phone widths | `TestCompactHomeSearch`; browser check above |
| 52–55 | Staff photos: allowed, refused, bad files and offline, rules with log and no money side effects | `TestStaffManagesBookingPageContent`, `TestHotelPCBookingPageContentNeedsInternet`, `TestRoleAccessMatrix` |

## Owner actions

1. **Approve the pilot.** Name two reviewers, agree to drawing the sample
   from the published list, and decide whether reviewers may call hotels.
2. **Test on real phones.** Give one Android phone and one iPhone for
   testing nearby search, the compact search and the staff "Booking page"
   screen.
3. **T146 on the VPS.** Allow one run of the T146 command on the VPS, out of
   busy hours (it only reads a temporary copy it makes itself).
4. **Hotel outreach for T144 links.** Approve the list of hotels to send
   location links to. Nothing is sent without it.

## Cross-agent notes

- **#192 touched shared files**, each in one small, named place:
  - `internal/staffapi/staffapi.go`: the `Content` option, one route line and
    the "offline" status code;
  - `internal/hotel/permissions.go`: one new permission;
  - `internal/cloud/server.go`: Content wiring, edge routes, a body limit for
    one path;
  - the access matrix: six added lines.

  It touches no financial permission or file.
- **No change** to bookings, holds, payments, prices, accounting, migrations
  or the load tools.

## Scorecard (evidence-backed, not the target)

| Area | Now | Why not higher yet |
|---|---|---|
| Map accuracy | 7/10 | The matching logic is careful and well tested, but no real hotels have been reviewed (T175) |
| Discovery and search truth | 8.5/10 | Stale and empty states are honest and tested; still no live bookable hotel to prove it with |
| Public UI on phones | 8.5/10 | 12 widths and no-script pass in Chromium; Firefox, Safari and real phones are not tested |
| Security and privacy | 9/10 | Tokens hashed, single use, bound to one hotel; location never in addresses or logs; permission checks on the server |
| Page speed and console speed | 8.5/10 | Console p95 under 200 ms at 20,000 hotels here; production driver not measured |

Reaching 9.8 needs the four owner actions above, not more code.
