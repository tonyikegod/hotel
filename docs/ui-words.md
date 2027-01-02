# Words on screen (T53)

The staff app speaks to people who may have had no training. Use these
words on every screen, button, message and printout. If a word is not here,
pick the one a guest or a cleaner would use, then add it to this list.

## Use these words

| Say | Not | Notes |
|---|---|---|
| Bill | folio, ledger | "Add to the bill", "The bill", "Print the bill" |
| Booking code | ref, reference, booking ID | Shown as it is printed, e.g. `HMS-4K2P` |
| Room ready | clean, vacant clean, VC | For a free room that can be sold now |
| Needs cleaning | dirty, VD | |
| Being cleaned | in progress, cleaning | |
| Checked by a supervisor | inspected | Short form on a badge: "Checked" |
| Out of order | OOO | Always with the reason |
| Do not disturb | DND | |
| Guest in the room | occupied | |
| Leaving today | due out, departure | |
| Arriving today | arrival, due in | |
| Past check-out time | overstay | |
| Charge to a company | city ledger, transfer to AR | On the bill; the company pays later |
| Companies, Who is late | accounts receivable, ageing | |
| Suppliers, What is due | accounts payable | |
| Put against a bill | allocate, apply | |
| Cash shift | session, till | "Open a cash shift", "Close your cash shift" |
| Cash in the drawer | float, expected cash | "Float" only inside the shift form, explained there |
| Take payment | post payment | |
| Remove from the bill | void | The record keeps "removed by … because …" |
| Discount | adjustment | |
| Walk-in | walk_in | |
| Booked | confirmed | A booking's status before the guest arrives |
| In the hotel | checked_in | Status badge; "Guests in the hotel" for the list |
| Left | checked_out | |
| Waiting for payment | hold | An online booking while the guest pays |
| Booked at the desk | desk (source) | Versus "Booked online" |
| Arrives, Leaves | arrival, departure, check-in date | On forms; "Check in" and "Check out" are the actions |
| Remove from the bill | void a line | The reason is kept and printed as "Removed: …" |
| Change dates or room | change stay, amend | |
| Special price per night | rate override | |
| Still to pay, Paid in full, To give back to the guest | balance due, settled, credit | The big number on a booking |
| Take ₦19,500 cash | Post | Buttons say the amount and how; never just "Post" or "OK" |
| Booked online | online, OTA | |
| Bar or restaurant, Sold at | outlet | |
| Cancel the order, Cancel the invoice | void an order or invoice | Status: "Cancelled" |
| Remove an expense | void an expense | |
| Rooms filled | occupancy | The share of the rooms, in percent |
| Average price of a room sold | ADR | |
| Income per room, sold or empty | RevPAR | |
| Download for Excel | CSV | |
| No-show | no_show | |
| Close the day | night audit, day close | |
| Ask the store | department request, requisition | |
| Receive a delivery | receive stock, GRN | |
| Count stock | stocktake | |
| Repairs, Report a fault | maintenance ticket | |
| Room service | delivery | |
| Ready to serve | ready, dispatched | |
| Hotel PC | edge server, node | |
| Can't reach the hotel computer | network error, server unreachable, failed to fetch | Say what to check, that the person is still signed in, and that it tries again by itself. For a hotel with no hotel PC: "Can't reach allhotel.ng" and the device's internet |
| Not connected to the cloud | unpaired, offline mode | |
| No internet | offline, link down | Always say what still works |
| A supervisor needs to approve this | approval required, 403 | |
| Activity log | audit log | |
| Setup | settings, admin, config | |

## Money, dates and times

- Money: **₦25,000**: naira sign, commas, no kobo unless there are kobo
  (₦12,345.50). Use `naira()` in `app.js`.
- Dates: **Sun 13 Dec**. Add the year only when it is not this year:
  **Thu 1 May 2025**. Use `fmtDate()`.
- Times: **2:57 pm**, in Lagos time. Use `fmtClock()` for a time alone,
  `fmtTime()` for a moment ("2:57 pm" today, "Sat 12 Dec, 9:05 am" on
  another day).
- Never show `2026-12-13`, `14:57` or `2026-12-13T13:57:14Z` on a screen.
- Counts: "1 guest", "3 guests". Never "guest(s)". Use `plural(n, 'guest',
  'guests')` in the staff app; server messages that reach a screen do the
  same.
- Date fields: the phone's own date box can show 12/14/2026, so every date
  field has `x-date`, which writes "Mon 14 Dec" under it.
- Activity log: every recorded action has one plain name in
  `internal/hotel/actions.go` ("Cash payment", "Room marked out of order").
  Add the name in the same change as the new action; a test fails until you
  do.
- A bill line always shows its date and time ("Mon 14 Dec, 2:30 pm"), even
  today, because the bill is printed and kept.

## Room power

- A room is **On**, **Off**, **Partly on**, **Not sure** or **Not answering**.
  Never "offline", "unreachable", "relay", "override", "tamper" or "device".
- "On" and "Off" only when the switch itself said so in the last minutes.
  Otherwise "Was on" with the time.
- **Turn on / Turn off** for a person, **comes on / goes off by itself** for the
  hotel PC. "Done" only after the switch confirmed.
- **Switch** for the thing in the wall, **unit** for a kWh, **by hand**,
  **follows the guest**, **always stays on**, **shared place**.
- Don't say why a switch is silent: we can't see it. Say what to look at.

## Messages

- Say what happened and what to do next: "Cannot reach the hotel PC. Check
  the network cable or Wi-Fi."
- A missing permission says who can do it: "Ask a manager to do this."
- Before money or anything that cannot be undone, ask with the amount and
  the room: "Refund ₦15,000 to room 104?" The button repeats the action
  ("Refund ₦15,000"), never just "OK".
- Never show codes, status numbers or English from the server's logs.
