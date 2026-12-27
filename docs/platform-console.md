# The platform console (T88)

`/admin/` is where ghms.ng itself is run. This page says what is there, how it
was measured, what is not done, and how to go back.

## Screens and who may open them

| Area | Screens | Roles besides super |
|---|---|---|
| Workspace | Overview, Hotel directory, Import centre, Review queue | reviewer, marketing |
| | System health | support |
| Registered hotels | Registered hotels, Places, Messages sent | support, finance, marketing |
| | Registrations, Follow-ups, Enquiries, Guest reviews | support |
| Money | Subscriptions, Guest payments | finance |
| | Featured hotels | marketing |
| Directory and growth | Photo centre, Publishing, Hotel follow-up, Visitors | reviewer, marketing |
| | Google and adverts | marketing |
| System | Integrations, Admin accounts, Admin activity | none |
| | My sign-in | everybody |

| Added in T90 | Search everything, Notes and labels | everybody (only what their account may open) |
| | Data quality, Hotel checker | reviewer, marketing |
| | Setup progress, Notices to owners | support, finance, marketing |
| | Income ahead | finance |
| | Team, Month report, What we hold, the checker's key | none |

Ownership claims, invitations, starting and stopping imports, and prices are
for super administrators only. `internal/cloud/admin_access.go` holds the
roles; `TestConsoleRoles` tries every role on every kind of route.

## Rules it keeps

- **Imported is not registered.** The two are counted in different databases
  and never added together. Each number and its list use the same condition
  (`hotelFilters`, `queues`), and a test compares them.
- **Photos stay private** until a written permission covers them. Approving in
  bulk keeps the same rule (`docs/hotel-guide.md`, Photos). The same picture
  at two hotels can't be approved. Photos are fetched with the
  sign-in, four at a time, and at most 120 are kept in memory.
- **A code proves a phone, not ownership.** A document, a call and a super
  administrator's app code are needed. Only then can a hotel take bookings.
- **Nothing is sent from Hotel follow-up.** It is a notebook: who spoke to
  whom, and when to call again. People who asked us to stop are never "ready".
- **No pin is invented.** Map pins are added and approved by a person.
- **Keys are never shown.** Integrations says only whether one is set.
- **An update never disturbs an import.** `install-vps.sh` looks for a running
  one before it builds and again before it backs up, and tries again in 15
  minutes.

## Tools added in T90

1. **Search everything**: hotels, records, phones and emails, payments, follow-ups, enquiries, notes, activity.
2. **Score** of each directory record: how much we know, 0 to 100, not whether it is right (`quality` in `internal/guide/quality.go`).
3. **What is missing, by state**: each number opens its list.
4. **Same phone** at several hotels: chain, agency or double.
5. **Town names** written in more than one way, mended for a whole state at once.
6. **Change a fact** (town, LGA, kind) on up to 500 records.
7. **Directory records for Excel**, with the filters of the list. Only approved phones and emails.
8. **Not touched for 6 months**: what to check again.
9. **Notes and labels** on registered hotels and on records. Only admins see them.
10. **Saved lists**: a list with its filters, in your own menu.
11. **Setup progress**: what each registered hotel still needs; the nearest to finished first.
12. **Gone quiet**: registered over 30 days ago, no booking this month (a list under Registered hotels).
13. **Income ahead**: an estimate for six months, and trials that end soon.
14. **Notices to owners**, at the top of their dashboard. Nothing is sent to a phone.
15. **Team**: who did what in 7, 30 or 90 days.
16. **Month report**: beside the month before; print it or save it as PDF.
17. **What we hold**: rows in every table, and the space each part uses.

The hotel checker is in `docs/hotel-guide.md`.

## Measured

On a test machine with 1,000 registered hotels, 20,000 directory records and
100,000 photos (all invented). Times are the server's, middle of 20 answers.

