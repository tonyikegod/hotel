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
| `HMS_INDEXNOW=1` | Tells Bing and others when directory pages change ([seo.md](seo.md)) | off |
| `HMS_DIRECTORY_CLAIMS=1` | Lets hotels claim their record, and checks new registrations against the guide | off |
| `HMS_DIRECTORY_INVITES=1` | Lets a super admin send invitations, one at a time | off |
| `HMS_DIRECTORY_INVITES_PER_DAY` | Most invitations in 24 hours (up to 200) | 20 |

The admin screens (Hotel guide) work with all of them off. Each needs the one above it.

## Putting the collected hotels on the site (T85)

On the VPS, as root: `hms-hotels`. It reads `/root/ghms-import-staging/hotels.sqlite3`, backs everything up, tries the whole thing on a private copy with a test server, shows the real numbers, and asks for YES before guests see anything. Then it imports, publishes, switches the directory and claims on, and checks the live pages. Run it again when the file has grown: it updates and never doubles.

| | |
|---|---|
| `hms-hotels status` | Where every record stands, and public hotels by state |
| `hms-hotels photos` | Brings in `images/<hotel ID>/…`. Private until a person approves each one |
| `hms-hotels off`, `on` | Hides or shows the directory. Nothing is deleted |
| `hms-hotels undo` | Back to the directory as it was before the last run |

**What a hotel needs to be public.** The rules are in one place (`rules` in `internal/guide/ready.go`) and hold for the admin, the command and the code alike (`SetLifecycle`):

- a known state, a street address, and a name that is a hotel's name;
- no open question of whether it is the same hotel as another record. Both wait until a person decides;
- no hotel with that name in that state already on the platform, and no word from the source that its use is not allowed;
- a written reason why it may be published. The reason, who gave it and when stay on the record and in History.

At most 500 at a time, each batch all or nothing. Hotels that don't meet the rules are left as they were, with the reason. A public hotel that loses its street address or name in an edit leaves the site.

**Publishing approves the listing and nothing else.** It is directory only: not verified, not registered, not bookable. Phones, map positions and photos each need a person's approval of their own.

**Hotel guide, Publishing** shows eligible, pending, not eligible and public hotels, with what stands in the way, by state. Tick some, or publish the next 500 (super admins). Pairs of like names in different towns *and* streets can be settled together there, 500 at a time, with how you decided.

**Later imports** go on updating public hotels: address, facilities, rooms. They never change a fact a person set (the record lists which), an approved phone, position or photo, or a hotel with an approved owner. Tick "I have checked all of these" to keep every fact on a record. A file that has lost something, such as an address, doesn't empty ours.

**Never shown from a source:** photos, prices, ratings, phone numbers. Rooms are "reported".

It reads `control.db` and the hotels' own databases only to back them up and to count them before and after. If the live pages aren't right, or anything is missing, it hides the directory again by itself.

## Import

1. On the VPS, make a finished copy of a database that a program may still be using: `sqlite3 v7.db ".backup v7-export.sqlite"`. JSON and JSONL files work too.
2. Look at its fields. This prints no hotel data:
   `sudo -u hms hms directory -data /var/lib/hms -inspect /path/to/v7-export.sqlite` (add `-table NAME` for one table)
3. Put it in the inbox: `sudo install -o hms -g hms -m 640 v7-export.sqlite /var/lib/hms/guide/inbox/`
4. In the admin console, Import centre: run it as a trial, read the problems, then run it for real. Or:
   `sudo -u hms hms directory -data /var/lib/hms -import hotels -file v7-export.sqlite -dry-run`
5. Import `hotels` first, then `contacts`, then `images`. They join on the hotel's source ID (`hotels.ng` + `hotel_id`) and never on its name. Photos go in a folder inside the inbox; the manifest gives each one's path from the inbox.

Records are saved 250 at a time (photos 25). An import that is cut off goes on from its last saved batch. The same file twice changes nothing. Field names understood are listed at the top of `internal/guide/import.go`; others are kept in the raw copy.

**Undo.** The import centre has an Undo for each finished import (super admins). Hotels it brought in are archived, public or not; its photos and unapproved contacts are rejected. Hotels that joined or are being claimed stay, and so do details it only changed. Nothing is deleted: importing the file again brings everything back as new, to be checked again.

**Photos (T89, T92).** Being imported is not permission, so every photo starts private.

1. **One permission, once.** Write down one real document (letter, email, message, contract or licence): who gave it, when, what it allows, and the file if there is one. It can cover ticked photos, every photo of some hotels, or, for super administrators, **everything from one import**. Later photos of those hotels are covered by themselves. The document is never public.
2. **Publish All Eligible Photos** publishes every photo in the country that a permission covers, with one press. When it is off, the exact reason is beside it. A summary comes first. It is for super administrators.
3. Or choose: one photo, a page (ticks stay while you turn pages), a hotel, a town, a state, or everything in a filtered list ("Choose many").

