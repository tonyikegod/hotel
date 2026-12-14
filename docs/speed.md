# Speed (T61)

This file records how fast the system is, measured the same way before and
after each speed change. The table is repeated after every T61 pull request.
**Before** is `main` at 9759f4c. **After** is the `task/T61-server` branch
(part 1: server, network and database).

## How it is measured

- `tools/speedcheck/speedcheck.py` runs each test five times and keeps the
  middle value. It starts its own servers and slows Chrome down like a cheap
  phone: the processor runs 4× slower, on hotel Wi-Fi (10 Mbps, 20 ms delay)
  or on slow mobile data ("3G": 1.6 Mbps, 150 ms delay).
- A small relay between the browser and the server counts every byte sent,
  including what the app's offline helper (service worker) downloads.
- `tools/bighotel` makes a **big hotel** for the busy screens: 120 rooms,
  three years, 49,260 bookings, 186,854 bill lines, 97,295 orders, 30,000
  guests, 50,370 activity-log lines, 300 stock items and 14,600 stock moves.
  The file is 715 MB. It is built with the real hotel functions, so the data
  follows the same rules as a real hotel.
- `cmd/hmsload` runs the VPS with 200 hotels for 3 minutes, using one
  processor core for the VPS and one for the load. Its output is described
  in `docs/load-test.md`.
- The Go benchmark `BenchmarkBigScreens` (in `internal/staffapi`) times the
  API call behind each busy screen on the big hotel.

```bash
go run ./tools/bighotel -out /dev/shm/big/hotel.db      # about 5 minutes
python3 tools/speedcheck/speedcheck.py --hms ./hms --big /dev/shm/big --save after.json --compare before.json
HMS_BIG_HOTEL=/dev/shm/big/hotel.db go test -run '^$' -bench Big -benchtime 20x ./internal/staffapi/
```

All of these were measured on one 2-core cloud machine, with Chrome's
built-in slow-down standing in for a real phone. See "Not measured on real
devices" below.

## Results: part 1 (server, network, database)

### Staff app on a cheap phone over hotel Wi-Fi

| What | Before | After | Change |
|---|---:|---:|---|
| 1. First open, until the Home tiles show | 1.12 s | 0.86 s | 23% faster |
| 1. First open, until a tap on a tile works | 1.30 s | 1.12 s | 13% faster |
| 2. Opening it again, tiles show | 0.51 s | 0.48 s | about the same |
| 2. Opening it again, a tap works | 0.69 s | 0.66 s | about the same |
| 3. Switch Home → Today | 118 ms | 117 ms | same |
| 3. Switch Today → Rooms | 114 ms | 117 ms | same |
| 3. Switch Rooms → a booking | 232 ms | 251 ms | same (run-to-run spread is ±20 ms) |
| 3. Back | 113 ms | 121 ms | same |
| 4. Data sent, first visit | 874 KB | 295 KB | **66% less** |
| 4. Data sent, second visit | 260 KB | 18 KB | **93% less** |

Most of the opening time is now the phone's processor running the app.
Screen switches don't use the network much at all. Both are part 2 work.

### Busy screens in the big hotel

"Hotel PC" is the time for the screen's API calls on the hotel PC.
"Phone" is the time until the screen shows on the slow phone.

| Screen | Hotel PC before | Hotel PC after | Phone before | Phone after | Data before | Data after |
|---|---:|---:|---:|---:|---:|---:|
| Rooms board | 7.3 ms | 1.3 ms | 341 ms | 291 ms | 27.5 KB | 2.8 KB |
| Calendar (14 days) | 7.0 ms | 5.9 ms | 537 ms | 687 ms * | 27.1 KB | 2.8 KB |
| Bookings search | 26.6 ms | 18.0 ms | 309 ms | 188 ms | 161 KB | 23 KB |
| Guests | 42.5 ms | 2.7 ms | 169 ms | 118 ms | 8.7 KB | 1.2 KB |
| Reports (this month) | 39.8 ms | 3.6 ms | 164 ms | 159 ms | 2.6 KB | 0.6 KB |
| Activity log | 1.3 ms | 2.1 ms | 619 ms | 653 ms * | 38.6 KB | 5.0 KB |
| Stock | 10.6 ms | 9.7 ms | 3.66 s | 3.62 s | 47.9 KB | 6.3 KB |
| Kitchen | 1.6 ms | 2.6 ms | 265 ms | 274 ms | 29.7 KB | 3.9 KB |
| Cash shifts | 2.6 ms | 2.1 ms | 154 ms | 152 ms | 8.2 KB | 0.9 KB |

