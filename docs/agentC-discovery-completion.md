# Agent C: hotel search (T187)

Base: main `d5e559c`, 30 December 2026. Branch `feature/agentC-discovery`.
How search is judged: [discovery-quality-standard.md](discovery-quality-standard.md),
written and frozen before search was changed.

**No claim of 99% on real hotels is made here.** The scores below are from
made-up hotels in real towns, written by the same hand as the search. They
prove the code does what it should. The real number needs the two steps under
"What is left".

## What was wrong on ghms.ng, and is put right

Seen on the live site on 30 December, as an ordinary visitor:

| Search | Before | Now (same names, in a test) |
|---|---|---|
| hotels in Aba | first: Makurdi, Ibadan (twice). Also Jalingo, Calabar, Abakaliki | only hotels in Aba, Abia; not "Aba Road" in Port Harcourt |
| Eko Hotel | Eko Hotel, then hotels in Ekorinim, Calabar | Eko Hotel, Eko Premier Hotel |
| hotels with swimming pool in Enugu | "No hotel matches all of that" | those said to have a pool, and how many don't say |
| Royal Hotel | "Abuja Royal Suites" first | Royal Hotel first, and the places to choose from |

**A second fault, found in the code and proved with a test.** A hotel with
its own PC counts as online as soon as it calls in. If it had sold rooms at
the desk while its internet was off, or its records could not be sent, search
could still show those rooms as free. The hotel's own system would have
refused the booking, so no room was sold twice, but the guest was told
something untrue. The hotel PC now says with each call how far its records go,
and until our copy has them all nothing is said about its rooms.

## How it works

- `internal/guide/plan.go` reads the question: the place, what the hotel must
  have, the words left. Fixed rules, no model, nothing outside the server.
- `internal/guide/finder.go` keeps every public hotel's words and towns in
  memory (3 MB for 8,000 hotels). It is made again when something public
  changes. Hotels shown are still read from the database as public now.
- `internal/guide/ranking.go` gives points: the whole name, the name without
  "hotel" and "suites", words in the name, the town, the address. No hotel can
  pay for a place. `hms search why -q "…"` prints the points.
- It replaces the search queries that were there. There is one search, not two.
  The public API (`/api/directory/hotels`) still pages with marks as before.
- Hotels that take bookings are read by the same rules. A featured hotel no
  longer comes before the hotel whose name was typed.

**No database change.** Going back is running the version before.
The hotel PC's new message is one optional value in its call: an older PC works
as before (its rooms are then judged as today), and a newer PC works with an
older server.

## What visitors see

The look stays. Changed:

- The heading says how the search was read: "Hotels in Aba, Abia".
- One name in several places: the places as buttons. Nothing is guessed.
- "Lagos Kano", or a town and another state in the filter: the page asks which.
- "Nothing for “crystal park” in Kano State. These are the closest."
- "1 more hotel here doesn't say" beside a facility: not known isn't "no".
- If the search itself fails, it says so, and not "check the spelling".
- On phones, after a search, dates and guests fold to one line, so the first
  hotel shows without scrolling. Without JavaScript all fields show.
- A position right only to the street says "about". Under 100 m says so.

## Scores

Made-up directory of 8,000 hotels. Share right, first (at least, 95% sure).
Holdout was run once at the start and once at the end.

| Question | n | Holdout before | Holdout now |
|---|---|---|---|
| Name and town | 1,500 | 99.1% (98.5%) | 100% (99.8%) |
| Name | 1,500 | 98.4% (97.8%) | 100% (99.8%) |
| Short name | 1,500 | 96.3% (95.4%) | 100% (99.8%) |
| Typo | 1,500 | 95.3% (94.3%) | 100% (99.8%); dev 99.9% |
| Shared name: all of them first | 158 | 69.6% (63.0%) | 99.4% (97.0%) |
| Place: whole page right | 40 | 80.0% (66.8%) | 100% (92.8%) |
| Facility: whole page right | 40 | 0% | 100% (92.8%) |
| Answers in another state | place + facility | 74 | 0 |
| Answers without the facility | 40 | 266 | 0 |
| nDCG@10, place / facility | 40 / 40 | 0.933 / 0.231 | 1.000 / 1.000 |

40 places are too few to say 99% (299 are needed). The grades for nDCG follow
a rule (right town and facility, or only the state); no people judged them.

## Speed

This workspace: 2 vCPU, cgo test driver. 40 runs each, p95 in ms, one page of
24 hotels. The driver we ship is measured by GitHub's run (see the pull request).