Photos are left out, each with its reason, when no permission is written down, the file is missing or damaged, it is not settled which hotel it belongs to, another hotel has the same picture, or the hotel is archived.

The work runs by itself, 200 photos at a time, with speed, time and what is left. It goes on after a restart, and can be paused. Two jobs can't work on the same photos.

**Taking back.** *Unpublish* hides photos at once and leaves them waiting. *Reject* puts them in their own list. *Undo* puts back what a whole job did, except photos somebody decided about again since; it never shows a photo that may not be shown any more. Files are never deleted. Each job keeps a record of every photo (before, after, permission, who, when) that nobody can change: *Record for Excel* in Jobs.

**End a permission** and every photo that rests on it alone is hidden at once.

**What a photo shows** is worked out only from what the source called it ("Deluxe Room"). A person can correct it. No machine looks at the contents to say what is on it; that would need an outside AI service and your agreement.

**What the server does look for**, once for each photo and at half speed: damaged files, the same picture twice at one hotel, and pictures that may be a logo or a drawing. These are hints in the filters. They only change which photo is the cover.

**The cover** is the photo a person chose, else a clear, lying one of the outside, then the reception, a bedroom, the pool or another facility. Logos, blurred photos and bathrooms come last.

**Mending:** *It is of this hotel* settles a picture that several hotels have. *Move to another hotel* takes a photo to the right one, where it waits to be published; the old hotel's permission does not go with it.

**What follows by itself** when the hotel is public: its gallery and cover, lists and search, hotels close by, saved and recently viewed, the description read to blind visitors, the link preview, the facts for Google and the picture site map. A phone that has already loaded a photo may keep its own copy for up to a day, or 30 days for use offline; no page shows it any more.

The rules are in `whyBlocked` (`internal/guide/photos.go`), used by the list, the summary and the work alike.

**Reports from guests.** Each public hotel page has "Something wrong here?". Reports wait under Review queue, Reports. Check first: a report can be wrong, or come from a rival. One answer settles every waiting report on that hotel for the same reason. Only "Take the hotel off the site" changes anything for guests.

**One picture, one hotel.** The same picture can't be approved while another hotel also has it: it is a stand-in, or one of them has the wrong photo. Pictures of one plain colour are left out at import, and small or blurred ones are marked.

**A hotel with no number, a wrong number, or two people claiming it.** Nobody can give their own number to claim a hotel. They write from the Contact page; a reviewer finds the hotel's number from a source other than them, adds it on the hotel's record with how it was checked, and approves it. The claim then goes the normal way, with a document and a call back. For a change of owner or a stolen login, a super admin suspends the claim (online booking stops), checks, then restores it or approves the new one. Each step is in Review queue, History.

**Facilities.** "Free Wi-Fi", "Internet" and so on become one filter each, worked out inside the database (`0002_facilities.sql`, `facilities.go`). Guests are told to confirm with the hotel.

## Who may do what

- **Reviewer** (`hms cloud -data /var/lib/hms -create-admin EMAIL -role reviewer`): checks records only.
- **Super admin**: everything. Deciding who owns a hotel also needs a fresh code from an authenticator app (Hotel guide, Security). Once set up, signing in needs it too. A lost phone: run `-create-admin` again for that email on the VPS.

## Claiming a hotel

The code goes only to the mobile number a reviewer approved for that hotel. The claimant can't give another one. A right code makes the claim *pending*. A super admin then needs a document, a call back to the hotel, and an app code to approve it. One hotel has one owner; the database refuses a second. The owner then signs up in the normal way with the same phone, and their record is joined by itself. Suspending an owner stops online booking at once.

If the number is wrong or old, the hotel contacts us; a reviewer checks the proof, adds the new number and approves it.

## What guests see first

Hotels with the most to show come first in every list: a photo, then kinds of room, then phone, street address and map position, then A to Z. Kinds of room are shown as the source listed them, with a note to ask the hotel; the source's prices are never shown. The home page shows up to six of the fullest hotels (from six states where it can, three on a phone), a different six each day, four towns with many hotels from different parts of the country, and the first 12 states from A to Z with their real totals. "Use my location" gives the closest hotel of all and names the closest one that takes bookings first in the list under it. Where no position near them has been checked, it says so and offers their state's list.

Lists have numbered pages (`?page=2`), each with its own address and title; filtered lists (`?has=wifi,pool`) are kept from search engines. The JSON API still goes from mark to mark.

## Visitors (admin console, Visitors)

People each day, who is on the site now, what they do, the most wanted hotels (opened, found in searches, calls and directions tapped), what they search for, searches that found nothing, states, pages, time of day, where they came from, phone or computer, and a download for Excel. It covers the platform's public pages, with the directory on or off.

