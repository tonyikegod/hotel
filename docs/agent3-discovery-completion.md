# Agent 3: search that reads a sentence (T210)

Base: main `73fe327`, 31 December 2026. Branch `feature/T210-national-search`.
How search is judged: [discovery-quality-standard.md](discovery-quality-standard.md).

**No claim of 99% or 9.8 is made.** Every score here is from made-up hotels in
real towns and from questions written by the same hand as the search.

## What changed for a guest

| Somebody types | Before | Now |
|---|---|---|
| hotels in Aba under 20k | an empty page | Aba's hotels, "Up to ₦19,999" as a filter, and "We don’t know these hotels’ prices" |
| hotels in Abuja 5-8 jan | dates not read | 5 to 8 January filled in |
| hotels in Akure for 3 nights | not read | no date is made up: "Choose your check-in day" |
| hotels in Suleja, Abuja | an empty page | Suleja's hotels, "Suleja is in Niger, not Abuja (FCT)" |
| hotel wey get light for Warri | "Light House Hotel" in Calabar | Warri's hotels said to have power backup |
| hotels in Aba with spa | not read | Aba's hotels, "Hotels here don’t say whether they have a spa" |
| hotels close to UNN Nsukka | hotels in other states | "Nothing for “unn”", then hotels in Nsukka |
| Two Nights Inn | that hotel | that hotel: a real name is never taken apart |

