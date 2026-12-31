# Where hotels are: the trust rules (Agent D)

This page says what "exact", "street" and "not known" mean on ghms.ng, which
code decides it, what the sources allow, and what is still unproven. It
builds on [locate.md](locate.md) (how positions are found),
[map-pilot.md](map-pilot.md) (the reviews by people) and
[agent1-discovery-map-completion.md](agent1-discovery-map-completion.md).

Base: main `d5e559c`, 30 Dec 2026.

## 1. One rule for what is exact: the location contract (v1)

`guide.Store.LocationRecords(ctx, ids)` in `internal/guide/trust.go` gives
each hotel one grade. Search, "near me", the map and anything else that uses
positions should read it rather than work positions out again.

| Grade | When | Position given | Directions |
|---|---|---|---|
| `verified_building` | a person approved the position at the building, that one approval still matches the stored position, and the hotel has a street address | exact (6 decimals) | yes |
| `verified_street` | approved as the hotel's street, not its building | approximate only (3 decimals, about 100 m), for grouping and "about N km" | no: "call the hotel for directions" |
| `needs_audit` | a position is stored, but its approval doesn't back it up (older pins, two approvals, no address, or the address changed since it was approved) | none | no |
| `pending` | proposals wait for a person | none | no |
| `no_address` | no street address, so nothing can be approved yet | none | no |
| `unlocated` | nothing | none | no |
| `not_public` | draft, archived or registered hotel | none | no |

- **Same rule as the coverage screen.** The grade comes from the same query
  as the console's coverage screen (`outcomesSQL`), so a hotel's grade and
  the counts never disagree.
- **Labels.** `Label` gives each grade a sentence that is safe to show
  guests.
- **Revision.** `Revision` changes whenever anything in the record changes.
  A cache keyed on it can't keep a revoked or moved pin.
  `TestLocationRecordContract` checks a revoke, an archive, each grade, and
  that nothing private is given.
- **Size limit.** At most 500 hotels per call. A call reads only the hotels
  asked for (it read the whole directory before): 0.7 ms for one hotel and
  41 ms for 500, in a directory of 100,000 (p95, test driver).
- **For search (Agent 3).** Show a distance or directions only when `exact` is
  true. With `verified_street` say "about", and never open a map at the point.
  With any other grade there is no position: list the hotel under its town.
  `second_check` may be shown to staff, never to guests as a promise. Keep a
  copy only under its `revision`.
- **Versions.** A change that removes a field or changes what one means gets
  `ContractVersion` 2. Adding fields doesn't.
- **What it never holds.** No reviewer names, notes, phone numbers, link
  tokens or proposals' positions.

**Owner decision needed: older pins.** Some hotels have a position from
before approvals were recorded with evidence (`needs_audit`). Public pages
still show them as they did, because the rules say a pin isn't taken off the
public map without an agreed policy. The contract already treats them as not
exact. Choose one of these:
- **(a) Keep them** shown until each is checked again.
- **(b) Hide them.** Their directions buttons and exact distances go away
  until each is checked. This is safer; it is a one-line change in
  `public.go`, and nothing is deleted.

### A position is checked for an address

When the street or state of a record changes after its position was approved,
or a person moves the record to another town, `hotels.pin_stale` is set
(migration 0018). From then on:

- the contract says `needs_audit` and gives no position;
- the public page says "about" and gives no directions;
- the hotel is in **Map audit, Look again**;
- approving the same position again, with a reason, clears it, and the second
  check starts afresh.

Writing the same address another way (commas, full stops, spaces) changes
nothing. Neither does correcting how a town's name is spelled on all records.
Records changed before this update are not marked: nobody kept what they said.

## 2. What "99%" means, and how it is measured

- **Verified exact-pin precision.** This is the share of public
  `verified_building` pins that are on the right hotel: its entrance or
  building, within 25 m in towns, or inside the compound for a large site.
  - A pin on the hotel across the road, another branch, a street or a town
    centre is wrong, however close it is.
  - The claim "at least 99%" may be made only when the one-sided 95% lower
    bound (Clopper–Pearson) from an independent random sample is at least
    0.99.
  - With no wrong pins that needs **299** audited pins. With 1 wrong it
    needs 473, with 2 it needs 628, with 3 it needs 773, and with 5 it needs
    1,049 (`MinAuditForTarget`, checked against SciPy in
    `TestClopperPearsonAgainstReference`).
  - 200 of 200 right does **not** show 99%.
- **Strict counting.** In the figure the claim rests on, "unsure", a
  disagreement between reviewers, and a pin that wasn't reviewed all count
  as **not right**. The same figure leaving those out is shown beside it,
  never instead of it (`AuditPrecision`).
