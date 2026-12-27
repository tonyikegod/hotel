# Phase 2, sprint 2: search by the guest's dates

**T162 · 27 December 2026.** Builds on [sprint 1](ghms-phase2-sprint1.md). Until now search took dates but could not say who had a room: the guest opened hotels one by one.

## 1. What a guest can do now

- Search by check-in, check-out, adults, children and number of rooms.
- See "Free on your dates", "Only 2 left" or "Sold out on your dates" on each hotel, and how many hotels have a room.
- Go straight to the next free day of a sold out hotel.
- Tick "Only hotels free on my dates".
- See the full price of the stay, taxes, weekends and seasons included, for the cheapest room that fits. For five guests where no room sleeps five, it prices two rooms.
- Compare the same stay up to three days earlier or later, each with its lowest price and how many hotels are free.
- See until when each stay can be cancelled for nothing, and filter by it.
- Filter by facilities and by paying online, and take off any filter with one tap.
- Change where, when and who in one bar at the top. On the map, pins show the price of the stay, and sold out hotels are grey.
- Report a problem with any listing from one form.

## 2. Problems found and closed

- **Price filters used the hotel's cheapest room**, even one too small for the party. With dates, they use the cheapest room or rooms the party can have.
- Sold out hotels could take the top places, featured ones too. They now come last when dates are given.

## 3. Files

`internal/hotel/open_nights.go` (the summary), `internal/cloud/free_rooms.go` (keeping it and using it), and changes in `directory.go`, `hotelpool.go`, `server.go`, `public.go`, the search page and `hotel.html`.

## 4. Decisions

- **In memory, not in a table.** Four bytes a booking plus a little per room. Nothing extra is written to disk. The price is reading each hotel once after a restart, for at most 200 ms in every 2 seconds.
- **Exact, not a count per day.** Counting free rooms a day would promise a three-night stay when a different room is free each night. The summary keeps each room's booked nights.
- **It can't accept a booking.** Only search reads it. Holding a room still goes to the hotel's own system.
- **Silence over guesses.** Not read yet, offline or closed: nothing is said about the dates.

## 5. Database changes

None.

## 6 and 7. Tests and results

- `TestOpenNightsAgreeWithAvailability` compares free rooms and the total in kobo with the hotel's own answer, for hundreds of random stays and four party sizes, through weekend prices, overlapping seasons, a tax that starts later, holds running out, guests staying over and rooms out of order.
- `TestSearchByDates` covers order, prices, parties, old or broken dates, a released room, and that no database is opened by a search.
- `TestDatedResultsAreSmall` keeps the busiest results page (24 hotels, dates and filters) under 54,000 bytes. Without dates the limit is still 50,000.
- `TestFreeRoomsBrowser` searches on a 360 px phone and a 1280 px computer, with no console errors or sideways scroll.

`gofmt`, `go vet` and `go test -race` pass here with the development SQLite driver. GitHub repeats them with the driver we ship.

## 8 to 10. Speed and memory

Measured in the build workspace (2 CPUs), not on the VPS. 2,000 listed hotels of 30 rooms, all in the searched state.

| One search | Time | Memory asked for |
|---|---|---|
| Before, no dates | 2.3 ms | 2.6 MB |
| Now, no dates | 1.8 ms | 3.3 MB |
| Now, with dates and full prices | 3.8 ms | 4.4 MB |
| Now, dates, 6 adults in 3 rooms | 4.6 ms | 4.4 MB |

Checking one hotel takes 0.4 µs. Reading one hotel again after a change takes 0.4 ms. The row of nearby days checks each hotel found seven more times; it is not in this table. These are single runs of each benchmark; the first two rows are within noise of each other. Memory held by the summaries on a full server was not measured.

## 11. Limits

- It only helps for hotels that take bookings here. On 27 December ghms.ng/find showed directory hotels only, so guests will see free rooms once hotels join and add rooms.
- Directory-only hotels have no rooms here, so nothing is said about them.
- "Nearest hotel to you" on the home page doesn't use dates yet.
- Not tried on the VPS or with real traffic.

## 12. Screens

| Phone | Computer | Filters |
|---|---|---|
| ![Results on a phone](design/shots/t162/search-dates-phone.webp) | ![Results on a computer](design/shots/t162/search-dates-computer.webp) | ![Filters on a phone](design/shots/t162/search-filters-phone.webp) |

## 13. Against others

The last review marked "availability across results" as missing beside Booking.com's date search. It is now there for hotels that take bookings here. No new comparison was run.

## 14. Next

Rest of sprint 2: map pins that follow the dates, landmarks and a Nigerian spelling test set. Then sprint 3: guests finding and changing their own bookings.

## 15. For the owner to decide

Nothing new.
