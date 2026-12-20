# Capacity with the shipped driver, 20 December 2026 (T104)

`docs/capacity-2026-12-20.md` (T100) measured with the development driver. These runs use **what we ship**: the pure-Go SQLite driver, no race checker, on GitHub's test machines (4 cores, 15 GB; the platform held to 2 cores). The load tool runs on the same machine's other cores and the same disk. Nothing touched ghms.ng.

**"Connected"** is a hotel whose PC keeps its line open and syncs about once a minute. **"Registered"** hotels have signed up but are not connected; guests still look at their pages. Connected hotels are the real hotel-PC program or a light stand-in that speaks the same protocol (`cmd/hmsload/light.go`). **These are hotels, not people using it at the same time.**

## Before T104, one run each

| Registered | Connected | Page views a second | Bookings, 95 in 100 | Memory, most | Open files, most | Processor |
|---:|---:|---:|---:|---:|---:|---:|
| 1,000 | 1,000 | 100 | 12 ms | 1,507 MB | 6,050 | 26% of one core |
| 5,000 | 1,000 | 100 | 18 ms | 3,675 MB | 16,633 | 31% |
| 10,000 | 3,000 | 300 | 51 ms | 6,357 MB | 33,465 | 58% |
| 20,000 | 5,000 | 500 | 139 ms | 8,290 MB | 65,554 | 101% |

Memory followed every hotel anyone had looked at since the last restart. **A 2 GB VPS would have run out with 5,000 registered hotels.**

## What T104 changes

A hotel's database that was only read closes after 20 seconds; one that was written to, after 5 minutes; and the number open at once is kept near a limit set by the memory (1,024 on 2 GB).

Old and new in turn on the **same machine**, 5 minutes each, 1,000 connected hotels, four runs of each on two machines:

| | Old | New |
|---|---|---|
| Memory, most | 1,524–1,544 MB | 1,149–1,154 MB (**25% less**) |
| Memory at the end | 1,120–1,130 MB | 773–803 MB (**30% less**) |
| Processor, of one core | 30–34% | 35–38% (a little more) |
| Bookings, middle | 7.3–7.7 ms | 8.5–9.2 ms (about 1 ms more) |
| Bookings, 95 in 100 | 113–177 ms | 88–214 ms (no clear difference) |

The saving is larger when many hotels are registered but not connected, because those are the ones let go: 5,000 registered with 1,000 connected took 1,803 MB at most and 965 MB at the end, against 3,675 MB (one run each, on different machines).

**A lesson worth keeping.** GitHub's machines differ: the same old code gave 12 ms on one and 113–177 ms on others. Compare only runs made in turn on one machine. A first version of T104 closed every hotel after 20 seconds; it took twice the processor and was not used.

## What this does and does not say

- **A 2 GB VPS** should carry about **1,000 connected hotels**, with several thousand more registered. That is worked out from the memory above, not measured on a 2 GB machine.
- **20,000 registered with 5,000 connected** ran without failed requests, but needs several gigabytes of memory.
- **Not tested:** 20,000 hotels connected at once; load from several machines; tests of several hours; photos and maps under load together with these hotels; a real VPS disk.
- **To go further:** a staging VPS of the size you plan to buy and one or two separate machines for the load. `tools/loadtest/capacity.sh` runs there unchanged.

Run again: push a branch named `capacity/<anything>`, or Actions → Capacity → Run workflow.