- **The audit is run in the console** (section 2b). The command below still
  draws and adds up spreadsheet files, for a trial or for people without an
  account, but only the console's audit can say that 99% holds.
- **Holdout, not tuning.** The 200-hotel pilot (`pilot-sample`) is for
  finding and fixing mistakes. The certification audit is a fresh holdout:
  ```bash
  hms locate pilot-sample -cohort exact -seed 7 -n 299 -exclude pilot-2026.csv -out audit.csv
  ```
  - It draws only `verified_building` pins and leaves out every hotel the
    pilot looked at.
  - It writes `audit.csv.manifest.txt` with the seed, the population and a
    fingerprint of the cohort.
  - `pilot-report -cohort exact -manifest audit.csv.manifest.txt` refuses to
    report if any pin in the cohort moved since the audit was drawn.
  - If fewer than 299 pins exist, audit them all and report the cohort as it
    is, without a 99% claim.
- **Coverage is a separate figure.** Coverage is `verified_building` hotels
  out of all public hotels. It is reported separately and is never traded
  for precision. Every public hotel is still counted once on the map and in
  the lists (the coverage screen), with or without a pin.
- **Street figures are separate too.** Street and area accuracy are their
  own figures and are never called exact.

## 2a. A second person checks every building pin

Console → Pin desk → **Second check** (`internal/guide/secondcheck.go`,
migration `0016_second_check.sql`).

- **Who sees which pin.** A reviewer sees one exact pin at a time: never one
  they approved, never one they already checked. The approver's name is not
  shown, nor how they knew: that would steer the second person. Only whoever
  settles a dispute sees what was said.
- **Order.** Hotels a guest reported as "the address or map is wrong" come
  first (from the existing guest reports), then disputed pins waiting for a
  third person, then the oldest.
- **Answers.** The checker answers "Right", "Not right" (with what they
  found, required) or "I can't tell".
- **What "Not right" does.** It never moves or hides the pin. A third person
  settles it, by agreeing or by correcting the pin through the usual review.
- **Old screens.** A check is refused if the pin changed since the screen was
  opened. Only checks made since the last approval count. (Until 31 December
  2026 a pin approved again kept its old checks.)
- **What the contract says.** It gives every building pin a `second_check`
  of `one_person`, `agreed` or `disputed`. The desk shows how many exact pins
  still rest on one person's word.
- **Tests.** `TestSecondCheck` covers the approver, an old screen, a
  dispute needing words, the third person, two people at once, a moved pin
  and the audit log. `TestSecondCheckInTheConsole` covers the permissions.
- **Not an audit.** The second check is part of the daily work. The 99%
  audit (section 2) is separate: a sample drawn by seed, judged against the
  ground.

## 2b. The audit in the console

Console → Hotel checker → **Map audit** (`internal/guide/mapaudit.go`,
migration `0018_map_audit.sql`). The database, not good intentions, keeps
these rules:

