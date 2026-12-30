# Changing room during a stay, from a date (T176, the rest of T64)

**Status: built, 30 December 2026.** `internal/hotel/room_moves.go`, `staychanges.go`, hotel migration 0042.

What was decided while building:

- **The bill.** No new price rule was made. The desk chooses each time between the three choices the app already had, now for the nights after the move: keep what the guest pays (chosen unless changed), the price list, or a special price. The nights before keep their share of the stay's cost. No bill line is touched: the stay's room charge changes as it does today, and the change is kept in its history. If the owner later wants one fixed rule, it is a setting on top of this.
- **Segments cover the whole stay.** A stay that moves has a row in `booking_rooms` for all its nights; one that doesn't has none. The view `stay_rooms` gives every stay's rooms and nights, and availability, the calendar, travel-site calendars, search and the room figures read it.
- **Rows are marked dropped, not deleted**, so the copy on the VPS and a restore follow.
- **A planned move is done by a person.** On the day, Home and the room board say so, and "Move now" does it. Until then the guest counts as in the old room. If it is done late, the nights slept count where the guest was.
- **A room change without a date** for a guest who is in now also keeps the past nights in the old room.
- **Not in this version:** one booking swapping rooms with another in one step; the two rooms on printed bills and PDFs, which name the room the guest is in now.

Proof: `room_moves_test.go` (the scenarios of section 5, and 3,200 random actions after each of which no night is sold twice and every stay has one room each night), and `tools/uicheck/room_move.py`, which presses through it. With 20,000 stays, a list of free rooms takes 0.6 ms.

## 1. What the hotel asked for

A guest in room 101 from 1 to 6 March moves to room 205 on 4 March: a leak,
an upgrade, or a longer stay that 101 can't take. It stays **one booking and
one bill**. The first three nights stay in 101's history and housekeeping;
the last two are 205's.

## 2. What the system does today

`ChangeStay` (`internal/hotel/staychanges.go`) moves the **whole** booking to
the new room: every night, past ones too. The history row (`stay_changes`)
says it happened, but occupancy, cleaning and reports for the nights already
slept now name the new room. A front desk that wants the history right has to
check the guest out and book again, which makes two bills.

## 3. The design

**Segments.** A new append-only table, `booking_rooms(id, booking_id,
room_id, from_date, to_date, created_at, by_name, reason)`: which room the
booking had for which nights. A booking that never moves has no rows, so
nothing changes for the thousands of stays already there. `bookings.room_id`
stays the room the guest is in now (or will be in), so every screen that
shows "the room" keeps working.

**Availability.** The one rule that must not break is "no double booking"
(AGENTS rule 3). A room is taken on a night if a live booking holds it on that
night: through `bookings.room_id` for the nights after its last segment, or
through a segment. The check runs inside the same `h.write` transaction as the
move, as today. `OpenNights` (search, T162) learns segments the same way.

**The move.** `MoveFrom(ref, date, newRoomID, reason, by)`: only for a
confirmed or checked-in stay; `date` after check-in and before check-out; the
new room free from `date` to check-out; one transaction writes the segment for
the old room (check-in to `date`), sets `bookings.room_id`, writes
`stay_changes`, and calls `logChange` for both tables.

**Replication.** `booking_rooms` goes into `replicated` and into
`replicatedOrder` after `bookings` (AGENTS rule 4). No secrets in it.

**Housekeeping and power.** On the move date the old room becomes "to clean"
when the guest leaves it, and the new one is the guest's. Room power follows
`bookings.room_id` from the move date. A room that isn't clean needs the
existing manager override (T102).

**Reports.** Occupancy per room per night reads segments first. Nights before
the move count for the old room.

## 4. The bill (waits for accounting)

Not decided here. The choices for the owner, with the accounting agent:

1. Nights after the move cost what they cost before (the default for a move the hotel causes, such as a leak).
2. Nights after the move at the new room's price list (an upgrade the guest asked for).
3. A rate agreed at the desk.

Whichever is chosen, bill lines already posted are never changed (rule 8);
a difference is a new line with a reason, and taxes follow their own dates.

## 5. Scenario tests to write with the code

- Move on night 3 of 5: nights 1–2 belong to 101, 3–5 to 205; one bill.
- 205 is booked by someone else on night 4: refused, nothing written.
- Two desks move the same guest at once: one wins, the other sees the new state.
- Moving on the check-in or check-out date: refused (that is a whole-stay change).
- Move, then extend the stay: the extension is checked against 205.
- Edge hotel offline: the move works on the hotel PC; the VPS copy gets both rows when it reconnects; a restore puts them back in order.
- Search (T162) shows 101 free from the move date once read again.
- A second move (205 to 310) adds a second segment; history keeps all three rooms.
- Cancelling or checking out after a move releases the right room on the right nights.

## 6. Order of work

1. Owner and accounting agent agree section 4.
2. Migration and core (`internal/hotel`), with the tests above.
3. Staff app: "Move from a date" beside the existing room change.
4. Reports and search.
