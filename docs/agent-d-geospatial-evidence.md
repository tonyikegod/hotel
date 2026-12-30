# Agent D: geospatial truth, evidence record

Base: main `d5e559c` (30 Dec 2026).
- **#202:** the location contract, the confidence bounds and the
  certification audit.
- **This pull request:** the second check (stacked on #202; merge #202
  first).

The rules themselves are in
[geospatial-trust-architecture.md](geospatial-trust-architecture.md).

Status words:
- **Proved:** an existing test shows it.
- **Changed:** new code and tests in #202 or this pull request.
- **Pending:** needs real data, people, devices or the server.
- **Gap:** not built yet.

## The 75 scenarios

| # | Scenario | Status | Evidence |
|---|---|---|---|
| 01–02 | Entrance vs building | Pending | Reviewers record it in the audit; the grade `verified_building` covers both. Storing the entrance separately from the building is a gap (needs owner agreement on extra review work) |
| 03 | Wrong adjacent building | Changed | Second check "Not right: across the road" (`TestSecondCheck`); the audit counts it as wrong |
| 04–05 | Branches; same name across states | Proved | `TestLocatePilotMistakes` (annex), `TestLocateMoreAddressCases` (Harmony Hotel), `TestBranch` |
| 06 | Abuja/Suleja | Proved | `TestLocatePilotMistakes` |
| 07 | Same street in another state | Proved | `TestLocateMoreAddressCases`, `TestLocatePilotMistakes` |
| 08 | Landmark not the hotel | Proved | `TestLocateMoreAddressCases` (opposite Sheraton) |
| 09 | Old name | Proved | `TestLocatePilotMistakes` (Stadium Road → Ken Saro-Wiwa Road) |
| 10–11 | Street only; area centre | Proved | `TestStreetOnlyPositionIsNotAPlaceToGoTo`, `CheckPin` (town centre refused), contract grades |
| 12–13 | Missing address; ambiguous name | Proved | `TestLocateMoreAddressCases`, `TestLocateClasses` (conflict) |
| 14 | Sources disagree | Proved | `TestOvertureCloserLook`, `TestCompareOverture` |
| 15 | Second source derived from OSM | Changed (documented) | Overture Places says it has no OSM data (architecture §3); the evidence names each source; agreement is never proof |
| 16 | Source licence | Changed (documented) | Architecture §3. Foursquare-sourced records are Apache-2.0; owner decision pending |
| 17 | Malformed geometry | Changed | `TestOvertureSkipsBrokenGeometry`: a shape, half a point, no point or a point abroad is skipped. Before this fix, one shape (Polygon) line stopped the whole Overture run |
| 18–20 | Swapped, NaN/Inf, zero | Proved | `CheckPin`; `TestPlaceLinkOnceUnderRacesAndSaysHow`; `TestHotelSendsItsPlace` |
| 21 | Near the border | Proved (soft) | `CheckPin` says "outside Nigeria" and nothing is moved |
| 22 | Duplicate point | Proved | `TestOnePictureIsNotTwoHotels`, `TestFarApartDoublesNeedAPersonsWord`, `TestSameAddress` |
| 23 | Abstain when unsure | Proved | conflict and weak classes, `TestLocateClasses` |
| 24 | Bounded retrieval | Proved | candidate caps in `Locate`; `TestMapConsoleSpeed` |
| 25–29 | Candidate version, resume, repeat, cancel, dry run | Proved | `TestLocateRunAppliesSafelyAndUndoes`, `TestLocatePauseStopAndPilot`, `TestImportIsSafeToRepeat`, `TestInterruptedImportGoesOn` |
| 30–31 | Undo keeps reviewed pins; a missing source doesn't delete | Proved | `TestLocateRunAppliesSafelyAndUndoes`, `TestImportsUpdateAllButWhatAPersonSet` |
| 32–34 | Counts; state and town; unknown state | Proved | `TestEveryHotelHasOneOutcome`, `TestMapCountsAreas`, `TestAreasCountEveryPublicHotel`; the contract's `NoState` |
| 35–36 | Duplicate review; un-merge | Proved (review) / Gap (un-merge) | `TestFarApartDoublesNeedAPersonsWord`. Un-merge with redirects is not built |
| 37–39 | Lease, expiry, old screen | Proved, Changed | `TestPinDesk`, `TestADecisionOnAnOldScreenIsRefused`; second check refuses an old screen (`TestSecondCheck`) |
| 40–41 | Two people; third settles | Changed | `TestSecondCheck`, `TestSecondCheckInTheConsole` |
| 42 | Revoke with audit | Proved, Changed | `TestAPlacedHotelIsOnlyChangedOnPurpose`; contract revision on revoke (`TestLocationRecordContract`) |
| 43 | Search cache follows the revision | Changed (contract) | `Revision` changes on any change; wiring search to it is Agent C's part |
| 44 | Approved vs rejected | Proved | `TestOneApprovalForAHotel` |
| 45–49 | Link expired, reissued, token kept as a hash, replay, bad positions | Proved | `TestHotelSendsItsPlace`, `TestPlaceLinkOnceUnderRacesAndSaysHow`, `TestPlaceLinkPage` |
| 50–51 | Location refused; poor GPS | Proved (browser), Pending (phones) | the map page's accuracy handling; how the pin was placed is evidence (#195) |
| 52 | Typed or pasted link (SSRF) | Proved | `TestMapLinksAndNumbers`, `TestShortMapLinksAreOpened` (only known short-link hosts) |
| 53 | Lost answer | Proved | `TestPlaceLinkPage` (a used link says so) |
| 54–55 | Hotel identity; nothing published by itself | Proved | `TestHotelSendsItsPlace` (waits as "Sent by the hotel") |
| 56 | Report abuse | Proved | `TestReportsWaitForAPerson` (at most 20 open per hotel; nothing changes by itself) |
| 57 | Moved hotel | Changed | a moved pin's checks start again (`TestSecondCheck`) |
| 58–59 | Directions only to exact pins; no misleading centre | Proved | `TestStreetOnlyPositionIsNotAPlaceToGoTo`, `CheckPin` |
| 60–63 | Map bounds, cluster counts, tile revision, list fallback | Proved | `TestSlimTile`, `TestTileNumbersFollowTheFormat`, `TestOurMapIsServedAndKept`, `TestDamagedMapFallsBack`, `TestMapCountsAreas` |
| 64 | Credits | Proved (OSM), Pending (credits page) | `map.js` credit line; "Map data" section awaits the owner |
| 65 | Real phones | Pending | needs the owner's devices |
| 66–68 | 20k / 100k / 2 GB with the production driver | Pending | `TestMapConsoleSpeed` measured 11k and 20k with the test driver; the VPS run is the owner's approval |
| 69–72 | Pilot, 299+ audit, agreement, frozen holdout | Changed (tools), Pending (people) | `TestPilotSampleAndReport`, `TestCertificationCohortAndPrecision`, `TestClopperPearsonAgainstReference` |
| 73 | No data leaking | Proved | the contract holds no names or notes (`TestLocationRecordContract`); second-check rows hide the approver |
| 74 | Coverage counted apart from precision | Changed | architecture §2 |
| 75 | Owner sign-off | Pending | |

## What only the owner can do

1. **Approve the pilot.** Name two reviewers, approve reading the published
   list, and decide whether reviewers may call hotels.
2. **The certification audit.** After the pilot fixes, audit 299 or more
   checked building pins as a fresh sample.
3. **Older pins.** Keep showing them, or hide their directions until each is
   checked again (architecture §1).
4. **Map data credits.** Approve the "Map data" credits section, and decide
   how to handle Foursquare's Apache-2.0 notice.
5. **Server speed run.** Allow one read-only speed run on the VPS.

## Rolling back

- **#202:** only reads data. Reverting it changes no data.
- **This pull request:** adds the table `pin_checks` (migration 0016,
  append-only). Reverting the code leaves that table unused and harmless.
  Pins are never changed by a check.
