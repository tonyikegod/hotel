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

**Approving photos in bulk (T89)**, with the same 100,000 invented photos: a
page takes 10 ms; checking the whole list about 0.5 s; approving 94,609 took
36 s in the background while the public pages answered in 1 to 22 ms; ending
the permission hid them all in 2.3 s.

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