| Risk | What stops it |
|---|---|
| Drawing until a good sample comes up | The server picks the seed. The whole sample is written down at once and can't be changed or deleted. One that is given up stays in the list with the reason, and no claim can be made until another is finished |
| Changing the plan afterwards | How many, why, and how the people were chosen are written before the draw |
| Judging your own work | Nobody is given a position they approved, sent or checked before, and an answer from them is refused |
| Following the first person | The one who looks isn't told who placed it, from what source, or whether anyone looked before. Two look; a third looks when they differ, and isn't told so |
| Stopping while it looks good | How it goes isn't shown to anyone until it is finished |
| Forgiving what is unclear | "Can't tell", three different answers, and positions nobody looked at all count as not right |
| Dropping a pin that was moved meanwhile | It is judged where it was on the day of the draw |
| "Right" without proof | An answer names what it rests on (a visit, a call, a photo of the gate, the hotel's own page) and what was seen. Found more than 75 m away is not "right" |
| Quoting an old result | The claim ends after six months, when more than 5 in 100 exact positions are new since the draw, when the rules change, or when a later audit doesn't show it |

- **Who.** Anyone who may check hotels can look. Only a super administrator
  draws, finishes or gives up; finishing asks for the password again.
- **How many.** 299 allow none wrong, 473 one, 628 two, 773 three.
- **It needs three people** who placed none of the positions: with two, those
  they differ on stay open and count as not right.
- **The file** of a finished audit has every position and answer, with people
  as "Person 1, 2, 3", so someone else can add it up again.
- **What it can't know:** whether the people are real, honest and
  independent. The person who finishes it writes that down under their name.
- **By state** is shown, but one state has too few positions for a claim of
  its own. Town and country, and how much address there is, can be worked out
  from the file.

**Look again** lists checked positions with something against them: a changed
address, two hotels within 15 m, a place that doesn't fit the state, a second
person who disagrees, or a guest's report. It changes nothing.

**All hotels as a file** (also `hms locate inventory -out hotels.csv`) gives
every record its grade, and for a checked position its source, run, map and
date. No phones, no names of people, and no position nobody checked.

## 3. Sources and what their licences ask

| Source | Licence | What we do | Obligation |
|---|---|---|---|
| OpenStreetMap (Nigeria extract) | ODbL 1.0 | our own tiles and index, offline (`hms locate index`) | "© OpenStreetMap contributors" on the map: done in `map.js` |
| Overture Places | Most records CDLA-Permissive-2.0; records from Foursquare Apache-2.0 (since the 2025-09 release); AllThePlaces CC0-1.0 | proposals only, run offline from a downloaded file (`hms locate overture`, `compare`) | CDLA asks for no credit. Apache-2.0 asks for its licence text and a note of changes when the data itself is passed on. Whether a position a person checked and approved counts as passing the data on is an **owner and legal question**; until then, attribute "Overture Maps Foundation" with the map credits |
| Hotels' own links (T144) | the hotel sends it | proposals only, waiting as "Sent by the hotel" | consent shown on the page |

- **Overture is a separate source.** Overture's places theme says it holds no
  OpenStreetMap data, so it is a separate source from our map index for
  place names and points. A record found in both still counts as two
  sources, but agreement alone is never proof: a person approves.
- **What we never use.** No scraped map or search results, no paid
  geocoders, and no imagery we have no licence for.
- **Owner decision needed: credits page.** Add an "Map data" section beside
  "Photo credits" on the terms page:
  - © OpenStreetMap contributors (ODbL);
  - Overture Maps Foundation (CDLA-Permissive-2.0);
  - Foursquare-sourced records under Apache-2.0.

  The legal pages are only changed with your agreement.

## 4. Checks that already stand (and their tests)

| Guard | Where | Test |
|---|---|---|
| NaN, zero, swapped latitude and longitude, outside Nigeria, a town centre, far from the state, in a big town of another state | `CheckPin` | `TestHotelSendsItsPlace`, `TestPlaceLinkOnceUnderRacesAndSaysHow` |
| Abuja vs Suleja, the same street elsewhere, a landmark hotel, the same name in another state, missing state | `Locate` | `TestLocatePilotMistakes`, `TestLocateMoreAddressCases` |
| A candidate never overwrites an approved pin; an old screen can't decide | `DecidePins`, `versionSQL` | `TestAPlacedHotelIsOnlyChangedOnPurpose`, `TestADecisionOnAnOldScreenIsRefused`, `TestOneApprovalForAHotel` |
| One reviewer per hotel on the Pin desk | `pin_desk` | `TestPinDesk` |
| Run undo keeps reviewed pins; a dry run changes nothing | `hms locate apply -dry-run`, `undo` | `TestLocateRunAppliesSafelyAndUndoes`, `TestCompareOverture` |
| Every public hotel counted once | `outcomesSQL` | `TestEveryHotelHasOneOutcome`, `TestWaitingCountsHotelsOnce` |
| Exact distance only for building pins | `nearby.go` | `TestStreetOnlyPositionIsNotAPlaceToGoTo`, `TestNearWithoutPositions` |
| Map screens fast at 20,000 hotels | | `TestMapConsoleSpeed` (p95 under 125 ms with the test driver) |

| A position is only for the address it was checked for | trigger `hotels_pin_stale` | `TestACheckedPositionIsForItsAddress` |
| The audit's rules | `mapaudit.go`, triggers of 0018 | `TestAuditDraw`, `TestAuditLooksAreIndependent`, `TestAuditIsSettledAndCounted`, `TestTheClaimHoldsOnlyWhileItIsTrue`, `TestAuditByManyAtOnce`, `TestMapAuditInTheConsole` |

## 5. Not yet proven

- **No hotels checked by people yet.** The 200-hotel pilot and the 299-pin
  audit need the owner's reviewers. Until then there is **no measured
  precision**, and the site must not claim one.
- **Counts on the live server.** Live counts by grade need a read-only run
  on the server (the console's coverage screen shows them). They are not in
  this document because this workspace can't reach production data.
- **Speed with the production driver.** The production driver (pure-Go) on
  the server is unmeasured. Run `TestMapConsoleSpeed` there once.
- **Real phones.** No real Android or iPhone has been tested with hotel
  links or "near me".
