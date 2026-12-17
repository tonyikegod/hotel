# The hotel guide (T77)

Hotels in Nigeria that we know of but that haven't signed up. Guests can find them by state, name, map or distance. Nobody can book them.

## What keeps it safe

- **Its own database**, `/var/lib/hms/guide/guide.db`. It has no rooms, prices, payments or hotel accounts, so there is nothing to book, whatever address is tried.
- **Everything starts private.** An imported record is a draft. A person makes it public. Phones, emails, map pins and photos are each private until a person approves that one item and writes how they checked it.
- **An import never overwrites our work.** Once a record has been edited or decided on, later imports only note that the source changed. Every version a source sent is kept as it came.
- **History can't be changed or deleted** (`audit`, and now `admin_audit`): the database itself refuses.
- A registered hotel with the name of a hotel in the guide can't take online bookings until a super admin clears it, unless its owner's claim was approved. This works only while claims are on.

## Switches (`/etc/hms/env`, then `sudo systemctl restart hms`)

| Setting | What it does | Default |
|---|---|---|
| `HMS_DIRECTORY=1` | Shows `/directory` to the public | off |
| `HMS_DIRECTORY_CLAIMS=1` | Lets hotels claim their record, and checks new registrations against the guide | off |
| `HMS_DIRECTORY_INVITES=1` | Lets a super admin send invitations, one at a time | off |
| `HMS_DIRECTORY_INVITES_PER_DAY` | Most invitations in 24 hours (up to 200) | 20 |

The admin screens (Hotel guide) work with all of them off. Each needs the one above it.

## Import

1. On the VPS, make a finished copy of a database that a program may still be using: `sqlite3 v7.db ".backup v7-export.sqlite"`. JSON and JSONL files work too.
2. Look at its fields. This prints no hotel data:
   `sudo -u hms hms directory -data /var/lib/hms -inspect /path/to/v7-export.sqlite` (add `-table NAME` for one table)
3. Put it in the inbox: `sudo install -o hms -g hms -m 640 v7-export.sqlite /var/lib/hms/guide/inbox/`
4. In the admin console, Hotel guide, Imports: run it as a trial, read the problems, then run it for real. Or:
   `sudo -u hms hms directory -data /var/lib/hms -import hotels -file v7-export.sqlite -dry-run`
5. Import `hotels` first, then `contacts`, then `images`. They join on the hotel's source ID (`hotels.ng` + `hotel_id`) and never on its name. Photos go in a folder inside the inbox; the manifest gives each one's path from the inbox.

Records are saved 250 at a time (photos 25). An import that is cut off goes on from its last saved batch. The same file twice changes nothing. Field names understood are listed at the top of `internal/guide/import.go`; others are kept in the raw copy.

## Who may do what

- **Reviewer** (`hms cloud -data /var/lib/hms -create-admin EMAIL -role reviewer`): checks records only.
- **Super admin**: everything. Deciding who owns a hotel also needs a fresh code from an authenticator app (Hotel guide, Security). Once set up, signing in needs it too. A lost phone: run `-create-admin` again for that email on the VPS.

## Claiming a hotel

The code goes only to the mobile number a reviewer approved for that hotel. The claimant can't give another one. A right code makes the claim *pending*. A super admin then needs a document, a call back to the hotel, and an app code to approve it. One hotel has one owner; the database refuses a second. The owner then signs up in the normal way with the same phone, and their record is joined by itself. Suspending an owner stops online booking at once.

If the number is wrong or old, the hotel contacts us; a reviewer checks the proof, adds the new number and approves it.

## Going back

- **Hide it:** remove the `HMS_DIRECTORY…` lines and restart. Nothing else is affected.
- **Older version:** `hms.previous` runs with the new `control.db`; it ignores the added columns.
- **Remove the guide:** stop `hms-directory.timer`, move `/var/lib/hms/guide` away and restart. A new empty one is made.
- `guide.db` is in the nightly backup and comes back with `hms restore`.

## Measured (17 December 2026)

15,000 invented hotels, 20 visitors at once, server and visitors on one two-core test machine:

| | Middle | 95% are faster than |
|---|---|---|
| states page | 17 ms | 32 ms |
| state page (html) | 83 ms | 138 ms |
| list, kept | 4 ms | 11 ms |
| list, not kept | 34 ms | 59 ms |
| search, not kept | 42 ms | 79 ms |
| near me | 85 ms | 157 ms |
| map view | 45 ms | 94 ms |
| hotel page | 12 ms | 24 ms |

On a simulated 4G phone (180 ms, 3 Mbps, processor slowed 4x) the state list, a state's page and a hotel's page showed their main content in 1.0 to 1.2 seconds, used 52 KB without the map, and didn't jump.

Importing 15,000 records took about 2 seconds. Memory was about 108 MB. These are laboratory figures, not the live VPS.

## Not done, or not known

- **V7 and V8 files have not been seen.** The importer was tested with invented files. Field names may need adding after `-inspect`.
- **Rights.** Photos and wording copied from another site need that site's or the hotel's permission. The system asks for it for every photo; it can't check it.
- **Pins** are checked against Nigeria's outer box, known town centres and swapped numbers, not against real state borders.
- **No address search (geocoding)** and no road distances: distances are in a straight line.
- **Photos are JPEG**, in two sizes, not WebP or AVIF: that needs another library.
- **Photo files and claim documents are not in the nightly backup**; only the database is. Keep the original exports.
- **The collecting programs** (V7, V8) stay separate. The console starts imports, not collecting.
