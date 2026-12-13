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
| Cash shift | session, till | "Open a cash shift", "Close your cash shift" |
| Cash in the drawer | float, expected cash | "Float" only inside the shift form, explained there |
| Take payment | post payment | |
| Remove from the bill | void | The record keeps "removed by … because …" |
| Discount | adjustment | |
| Walk-in | walk_in | |
| Booked online | online, OTA | |
| No-show | no_show | |
| Close the day | night audit, day close | |
| Ask the store | department request, requisition | |
| Receive a delivery | receive stock, GRN | |
| Count stock | stocktake | |
| Repairs, Report a fault | maintenance ticket | |
| Room service | delivery | |
| Ready to serve | ready, dispatched | |
| Hotel PC | edge server, node | |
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
- Counts: "1 guest", "3 guests". Never "guest(s)".

## Messages

- Say what happened and what to do next: "Cannot reach the hotel PC. Check
  the network cable or Wi-Fi."
- A missing permission says who can do it: "Ask a manager to do this."
- Before money or anything that cannot be undone, ask with the amount and
  the room: "Refund ₦15,000 to room 104?" The button repeats the action
  ("Refund ₦15,000"), never just "OK".
- Never show codes, status numbers or English from the server's logs.
