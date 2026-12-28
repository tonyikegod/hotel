# Non-accounting roadmap (T172)

**Started 27 December 2026** from the owner's brief "GHMS non-accounting final
development". The accounting work (T133 and what follows it) belongs to
another agent and is not touched here: no journals, QuickBooks, folio
calculation, payments settlement, refunds, cash shifts, stock valuation, tax
or finance permissions.

This page says what is **proved**, what is **built but not yet proved in the
real world**, and what **waits on the owner**. A score in the brief is a
target, not a result. Tests against fakes are not real-world acceptance.

## 1. Where things stood (checked, not copied from the brief)

| The brief said | Checked on 27 Dec |
|---|---|
| main at a7a2a57, CI green | True at the start. Every merge to main deploys to ghms.ng within about 30 minutes (`hms-update` timer), so every merge is a release. |
| #75 open | Still open. Not merged or revived: it switches off today's booking payments and overlaps the accounting work. #76 (move to gethotel.ng) was closed on the owner's word: the site stays ghms.ng. |
| Duplicate T163 | True. The search-suggestions task is now **T165** (T164 went to the accounting ledger, #181); T163 stays the drop-down lists. |
| 14 tasks "partial" | T138, T147, T150, T151 and T153 are finished and merged: ticked (logo on every page; location kept in the tab only (since T181 the home page asks once per tab by itself, at the owner's wish); new home page live; email codes for job seekers; facility pages with `seo_lists_test.go`). T111 and T139–T146 stay partial on purpose: the code is merged, but the brief and the owner want real review evidence before they count as done (T175). |
| "Online booking now" found nothing | Reproduced live: `ghms.ng/find?open=on` showed "No hotels match yet, check the spelling". **Not a bug in the filter: no hotel takes online bookings yet.** The wording was the bug. Fixed in T166. |
| Capacity on 2 GB is an estimate | True. And the load tool had stopped working (below). |

## 2. Lanes, status and evidence

| Lane | Task | State | Evidence | Waits on |
|---|---|---|---|---|
| C search honesty | T166 | PR #180 | `TestNoBookingsHereIsSaidPlainly` fails on main, passes; `TestSearchByDates` now proves a changed hotel is not said free until read again; screenshots at 360 and 1280 px | merge |
| A capacity | T167, T177 | PRs #182, #183; runs done | The load tool stopped at sign-up (the address step moved before the pin, photos were added), so **every capacity run since then would have failed**: fixed. Half the searches now carry dates, some for two rooms. `capacity/2gb-*` holds the platform to 2 cores and 2 GB with no swap, in its own cgroup, and reports the kernel's own peak memory and kills. Results in section 3. T177: open hotels follow a container's memory limit. | merge |
| A real VPS | T173 | not started | needs a staging VPS of the size to buy and a second machine for load | owner |
| B release | T174 | not started | Signed releases, a launcher that keeps the last good build, and update checks exist (README "Hotel PC updates", `cmd/sign-release`, `internal/update`). Not yet shown on real machines: staged upgrade and rollback, power cut during update, Windows 10/11 install. | owner: machines, approval for a tag |
| B pilot | T09 | partial | `docs/pilot-checklist.md`, `hms doctor` | owner: a test hotel, phones, printer, accounts |
| D maps | T175 | not started | Pin desk, two sources, reviewer history, single-use location link are merged (T139–T149). Abuja/Suleja tests exist (`internal/guide`). | trusted reviewers for a 200-hotel pilot |
| E pages | – | swept in Chromium | 20 public pages at 320, 360, 390, 430, 768, 1024, 1280, 1440 and 1920 px: no sideways scroll or console errors, every field labelled, one heading each, except the plain-text 404 (now a real page, T166). Keyboard: search suggestions open, arrow keys move, Enter goes; FAQ answers open with Enter. Real phones still to do. | real Android and iPhone |
| F search engines | T154, T157 | merged | Crawl simulation of 3,000 hotels (T157), job notices to Google and IndexNow, closed jobs 410, held jobs 404, FAQ page and data from one list (`searchconsole_test.go`). | Search Console exports from the owner |
| G security | – | ongoing | Tenant, permission and secret tests run in CI (`access_matrix.txt`, `TestPowerDevicesReplicateWithoutKeys`). Findings go to the owner privately, not here. | – |
| H channels, operations | – | not started | iCal links exist; no OTA integration is claimed | provider access |
| I change room during stay | T176 | design written | [change-room-design.md](change-room-design.md): segments table, availability, replication, housekeeping, test scenarios; the bill choices are left for the owner and the accounting agent | accounting agent, owner |

## 3. Capacity on a 2 GB box (T167)

GitHub's machines, with the shipped pure-Go SQLite driver and no race checker.
The platform gets 2 cores and **2 GB with no swap**; the load tool runs on the
other cores of the same machine and the same disk. This is closer to the VPS
than earlier runs, but it is **not** the VPS: other disk, other network, load
from the same machine. Hotels, not people at once.

Run on 27 December, 10 minutes of measuring each, after every hotel had signed up.

| Size | Pages, 95 in 100 | Bookings, 95 in 100 | Date search, 95 in 100 | Process memory, most | Failed requests | Verdict |
|---|---:|---:|---:|---:|---:|---|
| 200 connected | 1.7 ms | 9.3 ms | 1.4 ms | 267 MB | 0 | Easy. The original target. |
| 5,000 registered, 1,000 connected | 5.3 ms | 17 ms | 1.3 ms | 1,854 MB | 0 | Works, but memory touches 2 GB. |
| same, second machine | 153 ms | 338 ms | – | 1,640 MB | 0 | Same load, much slower: page cache squeezed, disk reads. |
| 10,000 registered, 2,000 connected | 44 ms | 79 ms | 8.9 ms | 1,802 MB | 9 of about 140,000 timed out | At the edge. Processor near one core. |
| 20,000 registered, 2,000 connected | – | – | – | over 2 GB | the platform was **killed for memory** | Too big for 2 GB. |

"Process memory" is what the platform itself held; the 2 GB ceiling also
covers the disk cache, which the kernel squeezed to the limit in every run
from 5,000 hotels up. No run had "database is locked".

**What this says for the VPS.** A 2 GB VPS carries about **1,000 connected
hotels with 5,000 registered**, with little room for Caddy, backups and
bursts. Plan a **4 GB VPS before 1,000 connected hotels**, or before 10,000
registered. These are GitHub machines, not the VPS: confirm on a real staging
VPS (T173) before buying.

**Tried and not kept.** Go's soft memory limit (`GOMEMLIMIT=1400MiB`),
compared on the same machine with the same load: peak 1,736 MB against
1,640 MB without it, and slower bookings. Not added. Memory is highest right
after thousands of sign-ups and falls by about 40% within ten minutes; what
holds it (Go or the SQLite driver) needs a profile on staging.

**Found on the way.**

- The VPS sized how many hotels to keep open from the machine's memory, even under a container or service limit: fixed in T177 (#183).
- Pushes that a hotel PC gave up on are rolled back and sent again, as designed, but the log says "transaction has already been committed or rolled back" (2 times at 10,000 hotels). Harmless; a clearer message is a small follow-up.
- The platform-billing loop logs "not found" for registered hotels that never connected (217 times at 20,000). Billing is outside this work; noted for its owner.

## 4. Merge order

1. T166 (#180): search wording and stale rooms. Small, public pages only.
2. T167 (#182): load tool and capacity workflow. Touches no running code.
3. T177 (#183): memory limit from cgroups. No change on today's VPS.
4. T172 (this page and the backlog).

Each one is merged only after its checks pass on GitHub and the owner says so.

## 5. What the owner needs to do

- **A staging VPS** the size you plan to buy (1–2 cores, 2 GB) and a second small machine, for T173. Never production.
- **Approval for a first release tag**, a Windows 10/11 PC and a spare Linux box, for T174.
- **Two or three trusted people** to check 200 hotel positions, for T175.
- **A Search Console export** (Pages report) so excluded pages can be sorted into intended and defects.
- **Decide #75**: close it, or ask for direct payments to hotels to be built again on today's code, keeping today's payments working.

## 6. Honest scores today

Scores are judgement from the evidence above, not measurements. The brief's
targets (9.7–9.8) are not reached until the real-world rows are done.

| Area | Now | Why not higher |
|---|---:|---|
| Lightweight Go architecture | 9.0 | One binary, SQLite, no new services; some files are very large |
| Storage and server efficiency | 8.0 | Measured under a 2 GB limit: fine to about 1,000 connected hotels, out of memory at 20,000/2,000; not yet on a real VPS |
| Offline reliability | 8.5 | Strong tests with real cloud and edge; no real outage pilot |
| Booking integrity | 8.5 | Checked in one transaction, idempotent; stale search fixed; no live bookings yet |
| Public discovery | 7.5 | 7,998 listed hotels, none taking bookings online yet |
| Verified map positions | 6.5 | Tools are there; few positions checked by people |
| Mobile and accessibility | 7.5 | 20 public pages × 9 widths in Chromium: no sideways scroll, no console errors, fields labelled; keyboard works for search suggestions and FAQ; no real-phone or screen-reader pass |
| Technical SEO | 8.0 | Crawl-tested; real indexing still settling |
| Security and tenant isolation | 8.5 | Tested; no outside review |
| Tests and operations | 8.0 | Large suite; one timing-sensitive e2e test (`TestPowerIncidentsAndCleaning`) failed once and passed on rerun |
| Backup, restore, release | 7.0 | Built; not drilled on real machines |
| Real-world validation | 4.0 | No hotel has taken an online booking yet |