\* **These differences are noise.** Back-to-back runs of the same build
spread a lot on screens where the phone draws a big grid or list. Main's
Calendar measured 537, 639 and 723 ms, and this branch's measured 607,
634 and 687 ms. Its Activity log measured 518–653 ms, and main's 568–675 ms.
The data for these screens is the same; only 90% less of it is sent.
On these screens the phone's time is almost all spent drawing the page,
which is part 2 work. Stock is the worst at 3.6 s and is first on that list.

The Activity log and Kitchen calls take about 1 ms longer on the hotel PC.
That is the time to compress the answer. It saves 34 KB and 26 KB on the
network, which is about 25 ms on hotel Wi-Fi. This is a tiny number,
reported but not chased.

**Go benchmark of the busy queries** (big hotel, hotel PC side, middle of
several runs):

| Query | Before | After |
|---|---:|---:|
| Rooms board | 6.0 ms | 0.9 ms |
| Today | 19.7 ms | 0.8 ms |
| Calendar, 14 / 31 days | 4.3 / 6.4 ms | 4.4 / 6.5 ms |
| Bookings search ("Ada") | 28.6 ms | 17.5 ms |
| Bookings list | 15.0 ms | 6.0 ms |
| Guests (first page) | 47.1 ms | 1.1 ms |
| Guests search | 13.8 ms | 9.4 ms |
| Reports, one month | 42.3 ms | 2.6 ms |
| Activity log | 0.6 ms | 0.9 ms |
| Stock | 0.8 ms | 1.0 ms |
| Kitchen | 0.9 ms | 1.1 ms |
| Register | 3.6 ms | 4.5 ms |

The last four rows are slower by the cost of compressing the answer
(0.2–0.9 ms), and each answer is 85–90% smaller.

### Hotel PC (`hms edge`) on the big hotel

| What | Before | After |
|---|---:|---:|
| Start-up, until it answers | 18–22 ms | 19–22 ms |
| First start after upgrading to this version (builds three new indexes once) | 47 ms | 87 ms |
| Own memory at start | 5.6 MB | 5.9 MB |
| Own memory after all the busy screens | 24.9 MB | 17.7 MB |
| Total memory incl. database pages, after busy screens | 39.6 MB | 32.1 MB |

"Own memory" is what the program itself holds (`RssAnon`). The total also
counts database file pages that the system has mapped in and can drop at any
time.

### VPS with 200 hotels (`hmsload`, 3 minutes)

| What | Before | After |
|---|---:|---:|
| Memory at the start of the measured 3 minutes | 182 MB | 188 MB |
| Memory at the end, and the most it reached | 202 MB | 190 MB |
| CPU, average / busiest 5 s | 3% / 4% | 3% / 4% |
| Public page, middle / 99% | 0.9 / 2.3 ms | 0.9 / 2.1 ms |
| Booking at the hotel (hold + confirm), middle | 6.0 ms | 6.5 ms (earlier run 6.2 ms) |
| Open files, most | 957 | 905 |

### Public page and owner dashboard on 3G

| What | Before | After |
|---|---:|---:|
| 6. Public hotel page, until name, price and Book show | 459 ms | 430 ms |
| 7. Owner dashboard, first open | 1.69 s | 1.64 s |

