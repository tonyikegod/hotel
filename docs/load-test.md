# Load test: how many hotels can one small VPS carry?

**Short answer:** many more than 400. With 400 hotels on **one CPU core**,
the VPS used about **3% of that core** and **151 MB of memory** at ordinary
traffic. At 7½ times that traffic it used **15% of the core** and
**160 MB**. Guests' bookings, each checked by the hotel's own PC, took
about **5 ms**, and **45 ms at worst**. The target of 200 hotels on a 1–2
vCPU, 2 GB VPS has a wide margin.

The test found one real bug, now fixed (see [What the test found](#what-the-test-found)).

Measured on 13 December 2026 (BACKLOG T02).

## How it was measured

- **The VPS.** A real `hms cloud`, pinned to **one CPU core** (`taskset -c 0`,
  `GOMAXPROCS=1`), like a 1 vCPU VPS. It ran with `-trust-proxy`, as it does
  behind Caddy. It used about 151 MB at most, far under 2 GB, so memory was
  measured but not capped.
- **The hotels and guests.** [`cmd/hmsload`](../cmd/hmsload/main.go), on the
  machine's other core so it didn't take CPU from the VPS. It runs **real
  hotel-PC code** (`internal/edge`), not a mock, one instance per hotel. So
  the long poll, the change pushes and the answers to booking calls are what
  a real hotel PC does. Each hotel:
  - signs up, pairs with its pairing code from its own address, and gets a
    room type with 10 rooms;
  - keeps its long poll open (each one held up to 20 s);
  - has its front desk make a booking and take a payment **about once a
    minute** (jittered), so each hotel pushes a small batch of changes every
    minute.
- **Guests,** each from a different address:
  - **page views:** two thirds plain hotel pages, one third with dates
    (availability is worked out from the VPS copy);
  - **bookings, pay at hotel:** a hold and a confirm sent through the hub
    to that hotel's PC, which makes the final check (rule 3).
- **What was recorded.** The time of every guest request (median, 95%, 99%,
  slowest). The VPS process's CPU, memory, open files and threads, read from
  `/proc` every 5 seconds.
- **Machine:** a 2-core Linux cloud machine with 8 GB of RAM.

## Results

### 200 hotels, 5 minutes: 20 page views and 1 booking a second

| Request | Count | Median | 95% | 99% | Slowest |
|---|---:|---:|---:|---:|---:|
| Booking (hold + confirm at the hotel) | 311 | 5.0 ms | 7.4 ms | 9.5 ms | 32.7 ms |
| Hotel page | 3,896 | 1.0 ms | 1.6 ms | 2.4 ms | 8.3 ms |
| Hotel page with dates | 1,920 | 1.0 ms | 1.5 ms | 2.3 ms | 4.7 ms |

**VPS:** CPU 3% of one core on average (4% at the busiest 5 s). Memory
78 → 90 MB. **845 open files.** 15 threads. No errors. 1,002 desk bookings
were pushed.

### 400 hotels, 5 minutes: same traffic

| Request | Count | Median | 95% | 99% | Slowest |
|---|---:|---:|---:|---:|---:|
| Booking (hold + confirm at the hotel) | 311 | 5.4 ms | 7.8 ms | 9.6 ms | 11.8 ms |
| Hotel page | 3,922 | 1.0 ms | 1.5 ms | 2.2 ms | 5.4 ms |
| Hotel page with dates | 1,894 | 1.0 ms | 1.5 ms | 2.3 ms | 6.3 ms |

**VPS:** CPU 3% (5% at the busiest). Memory 136 → **151 MB**. **1,652 open
files.** 15 threads. No errors.

### 400 hotels, 3 minutes: 150 page views and 10 bookings a second

That is about 13 million page views and 860,000 bookings a day, far more
than 400 small hotels will see.

| Request | Count | Median | 95% | 99% | Slowest |
|---|---:|---:|---:|---:|---:|
| Booking (hold + confirm at the hotel) | 1,787 | 5.2 ms | 8.6 ms | 12.7 ms | 44.7 ms |
| Hotel page | 16,551 | 0.8 ms | 1.5 ms | 2.7 ms | 11.8 ms |
| Hotel page with dates | 8,311 | 0.8 ms | 1.5 ms | 2.7 ms | 12.6 ms |

**VPS:** CPU **15%** of one core (17% at the busiest). Memory **160 MB**.
1,681 open files. No errors.

### Restarting the VPS with 400 hotels connected

The VPS was stopped and started again (about 1 second down) while all 400
hotel PCs were connected.

- **Back online.** Every hotel was taking bookings again within
  **19 seconds**: 222 within 5 s, 381 within 8 s, and the last few as their
  retry waits ran out.
- **CPU.** The reconnection rush used 3.3 seconds of CPU in total.
- **What guests saw.** During the second it was down, 4 requests were
  refused. While hotels were reconnecting, 5 booking attempts got "booking
  paused" (503) and 30 page views showed the hotel as offline. That is the
  promised behaviour: a booking is never queued (rule 2).

### Do the copies match?

After all the runs, the restart included, every hotel's own database was
compared with the VPS copy: **400 of 400 match**. There were **7,272
bookings** at the hotels and the same 7,272 on the VPS, with identical
booking and bill totals.

### What grows with the number of hotels

| | 200 hotels | 400 hotels | Per hotel |
|---|---:|---:|---:|
| Memory (most) | 90 MB | 151 MB | about 0.3 MB |
| Open files | 845 | 1,652 | about 4: the hotel's database (3 files) and its long poll |
| Threads | 15 | 15 | none |
| CPU at ordinary traffic | 3% | 3% | close to none while a hotel is idle (rule 13) |
| Disk (VPS data folder) | | 219 MB | about 0.5 MB, growing with bookings |

## What the test found

1. **"Database is locked" under load (fixed).**
   - **Symptom.** While 200 hotels were pairing at once, one pairing failed
     with a server error.
   - **Cause.** SQLite starts a transaction with a read lock only. If
     another connection writes before the transaction's own first write,
     SQLite refuses at once with "database is locked". It does **not** wait
     out `busy_timeout`. Pairing reads the code and then writes, while other
     hotels being seen online write on their own.
   - **Effect.** The same could happen to any transaction that reads first:
     on the VPS, or on a hotel PC whose staff app and link write at the
     same time.
   - **Fix.** Every database now starts transactions with `BEGIN IMMEDIATE`
     (`_txlock=immediate` in `internal/store`), which takes the write lock
     first and waits for it.
   - **Tests.** `TestReadThenWriteWaitsForOtherWriters` fails without the
     fix. The full test suite passes with it, with no slowdown.
2. **Open files (set).**
   - **Need.** 400 hotels need about 1,650 open files.
   - **Before.** Go raises its own limit at start-up, and systemd's default
     ceiling is high, so this already worked.
   - **Change.** `deploy/linux/hms.service` now sets `LimitNOFILE=65536`
     explicitly, as the task asked.
3. **Nothing grows per hotel.**
   - Threads stayed at 15 whether 200 or 400 hotels were connected. Memory
     grew by about 0.3 MB per hotel.
   - Idle hotels' database connections are already released after 5 minutes
     (`internal/store`), so closing whole databases wasn't needed.

## What this test does not cover

- **The SQLite driver.**
  - This machine can't download `modernc.org/sqlite` (T01), so the server
    ran with the development driver, which uses the system's C SQLite
    library.
  - The pure-Go driver that release builds use is slower and keeps its page
    cache in Go's memory. Expect somewhat more CPU and memory per hotel.
  - With CPU at 3–15% of one core and 160 MB, there is room for several
    times that.
  - **Run the test again once `go.sum` is committed (T01):** see below.
- **HTTPS.** Caddy in front of the VPS does the encryption. Long polls keep
  their connections open, so new encrypted connections are rare, but Caddy
  needs some CPU and memory of its own.
- **Real networks.**
  - The test ran on one machine. Real hotel PCs are 50–500 ms away on
    mobile data. That makes each booking slower for the guest, by the time
    the network takes, but it doesn't add work for the VPS.
  - The owner dashboard, Paystack, SMS and email were not part of the
    traffic.
- **Hotels without a PC** (cloud mode). Their staff work directly on the
  VPS, which adds load that this test doesn't model. A front desk is a few
  requests a minute, far below the guest traffic tested here.

## Running it again

```bash
go build -o hms ./cmd/hms && go build -o hmsload ./cmd/hmsload   # add -tags devsqlite where needed
mkdir -p /tmp/lt
HMS_SECRET=$(openssl rand -hex 32) GOMAXPROCS=1 taskset -c 0 \
  ./hms cloud -data /tmp/lt/cloud -listen 127.0.0.1:8090 -public-url http://127.0.0.1:8090 -trust-proxy -backup-dir off &
CLOUD=$!
taskset -c 1 ./hmsload -cloud http://127.0.0.1:8090 -data /tmp/lt/hotels -hotels 200 -duration 5m -pid $CLOUD
taskset -c 1 ./hmsload -cloud http://127.0.0.1:8090 -data /tmp/lt/hotels -hotels 400 -duration 5m -pid $CLOUD   # adds 200 more
taskset -c 1 ./hmsload -cloud http://127.0.0.1:8090 -data /tmp/lt/hotels -hotels 400 -duration 3m -views 150 -bookings 10 -pid $CLOUD
```

- **Options:** `-views` and `-bookings` set guest traffic per second,
  `-activity` sets how often each front desk books, and `-setup-only` signs
  up hotels without measuring.
- **Reuse:** hotels in `-data` are kept, so later runs start in seconds.
- **Do not point it at a live VPS.** It signs up hundreds of hotels.