Each result also says why it is there ("“Royal” is in its name", "Its address
names Warri", "Said to have a swimming pool"). The price and rating filters
are hidden while no hotel that takes bookings has a price or a rating.

## Scores

Questions right on the real page, 8,000 hotels (95% interval, both sides):

| Set | Before | After |
|---|---|---|
| For finding faults (218) | 158, 72.5% (66.0 to 78.3) | 218, 100% (98.3 to 100) |
| Only counted (172) | 130, 75.6% (68.5 to 81.8) | 172, 100% (97.9 to 100) |
| **Second set, asked once, before any fix (60)** | – | **53, 88.3% (77.4 to 95.2)** |
| The same after putting it right | – | 59 |

The second set is the fairest guess at how search does on wording it has not
met. The "only counted" half was scored about ten times while search was worked
on, so its 100% flatters.

Paired: of the 390, 102 went from wrong to right and none from right to wrong.
The one still wrong in the second set is "enugu hotels new year", which shows
the New Year Hotel in Benin City above Enugu's.

| Kind (both halves) | n | Before | After |
|---|---|---|---|
| State | 42 | 40 | 42 |
| Town | 78 | 76 | 78 |
| Part of a town | 30 | 30 | 30 |
| Road and wrong-state traps | 20 | 12 | 20 |
| Two places, one name | 9 | 6 | 9 |
| Spelt wrong | 22 | 22 | 22 |
| As people talk | 36 | 22 | 36 |
| Facilities | 31 | 25 | 31 |
| Money | 20 | 1 | 20 |
| Dates | 28 | 8 | 28 |
| People and rooms | 12 | 3 | 12 |
| All at once | 10 | 1 | 10 |
| Near me | 10 | 5 | 10 |
| Names with such words | 32 | 28 | 32 |
| Nothing to find | 10 | 9 | 10 |

The older sealed test (6,238 questions made from the directory) stays where it
was: 100% first for names, short names and typos, 157 of 158 for shared names,
no hotel of another state, none without the facility.

## Speed

Whole page with its redirect, the 390 questions, this machine, test driver:

| Hotels | p50 | p95 | p99 | Memory for search | Making it again |
|---|---|---|---|---|---|
| 8,000 | 2.0 ms | 3.4 ms | 4.4 ms | 3.2 MB | 83 ms |
| 20,000 | 2.1 ms | 3.8 ms | 7.5 ms | 7.2 MB | 0.22 s |
| 100,000 | 3.3 ms | 6.8 ms | 23.6 ms | 32.4 MB | 1.2 s |

The slowest single search is a long paste of common words: p95 21 ms at
20,000 hotels, 87 ms at 100,000. The production driver is slower; the "Search
check" workflow measures it.

## How it works

- `internal/guide/trip.go` takes dates, people, rooms and money out of a
  question wherever they stand. What is half said is kept and shown back.
- `internal/guide/plan.go` reads the place, what the hotel must have, and
  ordinary words that say nothing ("abeg", "prices").
- `internal/guide/reasons.go` works out the reasons from the record, not from
  the points. `TestReasonsAreTrue` checks each one against the record.
- `internal/cloud/trip_query.go` turns it into the form's own fields, so the
  guest sees and can change everything, and a shared link shows the same dates.
- Fixed rules only: no model, no outside service, no new dependency, **no
  database change**. Going back is running the version before.

**The index is made again whole, not piece by piece.** At 83 ms for 8,000
hotels a second way of updating it would only add ways to be wrong. It is
swapped in one step, the last good one answers meanwhile or if making it fails
(`TestSearchKeepsAnsweringWhenTheDirectoryCannotBeRead`), and hotels shown are
always read from the database as public now.

## For the owner: what the directory has and lacks

Both only read. Run them on the server:

```bash
sudo -u hms hms search coverage -data /var/lib/hms            # by state; -towns by town
sudo -u hms hms search doubts -data /var/lib/hms > doubts.csv # addresses that name another state, broken letters
```

`doubts` changes nothing: a person decides. It is made to catch records like
one on ghms.ng under Aba, Abia, whose road is in Eket.

## What could go wrong, and what stops it

| Risk | Guard |
|---|---|
| A made-up date or a sold room | No day, no dates. Rooms come from the hotel's own system as before; `TestQuestionInWordsLeadsToTheBooking`, `TestSearchNeverSaysFreeFromAnOldCopy` |
| A hotel's name read as a date or price | Names in the directory and of hotels that take bookings are protected; 32 questions and `TestTripKeepsNames` |
| A page that sends its visitor round in circles | What isn't understood fills in nothing; `FuzzReadTrip`, 85,000 random texts |
| Long or hostile text | 240 letters, 16 words, patterns that can't run away (RE2) |
| A town guessed wrong | Only when more hotels give it as their town than the named state has under that name; and the page says so |
| Where a guest is | Nothing new is read or kept; "near me" still waits for a tap |

## The brief, point by point

| Asked | State |
|---|---|
| Inventory by state, town, address, age, photos, doubles, bookable | Built; **its real numbers need one run on the server** |
| Source and history of each field | Partial, as before: imports, contacts, pins, photos and publishing have it; name, town and facilities have only the source |
| Places, old names, Aba and Aba Road, Abuja and Suleja | Done. Two old states (Bendel, Gongola) are asked about |
| Landmarks | Partial: only when an address names one. Distance from a landmark needs Agent 4's places |
| Dates, guests, nights, budget, facilities, "near me" | Done |
| Reasons, unknown apart from no, directory apart from bookable | Done |
| 300 questions by people, judged by someone else | **Blocked**: people |
| Suggestions, keyboard, no JavaScript, 320 px, text at twice the size | Checked in Chromium, seven widths; no fault under the WCAG rules a program can check |
| Safari, Firefox, screen reader, real phones, slow network | **Blocked**: not available here |
| Booking path from question to last room sold | New test; the rest is covered by the tests in the [gap register](guest-experience-gap-register.md) |
| Second look at reviews | Still off, on purpose |
| Search pages for Google | Unchanged: a search is never offered to Google; no request was sent |
| Search Console export, 2 GB mixed load, a real hotel | **Blocked**: the owner |

## What is left, and who

1. **Owner, one minute each:** the two commands above and
   `hms search check -data /var/lib/hms -part holdout`.
2. **Two people who don't work on search:** 300 searches in their own words
   with the hotel they meant.
3. **Agent 4:** landmarks with a checked place, so "near the airport" can be
   answered by distance.
4. **Agent on #237:** it changes how result cards are read. It merges with this
   without a conflict; run `TestQuestions` after both are in.