| Hotels | Name | Common word | Place | Place + facility | Two typos | 100-letter paste | Memory | Made again in |
|---|---|---|---|---|---|---|---|---|
| 8,000 | 0.8 | 3.0 | 0.8 | 0.8 | 1.2 | 10 | 3 MB | 0.12 s |
| 20,000 | 0.4 | 4.8 | 1.0 | 0.8 | 2.0 | 33 | 7 MB | 0.43 s |
| 50,000 | 3.9 | 12 | 3.4 | 2.2 | 11 | 88 | 17 MB | 1.0 s |
| 100,000 | 6.2 | 28 | 7.1 | 4.0 | 15 | 184 | 32 MB | 2.5 s |

Before, at 50,000: common word 17, place and facility 153, two typos 105,
paste 146. When making it again takes over 0.15 s, the last one answers while
a new one is made, at most a tenth of the time.

## The brief's catalogue

| Cases | Proof |
|---|---|
| 1–9, 11, 12, 14–16 names, aliases, typos, states, places, facilities | `TestSearchFindsWhatWasMeant`, `TestSearchSaysWhatItCannotKnow` |
| 10, 13, 22 odd input, bounded work, injection | `FuzzSearch` (1 minute, 197,000 inputs), `TestFindPageSaysHowItWasRead` |
| 17, 18 canonical, unpublished | `TestOldIndexShowsNoHotelTakenDown`, `TestSuggestionsShowOnlyPublicHotels`, `TestTownsHaveTheirOwnPages` |
| 19, 20, 53 revision, interrupted remake, many at once | `TestOldIndexShowsNoHotelTakenDown`, `TestSearchWhileTheDirectoryChanges` (race checker). It is only in memory, so a crash leaves nothing half made |
| 21, 34 pages | `TestSearchPagesNeitherRepeatNorSkip`. While the directory changes between two pages, a hotel can still move |
| 23, 26, 60, 62 keyboard, no script, widths | `tools/uicheck/find_hotels.py`: Chromium, 320 to 1920 px |
| 24, 25, 27–33, 58 location | Already there: `TestNearIsInTrueOrderInEightCities`, `TestNearWithoutPositions`, `TestStreetOnlyPositionIsNotAPlaceToGoTo`, `TestNearbyLooksByItself` |
| 35–42, 45, 47–51 booking truth | Already there: `TestSearchByDates`, `TestOpenNightsAgreeWithAvailability` (random stays against the hotel's own answer), the money and booking tests |
| 43, 44 out of date, failure | new `TestSearchNeverSaysFreeFromAnOldCopy`, `TestHubKnowsWhenOurCopyIsBehind`, `TestFindPageSaysWhenItCannotSearch` |
| 46 room move | Pull request 198 has its own tests. This branch does not touch its files' rules |
| 54 100,000 hotels | the table above |
| 59 rate limit; 63–65 site map, canonical, schema | Already there, still passing |
| 66–68 sealed tests | the scores above, made-up hotels only |

## Position contract (with Agent D)

Agent D's contract v1 (`guide.LocationRecords`, pull request 202) isn't in
main yet, so this branch doesn't use it. Both merge without a conflict and
their tests pass together. Until then search reads what the public pages read:
an approved position with `pin_precision`. A proposal is never read, a street
says "about", and directions go only to a `building`. Once 202 is merged,
`cardCols` and `Spots` should read the grade. What to do with older pins
(`needs_audit`) is the owner's decision, set out in Agent D's document.

## Not done, said plainly

- **Real Android and iPhone, Firefox and Safari**: not available here.
- **24 hours and 30 days** of answers (cases 55–57, 70), and the 2 GB machine:
  need the staging server and the live site.
- **Neighbourhoods as places**: "hotels in Bodija" finds the word in addresses.
  Only towns the directory uses are places. A list of areas needs D's data.
- "Cheap" is ignored: we know no prices of directory hotels, so sorting them by
  price would be made up.

## What is left, and who

1. **Owner:** merge or not. A merge goes live.
2. **Owner:** after that, on the server, 1 minute, reads only:
   `sudo -u hms hms search check -data /var/lib/hms -part holdout`
   It prints the same table for the 7,998 real hotels.
3. **Two people who know hotels:** about 300 searches in their own words, in a
   CSV (`question,hotel`), then the same command with `-file people.csv`.
4. The first hotel that takes bookings, for free-room truth in real use.