These tests run without Caddy. On the real VPS, Caddy already compressed
both pages before this change, so the data sizes the test prints (public
page 7.9 KB, owner dashboard 191 → 102 KB) are **not** a real saving in
production. What changes on the VPS is that the program now compresses each
file once and keeps it, instead of Caddy compressing it on every request.
Repeat visits also get "nothing changed" (304) answers and year-long caching
for versioned files. The owner dashboard's 1.6 s is mostly round trips;
that is part 2 work.

## What changed in part 1

1. **Compression.** Files built into the program are compressed once and
   kept. On the hotel PC, answers over 1 KB are compressed (gzip, standard
   library only). On the VPS, Caddy compresses answers, and the program never
   compresses twice. There are tests for on, off and never twice.
2. **Caching.**
   - Every file and every "check" answer (status, bell, kitchen) carries a
     fingerprint (ETag). An unchanged one costs a tiny 304 answer.
   - Links with `?v=<fingerprint>` are cached for a year, because a new
     version gets a new link.
   - `index.html` and the offline helper are always re-checked.
   - The same applies to the owner dashboard and platform pages. Booking-page
     photos were already cached for a year.
3. **Database.**
   - Three indexes in a new migration, `0035_speed_indexes.sql`.
   - Queries rewritten so that SQLite picks the right index; the `+status`
     marker tells SQLite not to use the status index where it would be slower.
   - Every list has a limit.
   - The kitchen board shows at most the newest 200 tickets. Before, a hotel
     that never marked dishes served sent 31 MB.
4. **Paging on the server (T59).** These lists take `?limit=&offset=` on
   their existing routes, and the answer's `X-Next-Offset` header says where
   the next page starts:
   - bookings and booking search, guests, the register, the activity log,
     stock moves, closed orders, expenses, invoices, cash shifts, parking and
     notifications.

   Without `limit`, each list returns what it did before, up to its cap.
5. **Hotel PC start-up.** The app's files are compressed in the background
   just after start, so the first person to open the app doesn't wait.
6. **VPS memory.** Each hotel's copy on the VPS keeps one idle database
   connection instead of two.

**Unchanged:** the database's safety settings (WAL, `synchronous=FULL`,
foreign keys) and every API field. Permissions are still worked out on every
request, and the access matrix is unchanged.

### Tried and dropped

- **A bigger SQLite cache (16 MB) and memory-mapped reads on the hotel PC.**
  With the new indexes, neither made a measurable difference (within 3–5%,
  which is noise). Memory mapping can also turn a disk read error into a
  crash, which isn't worth risking on hotel PCs with bad power. The hotel PC
  keeps the same database settings as before.
- **Strongest gzip level for files.** It saved 0.3 KB on the staff page but
  took twice as long. Files now use the normal level.
- **Compressing answers inside the program on the VPS.** It added about
  8 MB of memory with 200 hotels, and Caddy already does it.
- **A partial index on booking status.** SQLite would not use it for these
  queries.

## Not measured on real devices

- **No real phone.** Chrome's slow-down (4× slower CPU) stands in for a
  cheap Android phone.
- **No real hotel PC disk.** The big hotel ran from memory (`/dev/shm`). On
  a PC with a slow hard disk, the first open of a busy screen after a restart
  will be slower than shown here. The new indexes should help more there,
  because they read far fewer pages.
- **No real Caddy.** The VPS figures were measured without Caddy.
- **No real Windows PC.**

## Next: part 2 (inside the browser)

Part 2 waits until T53 is ticked, or its pull request has had no commits for
24 hours. Measured so far:

- Stock takes 3.6 s to draw on the slow phone.
- The Calendar and Activity log take 0.5–0.7 s to draw.
- The first visit still downloads 295 KB, much of it help pictures and fonts
  that the offline helper stores in advance.
- The owner dashboard makes several round trips one after another.
- The status answer includes `last_contact`, which changes on every poll, so
  paired hotels rarely get a 304 for it.
