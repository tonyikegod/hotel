# Discovery and map truth: evidence (T233, 31 December 2026)

Base: main `4cdd867` (after #239, #245, #243, #244 and #246). Branch
`feature/T233-map-truth`.

**No 99% and no 9.8 is claimed.** Both need people: an audit of real positions,
and questions by people who don't work on search. Neither has been done. This
page says what was built, what was measured on made-up hotels, and what is
still missing.

## 1. What was checked first, and not done again

Natural language (#239), spelling and landmarks (#245), the audit of exact
positions (#241), the map's speed (#246), pin desk, second check, proposals
from our own map and Overture, the location contract, site maps and
structured data. Their documents still stand.

## 2. What is new

| Asked for | Done |
|---|---|
| Coverage with clear denominators, by state, LGA and town | Console → Map → **Numbers and lists of work**; `hms search truth`. Each number says what it is a part of. Records are not hotels: it also gives the fewest hotels there can be if every possible double is one |
| Lists of work | 14 lists, the most harmful to a guest first, with their number, a page and a file. `hms search work` |
| False precision refused | "The building" is refused when a position is rounded to about 100 m, is the middle of a town or area on our map, or was given to three or more hotels. It may still be approved as the street. Older ones are listed under **Look again** as "Not exact" |
| Unknown is never exact | A position nobody said is the building is now shown as "about", also when nothing at all was written down about it |
| Nigerian street names | "Dr. Nnamdi Azikwe Rd" finds "Nnamdi Azikiwe Road", also Murtala Mohammed/Muhammad, First/1st, Express Way, Bye Pass, Chief, Alhaji, Engr. "General Hospital Road" and "Hospital Road" stay two. It only finds proposals; a person approves |
| Search: a third set of questions | 124 harder ones, saved in Git before search was touched |
| Search: an independent test | `hms search people` reads questions by people, refuses a bad file, and says "99%" only when the numbers show it ([how](search-people.md)) |
| Map memory under change | Guests ask while hotels are hidden and moved: a hotel hidden before the question is never in the answer. Nonsense views are refused and not kept |

## 3. Search, on made-up hotels in real towns

| Set | n | First time | Now |
|---|---|---|---|
| Written before T210 | 390 | 288 | 390 |
| Second set | 60 | 53 | 59 |
| **Third set, before any fix** | 124 | **115, 92.7% (86.7 to 96.6)** | 123 |

The first score of the third set is the fair one. All three were written by
the program that works on search, so they say what it can read, not how often
guests are satisfied.

What the third set found, now put right:

| Typed | Before | Now |
|---|---|---|
| hotels in Owerri **for 10,000 naira** | read as **ten adults** | up to N10,000 |
| hotel in Ikeja for me and my wife | people not read | 2 adults |
| hotels in Onitsha not Asaba | Asaba's hotels | Onitsha's |
| hotel in Oyo town | the whole state | the town |
| where is the nearest hotel | looked for the words | offers "near me" |
| air-conditioned rooms in Sokoto | hotels without it | only those said to have it |
| A'Ibom, Bini | nothing | Akwa Ibom, Benin City |

Still wrong: "hotels in GRA" doesn't ask which town's GRA. "enugu hotels new
year" shows the New Year Hotel in Benin City first.

## 4. Speed

Test driver, two processors, made-up hotels, milliseconds on the server.

| | 20,000: first after a change | p50 | p95 | p99 | 100,000: first | p50 | p95 | p99 |
|---|---|---|---|---|---|---|---|---|
| Near me, busy city | 31 | 0.2 | 0.3 | 0.5 | 98 | 0.3 | 0.6 | 0.8 |
| Pins, a city | 0.7 | 0.3 | 0.7 | 0.8 | 0.6 | 0.4 | 0.6 | 1.0 |
| Numbers of the country | 25 | 0.1 | 0.1 | 0.3 | 151 | 0.1 | 0.2 | 0.2 |
| A place by its name | 9 | 0.03 | 0.1 | 9.6 | 16 | 0.03 | 0.1 | 11 |
| Hotels close to a place | 8 | 0.3 | 0.4 | 0.4 | 40 | 0.2 | 0.4 | 0.4 |
| Console: what we know | 380 | 0.1 | 0.5 | 1.3 | 2,206 | 0.1 | 0.2 | 0.3 |
| Console: pin desk, next | 25 | 24 | 33 | 45 | 122 | 120 | 170 | 196 |

The targets (search 150 ms, map 200 ms at p95) are met on this machine. The
first answer after any change to the directory is the slow one. "What we know"
is a page for staff, and with 100,000 hotels its first answer takes two
seconds. 

With the production driver on GitHub's machine, two processors
([run 52955735038](https://github.com/tonyikegod/hotel/actions/runs/52955735038)):

| | 20,000: first | p50 | p95 | p99 | 100,000: first | p50 | p95 | p99 |
|---|---|---|---|---|---|---|---|---|
| Near me, busy city | 43 | 0.3 | 0.5 | 3.2 | 166 | 0.3 | 0.9 | 1.5 |
| Pins, a city | 0.6 | 0.4 | 0.8 | 1.0 | 0.8 | 0.5 | 1.0 | 1.1 |
| Numbers of the country | 29 | 0.1 | 0.1 | 0.2 | 212 | 0.1 | 0.1 | 0.2 |
| Hotels close to a place | 8 | 0.2 | 0.3 | 0.3 | 42 | 0.3 | 0.3 | 0.4 |
| Console: what we know | 419 | 0.1 | 0.1 | 0.4 | 2,371 | 0.1 | 0.1 | 0.3 |
| Console: audits | 140 | 0.1 | 0.2 | 0.4 | 303 | 0.1 | 0.1 | 0.4 |
| Console: pin desk, next | 44 | 43 | 44 | 47 | 217 | 214 | 215 | 216 |

A results page for a written question: p50 1.8, p95 3.8, p99 6.2 ms with 20,000
hotels.

What is kept is bounded: 200 answers of the directory, 500 of the map, and
about 24 bytes a placed hotel. None is named by a guest's position.

## 5. What only people can do

| | State | What is ready |
|---|---|---|
| **Pilot**, 200 hotels over the states and grades | **BLOCKED**: needs reviewers | [map-pilot.md](map-pilot.md): the draw, the form, the sums |
| **Audit** of exact positions, for "99%" | **BLOCKED**: needs 299 checked buildings and three independent people | Console → Checker and audit → Map audit. 299 allow none wrong; the lower bound must be 0.99; unclear counts as wrong; it ends after six months or when positions change |
| **Search** judged by people | **BLOCKED**: needs two or more writers, 300 questions or more | [search-people.md](search-people.md) |
| Real numbers by state | needs the owner's yes to read them | the new screen shows them as soon as it is live |
| Phones, slow networks, Safari, Firefox, screen reader | not done | only Chromium was used |
| Search Console | needs the owner's export | the site map's own tests pass; indexing can't be seen from here |
| Older positions no approval stands behind | the owner decides: keep showing them, say "about", or hide them | they are the second list of work |

### Seen on ghms.ng after it went live (T234)

Looked at as a guest, without signing in, 31 December 2026, 14:38 Lagos time.

- **No hotel in Nigeria has a checked position on the public map.** The whole
  country's view has numbers and no pin. So no distance can be given anywhere,
  and "near me" and "close to a place" go by address. The pin desk comes before
  the audit: there is nothing to audit yet.
- The place finder didn't know "Murtala Muhammed", because the map writes
  "Mohammed", and offered eight places called just "Market". Both put right.
- At least four hotels in Ikeja give one and the same address, 5 Henry Adefowope
  Crescent, probably that of the site they were listed on. There is now a list
  of work for three or more hotels at one address.

## 6. Tests

`TestWhatWeKnow`, `TestAPointThatIsNoBuilding`, `TestPeopleJudgeSearch`,
`TestLaterQuestions`, `TestOneStreetManySpellings`, `TestLocateClasses`,
`TestMapWhileTheDirectoryChanges` (race checker), `TestMapViewsThatMakeNoSense`.
Browser: `tools/uicheck/console.py`, `tools/uicheck/map_view.py`.

Some tests used positions such as 6.600000, 3.350000. Those are now refused as
a building, so the made-up hotels were moved by a few metres. No check was
loosened.

## 7. Going live and going back

One append-only migration (0020, an index). Nothing in a record changes, and no
approved position is moved or hidden. Going back is running the version before.
