# Room billing: how it was tested, and what 1,000 hotels need (T185)

**Short answer.** 1,000 hotels with 30 rooms each, all connected at once, used **27% of one processor core** on average and **681 MB of memory** with the development database driver. All 1,000 bills were made and their reminders sent in about 4 seconds while guests were booking. No request failed.

Measured on 30 December 2026 in an isolated container (2 vCPU, 8 GB), with fake Paystack and SMS. Nothing touched ghms.ng.

## Everything at once

`hms cloud` held to **one core**; `cmd/hmsload` on the other ran 1,000 real hotel-PC programs with 30 rooms each for 6 minutes: 100 page views, 5 bookings and 10 searches a second, a desk booking per hotel about once a minute. The billing check ran **every minute instead of every hour**, and all 1,000 bills were made due in the middle.

| Request | Count | Median | 95 in 100 | 99 in 100 | Slowest |
|---|---:|---:|---:|---:|---:|
| Guest booking, confirmed at the hotel | 1,798 | 11 ms | 27 ms | 265 ms | 1,145 ms |
| Hotel page | 22,633 | 1.6 ms | 4.5 ms | 44 ms | 772 ms |
| Hotel page with dates | 11,224 | 1.6 ms | 4.7 ms | 84 ms | 768 ms |
| Search by dates | 1,216 | 1.3 ms | 4.1 ms | 172 ms | 605 ms |

Processor 27% of one core on average, 91% in the busiest 5 seconds. Memory 429 MB at the start, 681 MB at most. Open files 5,119 at most. Data on disk 1.4 GB.

## Money, over 14 months

`HMS_BILLING_HOTELS=1000 go test -v -run ManyHotels ./internal/cloud` plays 460 days with 1,000 hotels of 5 to 55 rooms (30,033 in all): monthly and yearly cards, transfers, hotels that never pay, free hotels. On every due day the bank is down, declines, or takes the money and loses the answer; some runs are cut off half way. At the end every card's money equals its hotel's bills, no period has two bills and no refund is needed. A run took 0.4 seconds on average and 2.2 at most.

`hms cloud` was also killed (`kill -9`) five times while making 1,000 bills, once after 680 of them. The next start made the rest: 1,000 bills, 1,000 messages, none twice.

## What to buy

| Hotels connected | Server |
|---|---|
| Up to 300 | 1 vCPU, 2 GB, 40 GB disk |
| 1,000 | 2 vCPU, 4 GB, 80 GB disk |
| 2,000 to 3,000 | 4 vCPU, 8 GB, 160 GB disk |

Only the 1,000 row is measured; the others are worked out from it. The driver we ship is written in Go and needs more than the one used here: [an earlier test](capacity-driver-2026-12-20.md) found about 1,150 MB and 35–38% of a core for 1,000 hotels with 10 rooms. Hence 4 GB, not 2. Disk leaves room for photos, growth and nightly backups; copy backups off the server too.

## Not tested

- The shipped driver with 30 rooms, a real VPS and its disk, and a run of 24 hours (T173).
- The real Paystack, SMS and email companies. Try one real bill and one card before the first hotel pays.
- A crash in the very moment one message is handed to the SMS company can lose that message. The bill stays, and the overdue reminder still goes out.
