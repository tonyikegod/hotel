# Phase 2, sprint 1: several rooms in one online booking

**T160 · 27 December 2026.** Sprint 1 of the Phase 2 instructions is correctness: close the multi-room gap named in [the last review](ghms-engineering-2026-12-27.md), without letting a guest end up with part of a booking or a payment on the wrong bill.

## 1. What a guest can do now

- Book 2 to 5 rooms, the same kind or different kinds, for the same dates.
- Set adults and children for each room, see each room's price, the taxes, one total and the cancellation rule.
- Pay once online, or at the hotel. One code (`GR-…`), one receipt, one request to cancel, one review invitation.
- See each kind of room with its photo, bed, features and how many are left.
- Name who stays in each room, say when they will arrive and ask the hotel for something. The front desk reads it on the group and in the new-booking notice.
- Open the price of each night, with weekends and seasons, and each tax by name.
- See the exact day and hour free cancellation ends.
- After booking: add the stay to a phone's calendar, get directions, tell the others on WhatsApp (without the code), and open the booking again.
- A party too big for any room is offered a ready-made split.

## 2. Problems found and closed

| Risk | What happens now |
|---|---|
| One of the rooms is gone | Nothing is held. The page says which kind ran out and keeps the guest's details. |
| The price changed since the page was opened | Refused; the guest reviews the new total. |
| The form is sent twice | The same booking comes back. Online, a second payment is refused. |
| Paystack reports the charge several times | One payment, shared once over the bills. |
| Paid after the hold ran out | All rooms are confirmed if all are still free (a room may move to another of its kind). Otherwise none, and the payment shows as owed back. |
| Too little paid, or the wrong currency | Nothing is confirmed. |
| An older hotel PC | Refuses before anything is held or paid. |
| Hotel offline | Booking is paused. Nothing is queued. |

## 3. Files

`internal/hotel/rooms_together.go` (hold, confirm, release, the joined-up bill), `internal/cloud/rooms_together.go` and `templates/rooms.html` (the pages), `internal/link/link.go` and `internal/edge/link.go` (the call `hold_rooms`), and small changes where a guest's code is looked up: receipts, front desk card, cancellation requests, reviews, owner search and payment return.

## 4. Decisions

- **Rooms booked together are an ordinary group.** Front desk, bills, reports and replication needed no new idea.
- **The hotel decides.** Prices and free rooms on the page come from the VPS copy and only help the guest choose.
- **No script on the page.** Each change sends the form again. If a guest changes a room but not the price, the page's styles hide the booking form until they press "Update rooms and price".
- **Requests travel in the group's notes**, so no column was added.
- **No bank transfer for several rooms.** A transfer waits for the hotel to see it, which would hold up to five rooms for hours. The owner can decide otherwise.

## 5. Database changes

None. No new table or column.

## 6 and 7. Tests and results

New: `internal/hotel/rooms_together_test.go` (all or none, paid late, the VPS copy, 24 guests racing for the same rooms), `internal/e2e/rooms_together_test.go` (prices and refusals, pay at hotel, pay online with replays, hotel PC old, updated and offline), and a browser test on a 360 px phone and a 1280 px computer.

`gofmt`, `go vet` and `go test -race ./...` pass here with the development SQLite driver. GitHub repeats them with the driver we ship. Paystack was a local stand-in; no real card was charged.

## 8 to 10. Speed and memory

Measured in the build workspace (2 CPUs), not on the VPS.

| | Result |
|---|---|
| Hold three rooms and release them, 60-room hotel, written to disk | median 3.8 ms, 141 KB allocated |
| `/rooms` page | 12.8 KB; p50 0.6 ms, p95 1.0 ms |
| Hotel page, same test hotel | 24.7 KB; p50 1.0 ms, p95 1.5 ms |

There is no "before" for the new pages. No timers, caches or background work were added, so idle CPU and memory were not measured again.

## 11. Limits

- All rooms share the same dates. Different dates need separate bookings.
- The booking API (`/api/book`) still takes one room.
- Not tried with a real Paystack account, a real hotel PC or a real phone.

## 12. Screens

| Phone | A room that can't be had | Computer |
|---|---|---|
| ![Choosing two rooms on a phone](design/shots/t160/rooms-book-phone.webp) | ![A sold-out choice](design/shots/t160/rooms-problem-phone.webp) | ![Choosing two rooms on a computer](design/shots/t160/rooms-book-computer.webp) |

## 13. Against others

The last review recorded that Booking.com's search asks for a number of rooms and GHMS did not take several. A guest can now book several here. No new comparison was run.

## 14. Next

Sprint 2: show which hotels have a free room for the guest's dates in search results.

## 15. For the owner to decide

1. Should bank transfer be offered for several rooms, and for how long should the rooms wait?
2. Is five rooms the right limit online?