Only daily totals are kept, for 400 days. To count a person once a day the server holds a scrambled mark in memory, with a key that changes daily and is never written down. Searches that look like a phone number or an email aren't kept. People who share a connection and the same kind of phone may count as one, and a restart can count someone twice, so read visitors as close, not exact. Robots are left out when they say what they are.

## Going back

- **Hide it:** remove the `HMS_DIRECTORY…` lines and restart. Nothing else is affected.
- **Older version:** `hms.previous` runs with the new `control.db`; it ignores the added columns.
- **Remove the guide:** stop `hms-directory.timer`, move `/var/lib/hms/guide` away and restart. A new empty one is made.
- `guide.db` is in the nightly backup and comes back with `hms restore`.

## Measured (17 December 2026)

12,000 invented hotels (400 with photos, 4,000 with rooms), server and visitors on one two-core test machine:

| | One visitor | 20 at once, 95% are faster than |
|---|---|---|
| Home page | 1 ms | 26 ms |
| Search by a common word | 3 ms | 56 ms |
| Search for one hotel | 4 ms | 79 ms |
| A state's page | 7 ms | 132 ms |
| Nearest hotels | 4 ms | 98 ms |
| A hotel's page | 1 ms | 27 ms |
| A map view | under 1 ms | 13 ms |

Searching 15,000 hotels for one name takes 0.2 ms inside the database, against 15 ms before the full-text index (`hotels_words`).

On a simulated 4G phone (180 ms, 3 Mbps, processor slowed 4x) the home page, a search and a state's page showed their main content in 0.8 to 1.0 seconds and used about 90 KB without the map.

Importing and indexing 12,000 records took 3.5 seconds; photos take longer, about 13 a second. Memory was about 114 MB. These are laboratory figures, not the live VPS.

## Not done, or not known

- **V7 and V8** were seen on 18 December 2026. V7 has 10,935 hotels with a street address, 5,834 with kinds of room, and no phones or map positions. V8 found no contacts at all, so there is nothing in it to import. Lagos and Abuja hold exactly 1,000 each, so the source probably stops there and has more.
- **V7's photos are links to another site.** They aren't imported: they need permission, and files of our own.
- **Phones and positions from OpenStreetMap** can be imported as contacts (`hotel_id`, `latitude`, `longitude`, `phones`, `source`, `source_url`). They wait for a reviewer like any other. Its licence (ODbL) asks for the credit "© OpenStreetMap contributors".
- **Rights.** Photos and wording copied from another site need that site's or the hotel's permission. The system asks for it for every photo; it can't check it.
- **Pins** are checked against Nigeria's outer box, known town centres and swapped numbers, not against real state borders.
- **No address search (geocoding)** and no road distances: distances are in a straight line.
- **Photos are JPEG**, in two sizes, not WebP or AVIF: that needs another library.
- **Photo files and claim documents are not in the nightly backup**; only the database is. Keep the original exports.
- **The collecting programs** (V7, V8) stay separate. The console starts imports, not collecting.


## The hotel checker (T90)

It compares our records with other sources. **It only proposes.** A phone, an email or a position it finds waits on the record until a person approves it; an address changes only when a person presses "Use this address".

**Our own map (free).** The server reads hotels and landmarks out of the map file it already has (`internal/cloud/mapplaces.go`), once for each new map file. With that:
- "Propose positions from the map" gives a position to hotels whose name is on the map exactly once in the right state, and near the right town. All others are left alone.
- A record shows the nearest landmarks of each proposed position, in metres, so you can compare them with the address.
- A public hotel with an *approved* position shows guests what is near. Metres are in a straight line.

**The web (costs money).** An AI service (Anthropic's Claude, with its web search) looks a hotel up and gives its address, phones, emails, website and, if a page states one, its position. Each fact comes with its page. A fact whose page the search did not really return is thrown away (`KeepCheck` in `internal/guide/checks.go`). A phone on our blocked list is never taken. Only the name, address, town, LGA and state are sent.

To switch it on, a super administrator makes a key at console.anthropic.com, pays there, and puts it in under Hotel checker, Settings, with a number of hotels a day. The key is stored encrypted and is never shown again. A refused key or an empty account stops the checker and says so; a busy service is tried again by itself.

*Cost:* about $0.03 to $0.04 a hotel, worked out from the public prices in December 2026 and not yet measured on real hotels.

**Why not Gemini with Google Search?** Its terms, read in December 2026, don't allow keeping what it finds or building a list of places from it. That is exactly what a directory does. Have somebody who knows the law read the terms of any service before using its answers at scale.

**Not tested for real:** the AI service (tests use a stand-in) and reading the live server's map file (tests use a small made-up one).
