# Map speed and precision (T232, 31 December 2026)

What was asked: the map should answer much faster, and say more precisely where things are.

## What a guest feels

Middle of five runs in headless Chrome as a 390 px phone, on a line with 150 ms there and back and a processor slowed four times. 20,000 made-up hotels. Before is main of the same day.

| | Before | After |
|---|---|---|
| From the tap on "Show map" to the first hotels on it | 1.11 s | 0.85 s |
| From the tap on "+" to the closer view's own hotels | 0.49 s | 0.31 s |
| Questions to the server for three small moves of the map | 6 | 1 |
| Going back to a view seen in the last five minutes | asks again | asks nothing |

A quarter of a second of the 0.31 is the map's own glide, so there is little left to win there. Opening is now mostly the download and start of the map's code (about 85 KB packed).

How: `GET /api/directory/view` gives numbers and pins in one answer. A view is asked for in whole steps, a little bigger than the screen, so small moves need nothing. The question goes out while the code is still loading, and while the map still glides. Marks that stay are not drawn again, so nothing blinks. An opened hotel no longer closes by itself when the map moves to fit it, as it could before.

## What the server does

Middle of 60 different questions, in milliseconds, without the network. Two processors, local SQLite driver.

| | 20,000: before | after | 100,000: before | after |
|---|---|---|---|---|
| Hotels near me, busy city | 9.87 | 0.22 | 45.3 | 0.25 |
| Hotels near me, quiet town | 1.37 | 0.21 | 4.5 | 0.18 |
| Pins, a city | 1.25 | 0.30 | 3.0 | 0.41 |
| Pins, streets | 1.10 | 0.53 | 1.05 | 0.34 |
| Console: positions | 73.0 | 0.14 | 363 | 0.14 |
| Console: finder | 38.1 | 0.18 | 197 | 0.17 |
| Console: coverage | 43.3 | 0.15 | 230 | 0.17 |
| Console: hotels of one grade | 48.8 | 0.31 | 268 | 0.29 |
| Console: doubts | 17.9 | 0.03 | 102 | 0.04 |
| Console: audits | 174.8 | 0.07 | 321 | 0.07 |
| Console: pin desk, next hotel | 33.6 | 22.4 | 180 | 112 |
| Console: second check, next | 14.3 | 9.4 | 55.9 | 53.1 |

**The first question after a change to the directory works the answer out again.** With 20,000 hotels that is 24 ms for "near me", 24 ms for the country's numbers, 38 ms for positions and 125 ms for audits; with 100,000 it is 97, 136, 186 and 209 ms (hotels of one grade: 481 ms). While an import or the finder writes all the time, the console is about as fast as before.

How: every checked position is kept in memory by squares of about 2 km (`internal/guide/spots.go`, about 24 bytes a hotel). Answers that need a look at every hotel are kept until the file changes (`internal/guide/kept.go`). SQLite's own `data_version` says whether it did, also when another program wrote, so a hidden hotel or a pin taken back is gone at the next question. At most 200 answers are kept, and none is named by a guest's position.

## More precise

- **Street or building.** A position that is right only to the street has a paler pin, and says "The pin shows its street, not the exact building".
- **A scale in metres** on the map.
- **Hotels close to a place.** Type an airport, a university, a market or an area above the map: the five closest hotels with a checked position, with the straight-line distance, "about" where only the street is known. It uses our own map file, no outside service. Other spellings are understood ("Murtala Muhammed"). Where no hotel has a checked position yet, which was all of Nigeria on 31 December 2026, it lists hotels whose address names that area, and says it can't give a distance (T234).
- **Groups stay the same while the map moves**: they no longer depend on the edges of the screen.
- The address of a map question says less about where a guest looks than before: whole steps, the same for everyone.

## What isn't shown by this

- These are made-up hotels in a laboratory, not ghms.ng on Nigerian networks or on real phones. Safari, Firefox and a screen reader weren't used.
- Speed does not make a position right. How many exact pins are right is known only from a finished audit in the console (T220).
- A place is found by the name on OpenStreetMap; other names for it aren't known. Distances are straight lines, not roads.

## To repeat

```
HMS_MAPSPEED=20000 go test -run TestMapSpeed -v ./internal/cloud
HMS_MAPSPEED=20000 HMS_MAPSERVE=localhost:8090 go test -timeout 1h -run TestMapSpeed ./internal/cloud &
python3 tools/uicheck/map_view.py http://localhost:8090
```

Tests: `TestKeptAnswersFollowTheFile`, `TestSpotsAreTheRecords` (memory against the records, also after a change), `TestGroupsDoNotChangeWithTheView`, `TestFindPlace`, `TestMapViewIsOneAnswer`.