| What | Before | After |
|---|---|---|
| Requests before the first screen works | 9 (grows with hotels) | 3 |
| Data for it, uncompressed | 825 KB | about 10 KB of answers |
| Page, scripts and styles, compressed | sent uncompressed | 80 KB, kept by the browser until an update |
| A page of registered hotels | 42 ms, 164 KB | 2 ms, 20 KB |
| Directory overview | 96 ms | 7 ms |
| A page of the directory | 12 ms | 1 ms |
| A page of photos | 87 ms | 9 ms |
| Photos of one state | not possible | 3 ms |
| Counting rooms and bookings of all hotels | 722 ms, others wait | 1.2 s behind the scenes, nobody waits |
| Moving between screens, slow phone | about 1 s after a full load | 50 to 110 ms |

**Publishing photos (T92)**, with the same 100,000 invented photos on a test
machine with two cores: a page of photos takes 1 ms; publishing 99,699 took
20 s of work (5,000 a second), also when it was paused and the server was killed
on the way; hiding them all took 20 s and putting them back about the same. While
that ran, 500 visitors got their pages in 2 ms (19 of 20 within 0.1 s).

**Visitors reading pages and photos (T92)**, a tenth of the pages searches, server
and visitors on the same two cores: 3,000 at once within 0.45 s, 5,000 within
1 s. Not tried with 20,000: the test machine can't open that many connections.
The mix is lighter than the one below, so the two can't be compared.

**How many people at once.** One processor core, public pages and the console
together, each person opening a page every 5 to 11 seconds, a quarter of them
searches: healthy to about 1,000 people (19 of 20 pages within 0.45 s, no
errors). At 1,500 pages took seconds; the test was stopped, and the server was
normal again at once. Searching is the costly part, about 25 ms each. This is
one test machine, not the live server, and **not proof of 20,000 people at
once**.

**Also tried:** the program from before T88 on a database this one has changed
(it works); a backup restored and compared; every screen at nine sizes from
320 to 2560 pixels; axe accessibility checks on every screen (no violations);
keyboard, offline, and back and forward.

## Going back

1. `sudo cp /usr/local/bin/hms.previous /usr/local/bin/hms && sudo systemctl restart hms`
2. Stop automatic updates while you look: `sudo systemctl disable --now hms-update.timer`

The older program runs on the changed databases, so no data has to be put back.
Copies from just before each update are in `/var/lib/hms/backups/before-update-…`
(the directory in the newest three).

## Not done

- Tested with 20,000 people at once: not possible on one small server. The
  next step is to keep search answers in memory.
- A map screen in the console: there are no approved map pins yet. Places shows
  the same by state, town and LGA.
- The authenticator app is offered, and needed for ownership, but not forced on
  every admin.
- Registered hotels don't give their LGA, so that table counts records only.
- SMS companies don't tell us whether a message arrived, so failures are those
  the company refused.
- Real Termii, SMTP, Paystack and Telegram accounts: tested with stand-ins only.

## Pages and speed (T153)

Every list the server sends a page at a time shows how many rows there are,
takes 10, 25 or 50 rows (kept in that browser) and, when long, opens at a page
number. The next page is fetched while this one is read, unless the device asks
to save data. A page whose rows were all decided gives the last one there is.

Measured on a made-up copy: 11,000 directory hotels, 60,000 photos, 4,600
proposed positions, 80,000 lines of history, 50,000 payments, the SQLite of the
test build. Before, "Positions to check" took 3.7 s for each page; every other
screen took under 0.1 s, except System health, which waited 0.3 s on purpose.
Now the positions take 2 ms and health 0.1 s the first time.

- **Why it was slow.** SQLite had never been told how many rows share a value,
  so it took "not registered" for a few hotels. `store.Count` (`ANALYZE`, at
  most about 1,000 rows of each index, 0.03 s) now runs when the server starts
  and once a day, for the platform's and the directory's databases.
- **Tried and left out, for they gave nothing.** More memory and more open
  connections for the two databases (2.7 s against 2.6 s for the same work, six
  at once), and indexes on the dates of the two histories (35 ms against 38).
