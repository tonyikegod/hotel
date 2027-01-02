# HMS: multi-hotel system in Go

One VPS serves all hotels. Each hotel can also run its own server on a
computer at the hotel, so it keeps working with no internet.

```
Guest ──▶ grandview.yourdomain.com ──▶ VPS (hms cloud) ◀── Owner dashboard (/owner/)
                                         │  ▲               ◀── Paystack webhook
                 hotel server dials out  │  │  long-poll: presence + booking requests
                                         ▼  │  change log: VPS copy of the hotel's data
                                    Hotel PC (hms edge) ◀── staff app: front desk PCs, phones (hotel Wi-Fi)
```

## The rules this code enforces

1. **The hotel server is the only place a booking is decided.** For online
   bookings the VPS asks the hotel server to hold a room, then to confirm it.
   The VPS never says "confirmed" by itself, so double bookings cannot happen.
2. **No internet at the hotel = no online booking.** The hotel server keeps one
   request open to the VPS. When those requests stop for 30 seconds, the
   hotel's page switches to "Online booking is paused, call us".
3. **A payment is never lost.**
   - A guest who pays online while the hotel is offline is told "payment
     received".
   - The booking is confirmed, and the payment is put on the bill, as soon as
     the hotel reconnects.
   - If the room was gone by then, the payment is flagged as a refund for the
     owner and shows as money owed on the guest's bill.
4. **Two machines cannot both sell the same rooms.** Pairing a new hotel server
   revokes the old one's token.
5. **One owner per kind of data.** Rooms and rates of a hotel with its own
   server are edited only on that server. The VPS keeps a read-only copy that
   powers the owner's dashboard.
6. **Cloud-only hotels** (no hotel server) use the same code and the same staff
   app, with the VPS copy as the main database.

## What each person gets

| Who | Where | What |
|---|---|---|
| Guest | `https://<slug>.ghms.ng`, for example `firsthotel.ghms.ng` | Photos, description, amenities, policies, map and WhatsApp; availability; book and pay now (Paystack) or pay at hotel |
| Front desk | Hotel server, `http://<hotel-pc>:8080` (cloud-only: `https://<slug>.ghms.ng/staff/`) | Home with today's jobs; Today's guests (arriving, leaving, in the hotel); search for a guest, room or booking code; new bookings in three steps and group bookings; bills (payments, charges, discounts, removing a line with a reason; "take payment and check out" on the last day), check-in and check-out, room board |
| Housekeeping | Same staff app, on a phone | My rooms: start and finish the rooms given to them, with the supplies used; the room board |
| Bar / restaurant cashier (`pos`) | Same staff app, on a tablet | Tap-to-order menu, open tables, pay cash/POS/transfer or charge to a guest's room, kitchen screen |
| Kitchen | Same staff app, on a screen in the kitchen | Tickets that refresh every 5 seconds: start → ready → served |
| Storekeeper (`store`) | Same staff app | Stock: receive deliveries, issue to departments, record counts, see what's low |
| Cashier (a role the hotel adds in Setup) | Same staff app | Find a guest's bill, take payments, print receipts, run a cash shift |
| Admin | Same staff app | Everything, plus setup (rooms, menu, staff, seasons, taxes), room power, reports, expenses and profit, activity log, online booking switch |
| Platform admin (you) | `https://ghms.ng/admin/` | Every hotel: online or offline, rooms, bookings and Paystack status; platform totals; suspend online booking, reset an owner's password, new pairing code, a hotel's activity log |
| Owner | `https://<slug>.ghms.ng/owner/` (or `https://ghms.ng/owner/`) | Today and monthly figures, bookings, live room board, bar sales, staff activity, cash shifts with any shortages, online payments and refunds, the booking page's text and photos, alert switches, Paystack and Telegram setup, connecting a hotel computer, and the hotel's subscription (pay now, automatic card payment, bills) |

**Staff roles and permissions**

- **Roles are sets of permissions.** Setup → Roles & permissions lists 41
  permissions in plain words (for example "Void bill lines" or "Switch room
  power on and off"), grouped by area.
- **The six built-in roles** start with exactly what they could always do.
  An admin can change what any of them can do, except Admin, which always
  has everything (so a hotel can never lock itself out).
- **The hotel's own roles.** Make a role based on a built-in one, for
  example a *Night auditor* who is front desk plus voids and reports, but
  can't make new bookings. The person sees the screens of the role it is
  based on.
- **One person.** Under Setup → Staff, give one person extra permissions or
  take some away. Changing their role puts them back to that role's.
- **Checked every time.** Permissions are worked out from the database on
  every request, so a change, or disabling someone, takes effect at once.
- **A refund is never more than the guest paid**, less what was already given
  back (T201). A payment can't be voided while a refund still rests on it.
- **Out of the box**, only admins can give discounts or refunds, void bill
  lines, whole bar orders or invoices, or check out a guest who still owes
  money. Bar staff can remove an item from an open order. Every void goes
  to the activity log, which is copied to the owner's dashboard.
- **Supervisor approval.** Under Setup → Roles & permissions, set an amount
  above which a void (bill line or whole order), or a discount or refund,
  needs a supervisor. The screen then asks for a supervisor's username and
  PIN, and the activity log says who approved it. Supervisors are people
  who can approve (admins, out of the box); each sets a 4 to 8 digit PIN
  under *Password*. Five wrong PINs lock it for 15 minutes; an admin can
  remove someone's PIN under Setup → Staff. Without a limit, nothing needs
  approval. PINs are hashed like passwords and never leave the hotel PC.

**Bar, kitchen and stock**

- **Stock follows sales.** A menu item can use up stock, e.g. 1 bottle per Star, or 0.25 kg goat meat per pepper soup. Selling takes it out of stock, and a void puts it back.
- **Counts show shortages.** When a stock count records what is actually on the shelf, any difference appears as a count line in that item's history.
- **Charge to room.** This posts one charge to the guest's bill, e.g. "Bar: 3× Star, 2× Suya". It only works for guests who are checked in.
- **Reports.** Bar sales paid on the spot count as money received. Sales charged to a room count once the guest pays their bill. Reports also show bar and restaurant sales by outlet.

## Layout

```
cmd/hms/                 one binary: `hms cloud` or `hms edge`
internal/hotel/          one hotel: rooms, bookings, holds, bills, housekeeping, reports, staff, activity log, change log
internal/staffapi/       staff app (API + screens in web/, Alpine.js, works with no internet)
internal/cloud/          VPS: signup, booking pages, Paystack, owner dashboard (owner_web/), hub for hotel servers
internal/edge/           hotel server: mounts the staff app, pairing, poll and sync loops
internal/link/           messages between VPS and hotel servers
internal/store/          SQLite open/migrate (WAL, synchronous=FULL for power cuts)
internal/auth/           PBKDF2 passwords, signed session tokens (standard library only)
internal/e2e/            tests that run the VPS, hotel servers, a fake Paystack and a fake Telegram together
deploy/windows/          the Windows setup file (GHMS.iss, build-setup.ps1) + install.ps1 by hand
deploy/linux/            systemd unit and Caddyfile for the VPS
```

Money is stored as integer kobo. A bill's balance is worked out as:

```
balance = room charge + charges − discounts − payments + refunds
```

Bill lines are never deleted, only voided with a reason. Once a day is
closed, its lines can't be voided either: correct them with a discount or
refund today (see [Closing the day](#closing-the-day-night-audit)).

Product choices made on the owner's behalf (default emails, how profit is
counted, automatic no-shows, closed-day voids, VAT inside bar prices, photo
backups) are written down, with the reasons, in
[docs/decisions.md](docs/decisions.md).

## Setup

The only third-party Go dependency is the pure-Go SQLite driver:

```bash
go get modernc.org/sqlite
go mod tidy
go test ./...
go build -o hms ./cmd/hms
GOOS=windows GOARCH=amd64 go build -o hms.exe ./cmd/hms   # for hotel PCs, no C compiler needed
```

(`-tags devsqlite` swaps in a small cgo driver over the system libsqlite3.
This is only for machines that can't download modules. Normal builds don't
need it.)

## Run it locally

```bash
export HMS_SECRET=$(openssl rand -base64 32)
./hms cloud -listen 127.0.0.1:8080 -public-url http://127.0.0.1:8080
# open http://127.0.0.1:8080, create a hotel, copy the pairing code

./hms edge -listen 127.0.0.1:9090 -cloud http://127.0.0.1:8080 -pair ABCD-EFGH
# prints the first admin password (or pass -admin-password)
# staff app:       http://127.0.0.1:9090/
# owner dashboard: http://127.0.0.1:8080/owner/
```

To look at every staff screen the way staff will (all roles, phone to big
screen, light and dark), and to count the taps for six everyday jobs, run
the dev-only checker. It starts its own demo hotel; never point it at a real
one. It needs Python, Playwright and Chrome:

```bash
python3 tools/uicheck/uicheck.py --hms ./hms          # screenshots in tools/uicheck/out/
python3 tools/uicheck/uicheck.py --hms ./hms --taps   # tap counts
```

The public pages and the owner's dashboard have the same check, at seven sizes,
light and dark (T250). `HMS_SHOTS=folder` keeps the pictures, `HMS_AXE=axe.min.js`
adds the accessibility rules and `HMS_SLOW_ROUNDS=5` times the pages on a slow phone:

```bash
go test -tags uicheck ./internal/e2e -run '^TestGuestPagesBrowser$' -count=1 -v
```

It fails (and lists each screen) on console errors, sideways scrolling,
overlapping text, tap targets under 44 px, text under 14 px, text contrast
under 4.5:1 (3:1 for large text) in light or dark, a button or field left
behind a fixed or sticky bar, an empty list with no message, layout shift
over 0.1, and raw values (ISO dates, 24-hour times, codes, kobo, "(s)").
Once per person it also checks every menu item can be reached on a 1280 px
screen 700, 800 and 900 px tall, and that the app shows "Can't reach the
hotel computer" (not Sign in) when the hotel PC stops answering.

Words on screen follow `docs/ui-words.md`; the look follows `docs/design.md`.

**When the hotel PC can't be reached.** A phone or computer that is signed
in but can't reach the hotel PC (switched off, unplugged, or the device is
on another Wi-Fi) shows "Can't reach the hotel computer" with what to check,
a Try again button and a retry every 10 seconds. The person stays signed in
and goes back to the same screen when it answers. If the connection drops
while someone is working, a banner says so and the screen keeps what they
typed. For a hotel with no hotel PC, the message names allhotel.ng and the
device's internet connection instead.

## Online payment (Paystack)

Guest checkout shows dates, adults and children, room charges, taxes and the
stay total. The hotel checks capacity and recalculates the price when holding
the room. Search prices are starting nightly rates. Check the hotel page for
actual availability and the total. Online checkout covers one room at a time.

Update hotel PCs before the VPS for this release. Older PCs cannot handle
multi-guest requests and cannot check a submitted quote on a single-guest
request. A multi-guest request to an older PC stops with an update message.
No new settings, dependencies or database migrations are needed.

If checkout has already started, check the original payment and the booking
before trying again. A pending payment does not say whether the guest was
debited. Do not ask the guest to pay twice.

**When nobody tells us (T192).** Paystack's notice can be lost and a guest can
close the page. The VPS then asks Paystack itself, five times over six hours,
before a checkout counts as abandoned. No answer is never taken as "not paid".

**When the money doesn't fit.** A room is confirmed only when Paystack shows
the exact amount, in naira, for the hotel account the checkout was made for.
Anything else is put aside: the guest is told not to pay again, and finance
staff see it in Console → Guest payments → To check, where they ask Paystack
again or close it with a note.

**When a refund is due.** The platform never sends money back by itself. Pay
the guest back, then record the refund on the booking's bill at the front desk.
"Refund needed" closes by itself when the bill shows it. Refunds made in the
Paystack dashboard are followed through Paystack's signed notices, and a failed
one alerts the owner. Turn on the `refund.*` events for the same webhook.

1. **Platform keys.** On the VPS set `HMS_PAYSTACK_SECRET` (your `sk_live_…`
   key). Also set `HMS_PAYSTACK_WEBHOOK_SECRET` (the `whsec_…` signing
   secret) if your Paystack dashboard has one. Both the newer
   `Paystack-Signature` header and the older `X-Paystack-Signature` are
   checked.
2. **Webhook URL.** In the Paystack dashboard, set it to
   `https://yourdomain.com/paystack/webhook`.
3. **Hotel subaccounts.** Create a subaccount for each hotel with its bank
   details and your commission percentage. The Paystack dashboard or their
   API both work.
4. **Owner setup.** The owner enters the `ACCT_…` code under
   Settings → Online payment. Their booking page then shows "Pay now", and
   money settles to the hotel's bank.

The guest's return from Paystack is never trusted on its own. The VPS calls
Paystack's verify endpoint, or relies on a signed webhook, before treating a
payment as real.

## Moving a hotel from the old system

Export the old MySQL database with `mysqldump` or phpMyAdmin (SQL format),
stop the hotel server, then run:

```bash
hms import -dump old_hotel.sql -data C:\HMS\data -dry-run   # shows what would be imported
hms import -dump old_hotel.sql -data C:\HMS\data            # does it
```

**What comes across:** room types, rooms (with cleaning or out-of-order state),
guests with their ID, nationality and address, bookings with purpose of visit,
party size and car plate, completed payments, bill extras and discounts, stock
(as opening balances), the bar and restaurant menu, and staff with their roles.

**Old passwords can't be moved.** Every staff member gets a new password,
which the import prints.

**Problems are listed, not hidden.** For example:

- rooms whose room type is missing,
- bookings with no room assigned,
- check-out dates that make no sense,
- payments that never completed.

**One step.** The import is a single transaction into an empty hotel, so
either all of it lands or none of it does. Once the hotel server is paired,
everything uploads to the VPS copy.

## Changing a stay, late check-out and overstays

**Change stay**, on any booked or in-house stay, moves the dates or the room
in one step. The room must be free for the new nights.

**For a guest already in:**
- Only the departure date and the room can change.
- A room where another guest is still checked in can't be used.
- The old room is marked for cleaning, and room power follows the guest.

**Price, with a preview before saving:**
- **Keep** (the default): nights that stay keep what the guest pays now,
  added nights come from the price list, and removed nights come off at the
  stay's average rate.
- **Price list for the whole stay:** for upgrades.
- **Special rate:** one rate for every night.

**History.** The booking holds the new dates, room and room charge, so
occupancy, revenue and taxes stay right. Every change is kept and printed on
the bill under "Changes to the stay": what changed, who changed it and why.

**Check-out time and late check-out.** Under Setup → Check-in & out, set the
check-out time and a late check-out fee: a fixed amount, or a percentage of
one night of the stay. **Late check-out** adds the fee to the bill once per
stay.

**Overstays.** Guests still in after the check-out time are flagged on Today.
To charge the extra nights, change the stay. While they are still in, the
room isn't sold online for tonight: online booking counts the room as taken
until they are checked out. The front desk can still book tonight for
someone expected later, but can't check them in until the room is empty.

**Arriving early.** A booking can't be checked in before its arrival date:
the guest would be in a room for a night nobody booked, which could still be
sold. Change the arrival date to today first; that checks the room is free
tonight and adds the night to the bill.

**Cancellations and no-shows.** Under Setup → Check-in & out, each hotel sets
its rule: free cancellation until a number of hours before arrival (24 by
default, counted from the check-in time on the arrival day), and what the
hotel keeps after that or for a no-show: everything paid (the default) or one
night. The hotel never keeps more than was paid, or more than the room price,
and no tax is added to what it keeps.
- Before cancelling or marking a no-show, the question says what the guest
  paid, what the hotel keeps and what is due back.
- The amount kept is fixed when the booking is cancelled, so changing the
  rule later never changes an old bill (rule 8). A refund due shows on the
  bill as money owed to the guest, as before.
- The same rule applies to no-shows marked at Close the day.

**When a guest needs help (T188).** The private booking page a guest gets by
SMS or email now says plainly where the booking stands (confirmed, you are
staying, cancelled…), what was paid back, and what the hotel still owes them.
**Get help with this booking** sends the hotel a request with its own number
(HR-…).
- The owner gets an alert and answers under **Guest help** in the owner
  dashboard, with the booking and its figures beside the conversation. Private
  notes are never shown to the guest.
- The guest gets one SMS or email saying there is an answer; more answers
  cost nothing until they have opened it.
- The hotel should answer within 2 hours for arriving or room problems during
  the stay, 24 hours otherwise. After that the guest may ask ghms.ng to look
  too, and only then can platform support read the request
  (Console → Guest help).
- A request never changes the booking or the bill. Refunds, date changes and
  cancelling are still done at the front desk.
- Card numbers typed by mistake are removed before anything is saved.
- **From the front desk (T190).** Admin and front desk staff answer the same
  requests in the staff app under **Guest help**; the menu shows how many are
  waiting. The hotel sees which person answered, the guest sees only the
  hotel. The inbox has a separate private-note composer and protects
  unsent text when switching requests. If a send may have arrived but the
  connection dropped, retry the exact action from the same tab; it is not
  sent twice. A stale conversation is refreshed without losing the draft.
  Drafts stay in this signed-in session only and are cleared on logout.
  A hotel PC needs the internet for this screen and nothing else.
  Run the dependency-free UI regression suite with
  `node --test tools/test_guest_help_ux.js`.
- **A link in the wrong hands.** Staff or the owner can replace a booking's
  private link. The old one stops working at once and the new one goes to the
  phone or email on the booking, at most three times a day.

**Compare hotels (T191).** Guests tick two to four hotels in the search
results and see them side by side for the same dates and party: a free room or
not, the total for the stay with taxes, free cancellation, ratings and
facilities. The figures are the ones search shows. What a hotel hasn't told us
says "Not listed", never "no", and no hotel is named the best.

**Lost booking code.** On the hotel's page, **Find my booking → I don't have
my booking code** texts the link to the phone number on the booking, once a
day. The page says the same thing whether or not that number has a booking.

**Doubles in the directory (T196).** When two records are decided to be one
hotel, the address of the one put away leads to the one kept. A super admin can
take the decision back under Console → Review → Possible doubles → Decided to be
one hotel; the record is again what it was, with a reason in the history.

**A second look at reviews (T195).** The reviews page starts with what guests
mention most in the last twelve months: how many, how those guests rated their
stay, and a sentence from each side, copied from reviews and never written by
us. It needs three reviews on a topic. Under Console → Guest reviews → Removed
a removed review can be put back, with a reason in the activity log. With
`HMS_REVIEW_APPEALS=1` a guest sees on their booking page that their review was
removed and may ask once for a second look; it is off until the owner agrees.

**Questions guests ask (T194).** Under Booking page an owner answers fourteen
questions guests ask before booking (light, hot water, Wi-Fi, breakfast,
parking, late check-in, steps, wheelchair users and so on) and can add up to
ten of their own. Guests see each answer with its month on the hotel's page, on
`/questions` and when comparing hotels; what nobody answered is listed as not
known, never as "no". A yes also counts in the search filters. When an answer
goes against the amenities list, guests are told to ask until both agree. After
six months the owner is asked to read the answers again; nothing is hidden.

**Working on requests together (T193).** Anyone who may answer can take a
request, take it over, give it back or mark it urgent (first in the list, no
deadline changes). Whoever answers first has it. The guest never sees any of
this. The screen says whether the message to the guest is on its way, was
passed to the SMS or email company, or could not be sent. The words of a
request that is over are kept for good unless `HMS_HELP_KEEP_DAYS` says for how
many days (at least 90); what was done, and when, always stays.

**Private links (T197).** A replaced link opens nothing, anywhere: the page
about the bank transfer ends with it, and no page shows the new one, which only
goes to the phone or email on the booking. Links work for as long as the
booking exists unless `HMS_LINK_DAYS` says how many days after check-out new
ones stop (at least 90, as a guest may ask for help that long). Links made
before it was set never end. A guest whose link ended opens the booking again
with its code and phone at **Find my booking**; that link works for a week.
Guests who booked with an email and no phone can have a lost link sent there.

**Reviews (T189).** After check-out the guest gets a private, one-use link.
They give a rating and a comment, and may rate cleanliness, staff, comfort,
location, facilities and value; what they skip counts as "not rated", never
as zero. The hotel's page shows the average (from three reviews on), how the
ratings are spread and the month of the stay. **See all reviews** lists every
one, newest first, and finds those that mention water, light, noise and other
topics or a word. The hotel can reply, not remove. Guests and the hotel can
report a review; it stays up until a person decides under Console → Guest
reviews → Reported, and the decision goes in the activity log.

## Group and multi-room bookings

For a wedding party, a company team or a choir: **Groups → New group
booking**.

- **Booking.** Give the group a name, an optional company and a contact
  person, the dates, and tick the rooms.
  - A room can have its own guest's name; otherwise it is booked under the
    contact.
  - A room can have its own rate per night; otherwise the price list
    applies, weekends and seasons included.
  - **All the rooms are booked, or none are.** If one has just been taken,
    nothing is booked, and the message names the room.
- **One bill.** The group's page adds up every room: room charges, bar and
  other charges, taxes, payments and what is still owed, room by room.
  **Print group bill** prints it.
- **Payments.**
  - A payment for the whole group is shared out over the rooms that owe, in
    room order. Anything over what the group owes stays as credit on the
    first room still staying.
  - A payment with a transfer or POS reference counts once, even if it is
    sent twice.
  - To pay for one room only, open that room's bill as usual.
- **Check in and check out together.**
  - **Check in** checks in every room still to arrive, all or none. The
    registration details the hotel requires are checked for each room, and a
    refusal names the room.
  - **Check out** checks out every room that is in. The group has one bill:
    a room that owes is covered if another room of the group has paid
    enough. While the group owes money, only an admin can check it out
    anyway, as for one room.
- **More rooms later.** **Add a room** books another room for the group, on
  dates of its own if needed.
- **Everything else is unchanged.** Each room is still an ordinary booking,
  so moving rooms, changing dates, invoices and reports work as before. A
  room's bill and the bookings list show which group it belongs to.
- **Alerts and the activity log.** The owner gets **one** Telegram alert per
  group action (booked, paid, checked in, checked out), not one per room.
  Each action is in the activity log, and a forced check-out says how much
  was left owing.

## Hotel profile

**Setup → Hotel profile** (admins) holds:

- **Contact details:** the address, phone, email and website.
- **The logo.** Any JPEG, PNG or GIF up to 3 MB is shrunk to at most 400 px
  and about 100 KB. A picture with a transparent background stays PNG;
  others become JPEG.

The check-in and check-out times, the late check-out fee and the required
registration details stay on **Check-in & out**. The invoice and receipt
text stays on **Invoices & receipts**.

All of these now live in one shared profile:

- **Copied to the VPS.** The public booking page shows the logo, address,
  phone (tap to call), email, website, and the check-in and check-out times.
  Guests' confirmation emails give the address and times, and the SMS gives
  the hotel's phone. Where a detail is empty, the sign-up details are used.
- **On printouts.** Invoices and receipts print the logo.
- **Kept through a restore.** A replacement PC gets it all back. Before this,
  the check-in rules, check-out time, late fee and invoice text were kept
  only on the hotel PC and lost with it.
- **Kept through the upgrade.** The upgrade copies the old settings in.

Every change is in the activity log. The profile holds nothing secret,
because guests can see all of it.

## Hotel enquiry concierge

Contact us includes a guided, free hotel search assistant. It recognizes over
200 room, amenity and hotel-service phrases, including local expressions and
common misspellings. It distinguishes prospective guests, hotel owners, job
seekers and existing booking/account support. Guests can confirm an inferred
town/state and budget, or share approximate location with browser permission
and choose a strict 5, 10 or 25 km radius. The assistant uses the existing
catalogue and directory, requires all selected amenities, and separates up to
eight online-booking options from up to eight local alternatives requiring
confirmation. Optional dates, guests, room count, nightly budget and online-only
filter narrow results. A full-search link and human support remain available.
Searches are not stored as leads, require no phone number and use no external
AI or new dependency. Popup results have a normal HTML fallback. Distances are
straight-line only; directory prices, unavailable or unsupported service
details and specific room types must be confirmed by the hotel. No booking or
payment is made by the assistant.


## Booking page: photos and details

The owner fills in the hotel's booking page in the owner dashboard, under
**Booking page**. It works the same for hotels with and without their own PC,
because the page and its photos are kept on the VPS.

- **Description:** up to 2,000 characters. Its first lines also become the
  snippet in Google results and in link previews.
- **Amenities:** one per line, up to 30. They show as tags.
- **House rules:** the owner answers Allowed or Not allowed for smoking in
  rooms, pets, parties and loud music, visitors in rooms, outside food and
  drinks, and children. Guests see each answered rule with ✓ or ✗ in words;
  a rule left as "Not said" isn't shown.
- **Other rules and notes:** up to 3,000 characters, shown under the house
  rules (this was "Policies").
- **Map link:** a `https://` link, for example from Google Maps' Share
  button. Without one, **View on map** searches Google Maps for the address.
- **Social links (T239):** under **Settings → Your web address and social
  links**: Facebook, Instagram, X, TikTok, YouTube, LinkedIn, Threads, Snapchat,
  Pinterest and Telegram. The owner types the page's name or pastes its link;
  only that network's own address is accepted, and tracking is cut off. Each
  shows with an icon under **Follow us** on the hotel's page and goes to search
  engines as `sameAs`; one that isn't added never shows. The icons are plain
  pictures of our own, not the companies' logos (`page_icons.go`). API: `GET` and `POST /owner/api/social`.
- **The Settings page (T239)** is grouped rows (hotel computer, page and bookings,
  messages, passwords, records). Each says its state and opens on a click. A
  hotel computer that never connected is first and open.
- **WhatsApp number:** written the usual way (0803 123 4567). It adds a
  **Chat on WhatsApp** button with a ready-made first message. While online
  booking is paused, the notice offers it too.
- **Cover photo:** the large photo at the top, also used for link previews.
  A new cover replaces the old one.
- **Room photos:** up to 6 for each room type, shown as a strip on that room
  type's card. Tapping one opens it bigger.
- **Sliding room pictures.** Near the top of the page, the room photos move
  slowly across the screen on their own, with each room's name and price.
  The strip takes one photo from each room type in turn, up to 20. A finger
  or mouse resting on it stops it. Tapping a picture opens it bigger over the
  whole screen, edge to edge, with square corners. A solid bar at the top
  holds "2 of 7" and ×; a solid bar at the bottom holds the previous and
  next arrows, the room and price, and a **See this room** button. Nothing
  floats over the picture. Close it with × or the phone's back button. It's done in CSS alone, as public pages run no script. Phones load
  the 800 px picture and computers the 1600 px one, and only when it's
  opened. People who have turned off motion on their phone get a strip they
  swipe themselves instead.
- **Room details:** each room type's bed (single, double, queen, king or two
  single beds), what is in the room (air conditioning, Wi-Fi, TV, fridge,
  own bathroom, hot water, work desk, balcony) and a short text of up to 300
  characters. Guests see them on the room's card. The hotel's admin sets
  them in the staff app under Setup → Room types; they belong to the hotel's
  own database, so for a hotel with its own PC they reach the page through
  the usual copy to the VPS. For a hotel without one, the owner can also
  change them in the owner dashboard.

**Photos.** Owners can upload straight from their phone: JPEG, PNG or GIF,
up to 10 MB each.
- The VPS turns each photo upright, as phones store many photos sideways.
- It keeps three sizes, all JPEG: 1600 px (full size and link previews),
  800 px (the cover, and the bigger view on phones) and 400 px (thumbnails).
- **Each photo is compressed as far as it can go without looking worse.**
  Every size is saved at a few qualities and compared with the original
  using SSIM, the usual measure of how alike two pictures look. The
  smallest file that still looks the same is kept. Plain photos shrink a
  lot; detailed ones keep more. No photo is ever bigger than the old fixed
  setting (quality 80, or 72 for thumbnails). In tests the 1600 px and 800 px
  sizes came out about a quarter to a third smaller. Existing photos are
  unchanged; upload one again to shrink it. This adds under a second per
  upload.
- Re-saving removes camera data, including any GPS position.
- Each hotel can have up to **40 photos and 20 MB**. A typical phone photo
  takes about 400 KB for all three sizes.
- Only one photo is processed at a time, because a very large photo briefly
  takes a few hundred MB of memory.
- Files are kept in `data/media/<hotel id>/`, with random names. Deleting a
  photo deletes its files. Files left behind by a crash are removed when the
  VPS starts.
- The platform admin console shows each hotel's photo count and disk use.
- Photos are in the VPS's nightly backup (new ones only); see [Backups](#backups).

**Search engines and link previews.** The hotel page has:
- a title, a description and a canonical address;
- Open Graph and Twitter tags, so a link shared on WhatsApp or Facebook
  shows the cover photo (or the logo), the name and the description;
- schema.org `Hotel` data for Google: address, phone, times, photos and
  amenities.

Booking confirmations are marked `noindex`.

**Speed.** The page runs no script, and its HTML is about 13 KB (under 4 KB
compressed) with 3 room types and 8 photos. Only the cover loads at once;
room photos load as the guest scrolls. With a phone-sized test photo,
Lighthouse on mobile scored 100 for performance, accessibility, best
practices and SEO.

## Reports and charts

**Home page (admins and anyone who can see reports).** Two charts for the last 30 nights, tonight
included: room revenue and occupancy. Hover or use the arrow keys to read a
night. Below them is a list of where the guests arriving in that time
booked: online, walk-ins (booked at the desk on the day) and reservations
made at the desk earlier. The charts are plain SVG drawn by the app, with
no chart library and nothing loaded from the internet.

**Reports page (admins).** Choose a month, or tick *Choose dates* for any
period up to 366 days. The tabs are:

- **Rooms:** occupancy, room revenue, average rate (ADR), revenue per room
  (RevPAR), arrivals, cancellations and no-shows, with the two charts and a
  night-by-night table;
- **Money received:** each day by payment method. It counts bill payments
  less refunds, plus bar sales paid on the spot (each part of a split bill
  under its own method). Its totals match Rooms.
- **Bar & restaurant:** sales by outlet, payment method, staff member (who
  took the order) and item, plus voided orders and the discounts given;
- **Tax:** each tax at each rate, with what it was charged on, from the
  bills closed in the period. These are guests who checked out, plus
  cancellations or no-shows that kept a charge. Each bill's taxes are
  exactly the ones on that bill. A bill counts on the day the guest
  actually checked out, so a guest who leaves early is counted that day.
  Guests still in the hotel are counted when they check out. For a tax
  marked *already included in bar and restaurant prices*, a second table
  shows how much of that tax is inside the period's bar and restaurant
  sales (₦750 of VAT at 7.5% inside ₦10,750). Otherwise bar sales paid on
  the spot carry no tax in this system.
- **Stock value:** what the store holds now, at cost price;
- **Booking sources:** the same split as on Today, for the period.

**CSV downloads.** Every table has *Download CSV*. The files open straight
in Excel. They are UTF-8 with a byte-order mark, so "₦" and accented names
show correctly. Amounts are plain naira numbers with two decimals, so they
add up, and each file ends with a total row. Text that Excel would run as a
formula (a guest typed as "=…") is made harmless with a leading apostrophe.

## Expenses and profit

**Expenses** (staff app) records money the hotel spends: diesel, salaries,
repairs, supplies and so on.

- **Recording.** Each expense has a date, a category, an amount, how it was
  paid (cash, POS, transfer or other), who paid, what it was for and a
  receipt number.
  - The date can be up to a year back, because receipts often arrive late,
    but not in the future.
  - Categories are typed freely, with the hotel's own categories suggested
    first. "diesel" and "Diesel" count as one.
- **Mistakes** are voided by an admin, with a reason. The expense stays on
  the list, crossed out, and stops counting. Nothing is deleted.
- **Who sees what.** Salaries are in there, so:
  - the front desk can record an expense, and sees only what they recorded
    today and yesterday;
  - admins see every expense, by month, with totals by category, and can
    download the month as a CSV for the accountant (voided lines are
    listed but not added up).
- **Reports → Profit** (admins only):
  - **Earned:** room nights stayed in the period (as in the Rooms report),
    bar and restaurant sales, and other charges on guests' bills, less
    discounts. Taxes are left out, because they belong to the government,
    including any tax already inside bar and restaurant prices. Bar orders
    charged to a room count once.
  - **Expenses** dated in the period, by category.
  - **Profit or loss:** earned minus expenses, and profit as a share of
    earnings.
  - **Money received**, shown alongside: what guests actually paid in the
    period. A guest who stays in one month and pays in the next is earned in
    the first month and received in the second.
  - **Month by month:** the twelve months up to the chosen one.
- **Activity log and VPS copy.** Every expense and void is in the activity
  log. Expenses reach the VPS copy and come back on a restore.

## Closing the day (night audit)

**Close the day** (front desk and admins) closes each hotel day once it is
over, from midnight, one day at a time and oldest first. Before closing, the
page shows:

- the day's figures (rooms sold, room revenue, bar and restaurant, money
  received by method), from the same calculation as Reports;
- **Didn't arrive:** guests due by that day who never checked in. The desk
  ticks those who are not coming. They become no-shows and their rooms are
  freed. Guests left unticked stay booked and are listed again the next night;
- **Still in after their departure date**;
- a warning when bar or restaurant orders are still open.

Closing freezes the figures, records the no-shows and the lists, and writes
an entry in the activity log. A day closes once only. After that, nothing
more can be added to it: bill lines and bar sales are always dated now, and
if the computer's clock goes back past a closed day they are refused with a
message to check the clock. Money already paid online is always recorded.
Bill lines dated on a closed day can't be voided (the bill shows "Day
closed" instead of Void, and the API answers `day_closed`). To correct a
closed day, add a discount or refund to today's bill. Each
closed day can be printed as an end-of-day report for the night auditor and
manager to sign.

**Automatic close.** An admin can switch on an automatic close at a time from
00:00 to 11:59. Each day it closes every day that is over and still open,
catching up if the computer was off. Guests who didn't arrive **and paid
nothing** become no-shows, so their rooms can be sold; guests who paid a
deposit or paid online stay booked and are listed for the desk. An admin can
untick "Mark guests who didn't arrive and paid nothing as no-shows" to have
the automatic close mark none. Hotels with
their own PC close the day on that PC; for hotels without one, the VPS does it.

**Today page.** Once a hotel has closed a day, Today reminds the desk when
the previous day hasn't been closed yet. With the automatic close on, the
reminder only appears if the close has fallen behind.

**Owner's morning summary.** Once a day is closed, the Telegram summary uses
the figures it was closed with. It also says who closed the day, and lists
the no-shows, the guests left open and the overstays. If the hotel closes
days but hasn't closed yesterday, the summary says the figures may still
change.

## Guests

**Guests page.** Lists the most recent guests first. Search by name, email,
company, ID number or phone number. A phone number can be typed any way:
"0803 123 4567", "+234 803 123 4567" and "08031234567" all find the same guest.

**Guest profile.** Shows the guest's stays, the date of their last arrival,
what they have paid across all stays, their ID and address, and notes for the
desk (for example "prefers a quiet room"). The front desk and admins can edit
the details and notes; the change is written to the activity log, without the
ID number.

**Returning guests.** On New booking, as the desk types a name or phone
number, guests who have stayed before are offered. **Use this guest** fills in
their contact details and ID, shows their notes, and puts the new stay on the
same profile.

**Merging duplicates.** When the same person was booked twice as a new guest,
the profile shows the other record with the same phone number. An admin can
merge it: its bookings move to this guest, empty details are filled in from
it, notes are joined, and the merge is written to the activity log. The old
record stops appearing in searches, and links to it open the guest it was
merged into. Merges can't be undone.

## Invoices and receipts

**Invoices.** **Make invoice** on a booking saves a numbered copy of the bill as
it is now.

- **Numbers:** they run in order for each hotel and year (`INV-2026-00001`),
  with no gaps even when two desks invoice at the same moment. A number is
  never reused.
- **Billing a company:** type its name and address under **Bill a company**,
  and the guest's name still shows on the invoice.
- **Status:** an invoice is paid or unpaid; the front desk can mark it either
  way. Only an admin can **void** one, with a reason.
- **When the bill changes:** the invoice doesn't change with it. Void it and
  make a new one.
- **Invoices page:** lists invoices by date and status, with unpaid and paid
  totals.

**Printing.**
- **Invoices** print on A4, with the hotel's address, contacts and tax number
  at the top and bank details at the bottom (set in Setup → Invoices &
  receipts). They are stamped PAID or VOID.
- **Bar, restaurant and guest payment receipts** have a preview with 58 mm, 80 mm and A4 choices. Use **Print / save PDF** in the device print dialog; choose matching printer paper, 100% scale and turn off browser headers/footers. Preview works offline; selecting a paper size does not modify hotel settings.

## Booking calendar

**Calendar** shows every room down the side and 2 weeks or 30 days across.

**What the bars mean:**
- Each booking is a bar, coloured by its state: booked, in house, an online
  booking waiting for payment, or a guest who has left.
- A bar runs from the middle of the arrival day to the middle of the departure
  day, so changeover days show both guests.
- Each day's header shows how many rooms are still free that night.

**What you can do:**
- Click a bar to open the booking.
- Click a free day in the future to start a booking for that room and date.
- Move a week at a time, jump to today, or pick a date.

**Speed and phones:** a 100-room hotel's 30-day view loads and draws in about
0.2 seconds. On a phone the room numbers stay in place while the days scroll
sideways.

## Guest registration and the police register

Hotels must keep a register of guests for the police and immigration. The
desk records:

- **On the guest:** ID type (NIN, international passport, driver's licence,
  voter's card or other), ID number, nationality, home address and company.
  These are kept for the guest's next stay.
- **On the booking:** purpose of visit, arriving from, going to, vehicle
  plate, and the number of adults and children. The time of check-in is
  recorded too.

**Required fields.** Under Setup → Check-in rules, the hotel ticks which
details must be filled in before a guest can be checked in; the usual choice
is ID, nationality and address. Pressing Check in on a guest with missing
details opens the registration card. A walk-in booking asks for the same
details. Nothing is required until the hotel chooses, and the rules are kept on
the hotel PC; set them again after restoring a replaced PC.

**Printing.** Each booking prints an A4 **Guest Registration Card** for the
guest to sign. **Guest register** prints every check-in for a day, a week or a
month (up to 3 months), in A4 landscape, ready for the manager's stamp.

**Privacy.** ID numbers are only shown to front desk and admin staff. They are
never sent in SMS, email or Telegram, and never written to the activity log.
They are copied to the VPS with the rest of the hotel's data, so a replaced PC
keeps its register.

## Prices: weekends, seasons and taxes

- **Weekend rate:** each room type can have a separate Friday and Saturday night rate.
- **Seasons:** a season covers a range of nights, such as Christmas or a
  concert weekend. It either sets a fixed price or changes the price by a
  percentage. A season for one room type wins over a season for all types.
- **Desk overrides:** the front desk sees the price of each night when
  booking and can type a special rate instead.
- **Taxes:** VAT 7.5%, service charge 10% and so on are added to bills, quotes
  and online prices. Each tax is charged on the room only, or on the room plus
  extras. A tax applies to stays that check in on or after its start date, so
  adding, changing or stopping a tax never changes a bill that is already
  settled. If a guest has already checked in on a day the change would
  cover (today included), adding, stopping or restarting a tax starts
  tomorrow instead, and changing a tax's rate, base or bar setting makes a
  new version from tomorrow at the earliest, so that guest keeps the old
  one. The app says when this happens. A tax nobody has stayed under yet (a
  typo fixed the same morning) is simply corrected. Online guests pay the
  total including taxes.
- **Taxes inside bar prices:** tick *Already included in bar and restaurant
  prices* on a tax charged on room + extras (usually VAT). Bar and
  restaurant items charged to a room then don't get that tax added again,
  and Reports → Tax shows the tax inside the bar sales. Like any tax change,
  ticking it starts from tomorrow once guests have arrived under the tax,
  and they keep the old way.

## Guest confirmations (SMS and email)

On the VPS, set these to send messages from the platform:

- **SMS (Termii):** `HMS_TERMII_KEY` and `HMS_TERMII_SENDER`. The optional
  `HMS_TERMII_CHANNEL` is `dnd` for transactional messages; your sender ID
  must be approved for DND first. `HMS_TERMII_URL` is the base URL shown in
  your Termii dashboard.
- **Email (SMTP):** `HMS_SMTP_HOST`, `HMS_SMTP_PORT`, `HMS_SMTP_USER`,
  `HMS_SMTP_PASS` and `HMS_SMTP_FROM`.

Guests who book online get their booking reference, dates, total and the
hotel's phone number. If a payment came too late to keep the room, they are
told a refund is coming. Each owner can switch guest messages off.

SMS text avoids "₦" and long dates so each message fits in a single
160-character part.

## Housekeeping: rooms to clean, inspection and supplies

Each day a supervisor (front desk or admin) gives rooms out to housekeepers
on the **Housekeeping** page. Find rooms by number or type, then choose
**Select matching unassigned dirty rooms**, or tick individual rooms. The
selection count includes all pages; choose a housekeeper and press
**Assign rooms**. Changing the day clears the selection, and rooms with
started tasks or do-not-disturb are not selectable. Rooms out of order
cannot be assigned for cleaning today. Rooms
can be given out for today and up to 7 days ahead. A room not started yet
can be moved to someone else (or taken back); a room already being cleaned
can't.

Housekeepers log in on a phone and land on **My rooms**: only their own
rooms, each showing whether a guest is staying or leaving today. Tap the
status counters to filter the queue, search by room or housekeeper and
use **View on hold** to see rooms which are out of order or do not disturb.
A failed refresh shows a retry message instead of an empty task list.

- **Start cleaning**, then **Finish cleaning** (or straight to Finish cleaning).
- Finish cleaning opens the room type's **standard supplies** (for example 2 soaps
  and 1 toilet roll), already filled in. The housekeeper changes the numbers
  to what they really used, adds anything else, and can leave a note
  ("towel torn").
- The supplies **come out of stock** at once, as a stock move marked
  "Housekeeping, room 101" (reference `HK-<job>`), in the housekeeper's name.

A **supervisor then inspects** the room. **Pass** makes it inspected (ready
to sell). **Send back** needs a reason and returns it to the same
housekeeper, who sees the reason on their phone. Nobody can inspect a room
they cleaned themselves, and housekeepers can no longer mark rooms
"inspected" by hand on the room board.

The room's cleaning state on the room board follows the job:

| Job | Room |
|---|---|
| To clean | dirty |
| Cleaning | cleaning (counted with "Rooms to clean" on Today) |
| Done | clean |
| Inspected | inspected |

Rooms out of order are left alone and can't be started.

- **Standard supplies:** admins set them per room type at the bottom of
  the Housekeeping page, choosing from stock items.
- **Supply report** (front desk and admin): the supplies used in a period,
  **by room** or **by housekeeper**, with their cost. Each use keeps the cost
  it had that day, so a later price change doesn't rewrite the past.
- The activity log records rooms given out, inspections and changes to
  the standard supplies.
- Jobs, supplies and standards are copied to the VPS and come back in a
  restore.

The housekeeping supervisor is anyone with "Give rooms to housekeepers and
inspect them" (admins and the front desk, out of the box). A head
housekeeper can be given it under Setup → Roles & permissions.

## Maintenance requests

Anyone on the staff can report a fault on the **Repairs** page: in a room
or somewhere else (the kitchen, the generator...), with how urgent it is
(low, normal, high: today, urgent: now). The repair queue opens first and
can be filtered by room across all pages; **Report a fault** opens the form.
The Rooms board can search by room number or type, filter do-not-disturb
rooms, and open a repair form with the selected room already filled in.

- **Out of order.** Staff who look after rooms (housekeeping, front desk,
  admin) can place a maintenance hold when reporting, or later on the
  request. The room is then not sold. Releasing a hold requires confirmation
  and does not promise room readiness: other repair holds may remain. When
  the last request keeping it out is fixed or cancelled, the room comes
  back as **dirty** if it was still out of order, to be cleaned after the work.
- **Giving the job out.** The front desk or admin gives it to a member of
  staff or to someone from outside ("Emeka (electrician)").
- **Doing the job.** The person given the job presses **Start** and then
  **Fixed**, saying what was done and, if they like, what it cost. Anyone may
  take a job nobody has been given by starting it. Managers can close or
  cancel any request (a reason is needed).
- **Order.** The "To fix" list shows the most urgent first. "Fixed or
  cancelled" keeps the history.
- **Maintenance report** (front desk and admin), per month: faults reported,
  fixed, still to fix, repair costs, the average time to fix, and the
  places with the most faults. Repair costs are shown only to managers.
- **Activity log.** Reports, giving jobs out, fixes (with cost),
  cancellations and out-of-order changes are recorded.
- **VPS copy.** Requests are copied to the VPS like everything else.

The task filters, assignment safeguards and repair hold confirmation have a
small dependency-free JavaScript regression suite: run
`node --test tools/test_staff_room_ops_ux.js` from the repository root.

A repair cost is a note on the request. It is **not** added to Expenses
automatically; record the payment there as usual.

## Bar and restaurant: tables, split bills, discounts, held orders, shop sales

- **Menu categories.** Each outlet's menu has categories (Mains, Drinks...)
  shown as tabs on the bar and restaurant screen, in the order set under
  Setup → Menu. Typing a new category name on a menu item still works: the
  category is created. Renaming a category renames it on its items, so
  reports follow.
- **Tables.**
  - Add tables per outlet under Setup → Menu. The screen then opens on a
    **table map**: each table is free, or shows how long its bill has been
    open and its total.
  - Tap a free table to start its bill; tap a busy one to open its bill.
  - A table has **one open bill at a time**. A bill can be moved to another
    table.
- **Hold and resume.** **Hold** sets an open bill aside with a label
  ("Mr Okafor's tab"). Any till at the same outlet picks it up again under
  **Held**.
- **Split a bill.**
  - **Split items** moves chosen items (or some of a quantity) to a new
    bill, to pay separately.
  - **Split payment** pays one bill in 2 to 20 parts, equal or typed. With
    equal parts, the kobo left over goes on the last part. Each part is
    cash, card, transfer, or **one** part on an in-house guest's room (to
    charge two rooms, split the items).
  - A room part goes on the guest's bill with the order's ORD- number, so a
    tax already in bar prices isn't added again (decision 5).
  - The receipt lists each payment.
- **Discounts.**
  - A fixed amount in naira, or a percentage (rounded half up to the kobo),
    always with a reason. A discount never takes a bill below ₦0.
  - It shows on the bill and the receipt, in the activity log, and in
    Reports → Bar & restaurant.
  - Out of the box only admins give them ("Give discounts on orders"); an
    admin can give that permission to others. Over the hotel's discount
    limit, a supervisor approves with their PIN on the same screen.
  - Split a discounted bill by payment, not by items. (To split it by
    items, take the discount off first.)
- **Shop and minibar.**
  - Mark a menu item linked to stock as a **shop or minibar item**. Selling
    it takes the stock off in the same step.
  - It **can't be sold when the stock count says none are left**, unless
    Setup → Menu → Shop and minibar allows selling below zero.
  - Bar drinks linked to stock (not marked as shop items) sell as before.
  - Shop sales are bar and restaurant sales for a tax already included in
    bar prices.
- **Payments for the cashier close-out.** Every payment taken at the till
  is recorded on its own, by method (one per part of a split bill). They
  are never changed or deleted. Payments from before this update were
  filled in from each paid order.
- **Closed days** (decision 4). A bill closed on a day that has been closed
  can't be voided, split or paid again.

## Cash shifts (cashier close-out)

The front desk and bar cashiers each run a **cash shift** (menu → *Cash
shift*):

- **Open.** Count the money in the drawer and enter it as the float.
  One shift at a time per person.
- **While it is open**, everything that person takes counts towards it:
  payments and refunds on guests' bills, and bar and restaurant payments
  (each part of a split bill by its own method). The screen shows the cash
  that should be in the drawer (float + cash taken − cash refunds) and the
  card-terminal and transfer totals. Money other people take, voided
  payments and online (Paystack) payments don't count.
- **Close.** Count the cash, and add the card terminal's total and the
  transfers received if you have them. If the cash doesn't balance, the
  system says by how much (for example "₦500 short") and asks for a note.
- **Handover.** A printable page with what should have been there, what was
  counted, the differences, every payment in the shift, and lines to sign.
  The figures are fixed at close, so they never change afterwards.
- **Which shift a payment is in** is written down when the money is taken
  (T198), so two payments in the same second, or a clock put right, can't move
  one to another shift. A payment voided after the shift was counted stays on
  the handover, marked. Shifts opened before this update still go by time.
- **Money taken with no shift open** is in nobody's handover. Managers see it
  in its own list on the same screen.
- **Who sees what.** Cashiers see their own shifts. Admins see everyone's,
  can close a shift someone forgot to close, and get a bell notification
  when a shift closes short. Opening and closing are in the activity log,
  and the owner sees every shift under *Cash shifts* in the owner
  dashboard.
- **Expenses** aren't part of the drawer; they are paid from whatever purse
  the expense says.
- Permissions: "Open and close their own cash shift" (front desk, bar staff
  and admin, out of the box) and "See everyone's cash shifts and close
  anyone's" (admin).

## Staff notifications (the bell)

The staff app has a **bell** at the top with the number of unread
notifications. It checks every 15 seconds; there is nothing to set up. The
browser tab shows the count too, for example "(2) Palm View · HMS". Open the
bell to see the last week's notifications:

- Press one to go straight to the booking, room or page it is about.
  Marking it read happens in the background; a slow connection never
  blocks opening the page.
- **Mark all as read**, or **×** to remove one from your own list.
- **Refresh** checks immediately. An unreachable server shows a warning
  rather than an empty or falsely up-to-date list. Slow polls are not
  started on top of one another, and older responses cannot undo a
  confirmed read or removal.
- Run the notification UI checks with
  `node --test tools/test_staff_notification_ux.js`.
- What one person reads or removes doesn't change anyone else's list.

Who gets what:

| Notification | Goes to |
|---|---|
| New online booking (guest, room, dates, amount, paid or to pay) | Admin, front desk |
| Guest due out but still in, after the check-out time (once a day per guest) | Admin, front desk |
| Dish ready in the kitchen | Front desk, bar & restaurant |
| Room cleaned, ready to inspect | Admin, front desk |
| Rooms given to you to clean; a room sent back to you | That housekeeper only |
| Fault reported; fault fixed | Admin, front desk |
| A maintenance job given to you | That person only |
| Low stock | Admin, store |
| Power on with no guest; power device not answering | Admin, front desk |
| Room service delivered | Front desk, bar & restaurant |
| Cash shift closed short or over | Admin |
| Possible double booking: a travel site reserved dates a guest already has (the owner also gets a Telegram alert) | Admin, front desk |

How it works:

- **Stays at the hotel.** Notifications are kept on the hotel PC (on the VPS
  for hotels without one). They are not copied to the VPS, and they are
  removed after 30 days.
- **Overdue check-outs** are looked for when someone opens the staff app
  (at most once a minute), so nothing runs while nobody is using it.

## Room power (Tuya breakers and plugs)

The hotel server switches Tuya devices over the hotel network, so it works
with no internet. Protocols 3.5, 3.4 and 3.3 are supported. The protocol code is
checked against the open-source tinytuya library in
`internal/tuya/tuya_test.go`.

**In short.** The power comes on when a guest checks in and goes off after
they leave. Nobody has to do anything. *Room power* in the staff app shows each
room as On, Off or Not answering, in words, with the reason.

**Setup**

1. A qualified electrician fits and labels the switches. Connect them to the
   hotel Wi-Fi with the Tuya or Smart Life app.
2. Give each one a fixed address in the router.
3. In *Room power → Set up*, press **Look for new switches** and choose the room
   of each. The hotel PC hears switches on UDP ports 6666, 6667 and 7000; allow
   these on the private network only. New ones need their local key.
4. The keys come from **Get keys from Tuya cloud** (the region, access ID and
   secret of the linked Tuya IoT project; the hotel PC keeps the login and asks
   Tuya only when you press the button) or from **Bring in a device file**: run
   `python -m tinytuya wizard` once on any computer and choose the
   `devices.json` it makes. A name with a room number in it goes to that room.
5. Each switch has a **Test** button. Test it with the room empty, then tick "On
   when a guest checks in, off after they leave".

Use only suitable AC, light and other approved circuits. Tick **Must always
stay on** for a fridge, a fire alarm, emergency lights or medical equipment:
nothing here ever switches those off, whoever asks. Names with such words are
ticked by themselves, also for switches added before this existed.

**What happens**

- **Check-in and check-out.** Only a checked-in stay turns a room on; a booking
  for tomorrow does not. After check-out the chosen kinds (AC, lights, sockets,
  everything else) go off after 2 minutes, or what the hotel sets (1 to 120). An
  old check-out never cuts the next guest. Moving a guest moves the power.
- **Put right by itself.** The hotel PC reads what each switch really does and
  corrects a room that is on without a guest or off with one, also after a
  restart or a power cut. This can be turned off under Set up.
- **By hand.** Needs the permission **Manually override power** (admins have it;
  give it to a role or a person under Setup → Staff). It asks why and for how
  long (15 minutes to 4 hours, 30 minutes unless changed), the owner gets a
  message, and the activity log keeps it. After that time, or at a check-in or
  check-out, the room follows the guest again. "Let it follow the guest again"
  ends it at once. The screen says "Done" only when the switch itself has
  confirmed; otherwise it names which did not, what to look at, and offers to
  try again.
- **Permissions reach open screens.** A permission given or taken away counts on
  the next request, and a screen already open follows within 15 seconds.
- **Several at once.** "Choose several", tap the rooms, Turn on or Turn off.
  Each switch answers for itself.
- **Power for cleaning.** Housekeeping and the front desk tap an empty room and
  start its power for 30 minutes (the hotel can set 10 to 240), with "More time"
  and "I have finished". It is not reported while it runs, and its end never
  cuts a guest who has come in.
- **Daily times**, for example corridor lights from 6:00 pm to 6:00 am. One
  switched by hand is left alone until its next time. If the hotel PC was off at
  that time, the switch is made when it is back, up to 12 hours late.
- **Power on in an empty room** without cleaning opens an incident. The owner
  gets one alert, however long it lasts. It ends when the power goes off or a
  guest checks in, or when somebody marks it "It is sorted" with a note.
- **A switch that misses 3 checks in a row** is "Not answering", with one alert,
  and one note when it is back. When many stop together (3 of up to 10
  switches, 5 of more) the owner gets one message about the whole site, not one
  for each. **It is not proof that the electricity failed**: the Wi-Fi, the
  router or the switch itself look the same from here, and the message says so.
  Only a separately powered meter could tell. The program has a place for one
  (`internal/edge/mains.go`), but none is supported or switched on.
- **Checks.** Every 15 seconds the hotel PC asks each switch, six at a time and
  never two conversations with one. One that hangs holds up nobody else, and one
  known to be silent is asked every 30 seconds to 2 minutes instead.
- Incidents are saved, so a restart never sends the same alert twice. They are
  listed under *Past problems*.

**Electricity used** (admins; owners see each day under Rooms). Today, 7 days,
30 days or chosen days: each room, each kind of switch, each day, and how much
was used on days nobody stayed in the room. With the price of one unit (kWh)
under Set up it is also shown in naira. These are estimates from the switches'
own meters (Tuya points 18, 19 and 20): gaps over 30 minutes are left out, and
rooms without readings are listed as not measured, never as zero. Compare with a
real meter, and never put them on a guest's bill.

**Keys stay at the hotel.** Device local keys never leave the hotel PC: they
are not copied to the VPS. Only those who set up switches see their address and
number on the network. After restoring a replaced PC, import
`devices.json` again.

## Telegram hotel desk

Configure one bot in Admin → Integrations → Telegram and set
`HMS_PUBLIC_URL` to the platform HTTPS address. The existing inbox handles
private commands and guest room waits. No additional bot process is needed.

- `/register` opens the full hotel registration. Admin → Sign-up checks can
  allow an own-contact Telegram code for the phone step. It starts off.
  `/code` works only for a pending request on that number. Required email
  checks, password resets and phone changes keep their existing rules.
- `/staff firsthotel` opens staff setup for that cloud hotel. Staff sign in
  and the hotel checks permissions. `/invite` shares only a sign-in link.
  Hotels with a local PC continue to manage staff on the hotel network.
- `/link` creates a single-use code for Owner → Settings → Telegram reports.
  Request `/today`, `/daily` or `/weekly`, or use `/schedule both` for delivery
  from 07:00 Lagos time. `/unlink` revokes access. No guest lists are sent.
- `/owner` opens the hotel dashboard. `/admin` opens platform sign-in for
  the configured private operator chat. Neither command signs anyone in.

See [the setup guide and command list](docs/telegram.md) for rollout and tests.

## Telegram alerts for owners

1. **Create the bot.** Make one bot for the whole platform with @BotFather.
2. **Configure the VPS.** Set `HMS_TELEGRAM_TOKEN` to the bot's token and
   `HMS_TELEGRAM_BOT` to its `@username`.
3. **Owner setup.** In the owner dashboard under Settings → Telegram alerts,
   the owner:
   - presses **Start** on the bot,
   - sends `/id` and pastes the private chat ID,
   - presses **Send test message**.

Owners then get these alerts, and switch each one on or off in the owner
dashboard under **Alerts**:

- **Urgent:** a refund needed; the hotel system offline (after 10 minutes)
  and back online; power switched on in an empty room; a power device that
  stops answering.
- **Everything else:** new bookings (online and at the desk); payments taken
  at the desk; check-ins and check-outs; late check-outs charged; guests still
  in after their check-out date (found when the day is closed); stock that
  drops to its reorder level (once, not on every sale after); a room put out
  of order; staff logging in (off unless the owner turns it on); and the
  morning summary.
- **Quiet hours** (for example 22:00 to 07:00): alerts that are not urgent
  still arrive but make no sound. Urgent ones always make a sound. Nothing is
  held back or lost.
- **Test messages:** under Alerts, the owner can send a test Telegram message,
  a test email to their login email, and a test SMS to the hotel's phone
  number, to check each one arrives.

In more detail:

- each online booking (paid or pay-at-hotel),
- each check-in at the hotel (see below),
- any refund needed,
- "hotel system OFFLINE" after 10 minutes without contact, and "back ONLINE" when it returns,
- a morning summary at 08:00 Lagos time: yesterday's occupancy, room revenue,
  bar sales and money received, today's arrivals and departures, low stock,
  and waiting refunds. Once the hotel has closed yesterday, the summary uses
  the closed figures and lists no-shows and overstays.

### Alerts that start at the hotel

The hotel PC never sends Telegram, SMS or email itself: it works offline
and must not depend on outside services. Instead, when something worth an
alert happens (a check-in, low stock, power on in an empty room...), the hotel records an **event**
in the same step, in an `events` table that is copied to the VPS with
everything else. The VPS sends the alert.

- **Offline.** Events made while the hotel's internet is down wait on the
  hotel PC and are sent when it reconnects, marked "Delayed: this happened at
  14:05 while the hotel was offline". Events more than **6 hours** old by then
  are not sent at all, so an owner is not flooded after a long outage.
- **When the queue is full.** Up to 300 messages can wait per chat.
  The event reader advances only after enabled alerts are queued. It
  retries failed pages every 30 seconds while running. A restart keeps
  the saved position and queued messages. A hotel event still waiting
  to enter the queue may need a new push or write to wake the reader.
- **Delivery.** Up to eight chats can send at once, one message per chat.
  A claim lasts 45 seconds. If Telegram accepts a message and its reply
  is lost, a retry can deliver twice. Server acceptance does not prove
  anyone read it. Waiting alerts normally expire after 12 hours. The
  queue clears message text on completion or expiry and keeps the result
  for seven days before periodic cleanup.
- **Where to look.** Owners see waiting and missed counts in Alerts.
  System health warns about full chats, failed sends and overdue replies.
  Check the bot and the connection before resending.

### Hotels that are only listed (T244)

A hotel in the directory that hasn't joined can't be booked on ghms.ng, and its
page says so. It is no dead end: the guest gives dates and party once (dates
from a search come along) and gets

- a message to the hotel, written out, to send from their own WhatsApp or SMS
  (mobile numbers we have confirmed), or to read out when calling. We send
  nothing and keep no dates; it is called a question, never a booking;
- up to three hotels that can be booked online now: within 15 km when the
  hotel's place was checked, otherwise in its town, and with dates only those
  with a room for the whole stay.

"Asked for a room" is counted for each hotel under Visitors in the console and
in its download: a number to show a hotel that hasn't joined yet.

### When something is wrong (T241)

- **Messages to guests** are taken in the database before they are sent, so
  none goes out twice because of a fault of ours. "Sent" means the SMS or
  email company took it, not that it was read. While a company is down, its
  messages wait without using up their tries and it is asked about once a
  minute. A message is given up after 9 tries or a day, and the hotel is then
  asked to call the guest, but only if neither SMS nor email got through.
- **The hotel computer** says with each question it sends when its records
  can't reach ghms.ng, when it has made no backup for two nights, or when less
  than 2 GB of its disk is free. The owner sees it on the dashboard at once,
  is told on Telegram after 10 minutes (the alert "The hotel computer needs
  care"), and hears when it is over. Only these three words are sent.
- **The platform** looks at itself every 5 minutes and tells the administrator's
  chat (`HMS_ADMIN_CHAT_ID`) what has turned bad, again once a day while it
  lasts, and when it has been well again for 10 minutes. A restart repeats and
  forgets nothing. System health has a line for hotels' computers, and says
  since when an SMS or email company has not accepted anything.
- What was wrong before, the measurements and what is left:
  [docs/failure-register-t241.md](docs/failure-register-t241.md).

## Daily email report and weekly digest

Each owner gets two emails at the address they signed up with, sent from the
VPS through the same mail server as guest confirmations (`HMS_SMTP_*`):

- **Daily report**, at 07:00 Lagos time unless the owner picks another time.
  It covers the day before: occupancy, room revenue, bar and restaurant sales,
  money received by method, cancellations and no-shows. If the hotel closed
  the day, it uses the closed figures; if not, it says they may still change.
  For today it shows arrivals and departures, then money still owed (guests
  in the house, and guests who left owing in the last 30 days), refunds
  waiting, low stock and, for hotels with their own PC, room power problems
  (open, or opened since the start of the day before).
- **Weekly digest**, on Mondays at the same time. It compares Monday to
  Sunday with the week before: occupancy, room nights, room revenue, average
  room rate, revenue per available room, money received, arrivals, online
  bookings, cancellations and no-shows, then a day-by-day table.

How it behaves:

- **Settings.** Owners switch each email on or off and choose the time in
  the dashboard under **Alerts → Email reports**. Both are on by default.
  "Send me today's report now" sends a copy at once without using up the
  day's email.
- **Once each.** Each email is marked as sent (by date) before it goes, so it
  is never sent twice. If the mail server refuses it, the mark is removed and
  the next check, a minute later, tries again.
- **Late is fine, early is not.** If the VPS was down at the send time, the
  email goes when it is back that day. A digest missed on Monday goes later
  that week. A hotel gets no daily email on the day it signs up, and its first
  digest covers its first full week.
- **Unpaid subscriptions** get no emails, like alerts.
- **Hotels with their own PC:** the figures come from the VPS copy. If the
  PC is offline at the send time, the email says so.
- **Plain on purpose.** The email is simple HTML (tables and inline styles,
  no images or scripts) with a plain-text copy, so it reads well in Gmail
  and on phones.
- **Load.** One loop checks all hotels once a minute with a single query. A
  hotel's own database is opened only when one of its emails is due.

## The Activity log

The Activity log (in the menu under Reports) lists who did what, newest
first: every payment, change to a bill, room or price, sign-in and
setting. Each entry reads in plain words, for example "Cash payment ·
Booking code BK-4K2P · Card ₦45,000 · Amaka · 2:57 pm" or "Room marked out
of order · room 204 · AC repair".

- **One list of names.** Every action the system records has one plain name
  in `internal/hotel/actions.go`. A test reads the code for every recorded
  action and fails if one has no name, so a new action can't show a code.
- **Stored as written.** The rows in the database are unchanged. The API
  adds `what`, `subject_text` and `text` next to the stored `action`,
  `subject` and `details`, with dates as "Sun 13 Dec", times as "2:57 pm",
  amounts as "₦45,000" and codes as words.
- **Paging.** 25 entries a page on a computer, 20 on a phone.
- **Owner and admin.** The owner's Staff activity and the admin console's
  hotel activity receive the same words; their screens start using them in
  T62 phase 7.

## Staff logins and passwords

- **Own password.** Anyone can change their password under *Password* at the
  bottom of the menu. This signs them out on every other phone and computer.
- **Temporary passwords.** Some passwords are only temporary:
  - ones an admin sets for someone,
  - ones printed by the import,
  - the hotel PC's generated first admin password.

  The person must choose their own at the next login, and can do nothing
  else until they do.
- **Lockout.** Five wrong passwords in a row lock a login for 15 minutes,
  even with the right password. An admin sees the lock under Setup → Staff
  and can unlock it straight away. Locks are written to the activity log.
- **Signing out everywhere.** If a phone is lost, sign out on all devices:
  people can do it for themselves, and an admin can do it for anyone.
  Disabling a login also ends its sessions at once.
- **Upgrading.** Staff already logged in stay logged in when a hotel moves to
  this version.

## Security

**Wrong passwords.**
- A username is locked for 15 minutes after 5 wrong passwords (see above).
- On the hotel PC, one device can try 30 wrong passwords in 15 minutes before
  it has to wait. That's enough for a hotel whose staff share one connection.
- On the VPS, the 30 count is shared by staff, owner and admin logins at every
  hotel, so an attacker can't spread guesses across hotels.
- An owner's or admin's email is locked after 5 wrong passwords in 15
  minutes, from any address.
- A blocked login gets "Too many wrong passwords. Try again in N minutes."
- These counts are kept in memory, so restarting clears them. The staff
  username lock is kept in the hotel database.

**Pages.**
- Every response carries a content security policy. The staff app, owner
  dashboard and admin console load scripts only from their own files: there
  is no inline script anywhere, and a test checks this. Alpine.js needs
  `'unsafe-eval'` to run its `x-…` attributes.
- Hotel booking pages run no script at all. Their forms may go only to the platform
  and to Paystack's checkout. Their one `<script>` tag is schema.org data
  for search engines, which browsers never run.
- Pages can't be put inside another site's frame.
- The VPS sends HSTS when its address is `https`. The hotel PC doesn't,
  because it is reached over plain HTTP on the hotel network.

**Request sizes.**

| Server | Limit |
|---|---|
| Hotel PC, any request | 4 MB |
| VPS, any request | 1 MB |
| VPS, a hotel PC's batch of changes | 32 MB |
| VPS, a booking-page photo from the owner dashboard | 10 MB |
| JSON body | Tighter, per handler; for example 4 KB for a login and 64 KB for staff API requests |

Anything larger is refused with 413.

**Hotels can't reach each other.**
- A test goes through every staff route with one hotel's token at another
  hotel, and proves each is refused and nothing changes. It also checks an
  owner's token and a forged token.
- Another test proves a hotel's public pages, by path or by subdomain, never
  show another hotel's rooms, prices, guests or payments.
- Pairing codes work once and expire after 24 hours.

**Changing `HMS_SECRET`.** `HMS_SECRET` signs the login sessions on the VPS:
owners, platform admins, and staff at cloud-only hotels. Hotel PCs don't use
it; each PC signs its own staff sessions with a key kept only on that PC.
To change it without logging anyone out:

1. In `/etc/hms/env`, move the current value to `HMS_SECRET_PREVIOUS` and
   set `HMS_SECRET` to a new one (`openssl rand -base64 32`).
2. `sudo systemctl restart hms`. Existing sessions keep working, and new
   ones use the new secret.
3. After 14 hours (the longest session), remove `HMS_SECRET_PREVIOUS` and
   restart again. Sessions signed with the old secret now end.

If the old secret may have leaked, restore server defaults for any delivery
overrides before retiring the key. Rotate affected provider credentials.
Change the secret and restart without `HMS_SECRET_PREVIOUS` to end old
sessions immediately. Reconfigure the providers under **Integrations**.
`HMS_SECRET_PREVIOUS` can hold several old values, separated by commas.

How to report a security problem: see [SECURITY.md](SECURITY.md).

## Set up a hotel PC (Windows)

**For a hotel (T240):** in the owner dashboard, **Settings → Set up the hotel
computer**: download `GHMS-Setup.exe`, get a connection code, open the file on
the hotel's Windows 10 or 11 computer (64-bit) and type the code. The same
file updates and repairs. The guide with pictures is at `/help/hotel-computer`.
Until there is a release, the pages say that the setup isn't ready yet.

**What it does (T240, T253).** It checks the PC and says what to do about a
problem before anything changes (Windows, disk, memory, internet and clock, port
8080, and that the hotel's records can be read from end to end), pairs,
installs a service that starts with Windows and restarts after a crash, opens
the firewall for private and domain networks only, waits until the program
answers, and shows the address for staff phones. It asks before switching off
sleep, before adding the firewall rules and before treating a "public" Wi-Fi as
the hotel's own. The icon on the desktop and in the Start menu is called what the
hotel is called; a new name is taken over by the next setup file that is opened.

**Which Windows.** Tried means by the **Windows setup** workflow; the rest is
what setup allows or refuses.

| Windows | |
|---|---|
| Server 2025 (the same base as Windows 11 24H2), x64 | Tried on every change |
| 11 and 10, 64-bit (x64): Home, Pro, Enterprise | Allowed; not tried by a machine here. The list for a person is in [docs/pilot-checklist.md](docs/pilot-checklist.md) |
| ARM64 | Refused with a message: not tried |
| 32-bit, and before Windows 10 | Refused with a message |

**Where things are**

| What | Where | Why |
|---|---|---|
| The program | `C:\Program Files\GHMS` | Only administrators can change it |
| The hotel's records | `C:\ProgramData\GHMS\data` | Only Windows itself (which runs the service) and administrators can open it: it holds guests' names and phones. The program's own nightly updates are kept in `data\updates`, so the program folder never has to be writable |
| The program's logs | `C:\ProgramData\GHMS\logs` | |
| Copies made before an update | `C:\ProgramData\GHMS\before-updates` | The three newest |
| Setup's own log | `%TEMP%\Setup Log <date> #001.txt` | Never has the code or the password |

A PC set up earlier with `install.ps1` is recognised by its service. Its
records stay in `C:\HMS\data`; the program moves to Program Files.

**Updates.** Setup stops the service, copies the records, replaces the
program, starts it and waits for it. If it doesn't start, the old program is
put back; the records are only taken from the copy if the old program can't
open them, and then the newer file is kept beside it. It refuses to replace a
newer version, and warns when a cash shift is open.

**Removing.** Windows Settings → Apps. The records stay unless the owner ticks
a box and confirms again; installing later finds them and needs no code.

**Without a window** (for technicians and tests): `GHMS-Setup.exe /VERYSILENT
/SUPPRESSMSGBOXES /LOG=file`, with the code in the environment variable
`HMS_SETUP_CODE` and the first password in `HMS_SETUP_PASSWORD`. Options:
`/RESTORE=1`, `/SLEEP=0`, `/PHONES=0` (no firewall rules: staff phones stay out), `/PRIVATE=1` (the public network is the hotel's own),
`/INTERRUPT=1` (even with an open cash shift), `/CLOUD=https://…`. Exit codes:
0 done, 30 did not start and was removed, 31 did not start and the old version
is back, anything else: nothing was changed.

**Pairing by hand.** `hms edge -setup-only -cloud URL -data DIR -pair -` reads
the code, then the first password, from standard input, so that no other
program sees them. The exit code says what went wrong: 10 wrong code, 11 used,
12 expired, 13 no internet, 14 the platform doesn't answer, 15 the PC's clock
is wrong, 16 the folder has records in it, 17 password too short, 18 connected
but the records didn't all come (run it again without `-pair`), 19 too many
tries, 1 anything else. A failed first try leaves nothing behind.

Code: `deploy/windows/GHMS.iss`, `GHMS.pas`, `build-setup.ps1`, `art/` (the
pictures), `cmd/hms/setup.go`, `internal/hotelicon`, `internal/edge/pairing.go`, `internal/cloud/setupfile.go`.
Tests on a real Windows machine: `tools/setupcheck/setupcheck.py`, run by the
**Windows setup** workflow on every pull request that touches these. It keeps
the setup file it made for 30 days, for a person to try. That file is signed
with a key made for the run, so it can't update itself: never leave it at a hotel.

**If a newer setup file can't be saved on the VPS (T243),** such as on a full
disk, the one before stays on offer, and the log says what went wrong. The two
newest files are kept in `data/releases`.

### By hand, without the setup file

Put `hms.exe`, `hms-service.exe` (WinSW-x64.exe, renamed),
`deploy/windows/hms-service.xml` and `deploy/windows/install.ps1` in `C:\HMS`.
Then, in PowerShell as Administrator:
`.\install.ps1 -CloudUrl https://ghms.ng -PairCode ABCD-EFGH` (add `-Restore`
when replacing a PC). It prints the first admin password.

Give the PC a fixed IP address in the router, so that staff bookmarks keep
working.

### Replacing a dead or stolen hotel PC

1. In the owner dashboard, open Settings → Set up the hotel computer and get a new code.
2. On the new PC, open `GHMS-Setup.exe` and tick **Replacing a computer that broke** on the page for the code.

What happens:

- **Data comes back.** The new PC is filled from the VPS copy: rooms, bookings, bills, bar orders, stock and the activity log.
- **Sync carries on.** It continues the change log from where the VPS copy ended, so syncing simply resumes.
- **The old PC is locked out.** Its token is revoked, so it can never sell rooms again.
- **Staff logins start fresh.** Staff accounts are kept only on the hotel PC, so recreate them after the first admin login.

## Each hotel's own address

The platform runs at **ghms.ng** (the `-domain` setting). Its name in pages,
SMS and emails is that domain, so moving to another domain needs no code
change.

- **Made from the name.** At sign-up, the web address fills itself in from
  the hotel's name: "First Hotel" becomes `firsthotel`, so the hotel lives at
  `firsthotel.ghms.ng`. Letters and digits only. If it's taken, the city is
  added, then a number. The owner can type another.
- **Everything at that address.**
  - `firsthotel.ghms.ng`: the booking page, with a "Hotel staff and owner
    login" link at the bottom.
  - `firsthotel.ghms.ng/login`: the hotel's own sign-in page, with its name
    and logo.
  - `firsthotel.ghms.ng/owner/`: the owner dashboard. Its login shows the
    hotel's name and logo, and accepts only this hotel's owner; other owners
    are told to use their own address. `ghms.ng/owner/` still takes every
    owner.
  - `firsthotel.ghms.ng/staff/`: the staff app, for a hotel with no hotel PC.
    A hotel with one signs in on the hotel computer.
- **The logo** is set by the hotel's admin in the staff app under Setup →
  Hotel profile. It shows on the booking page, both logins and the owner
  dashboard's header. Without one, the staff login shows the hotel name's
  first letter.
- **DNS.** Point `ghms.ng` and `*.ghms.ng` (wildcard) at the VPS, and give
  Caddy the wildcard certificate (below).

## Sign-up test mode, free hotels and the Contact page (T70)

**Sign-up, one small step at a time.** Hotel sign-up asks one thing per
screen, with "Step 3 of 8" and a progress bar: phone, code, hotel name and
web address, the owner (name, email, password), the plan (two plain choices),
the map pin, the address, then a review. Every step after the code has
**← Back**, which keeps what was saved. Drafts saved under the older, bigger
steps carry on at the matching new one.

**Test mode, before SMS is approved.** Put `HMS_SIGNUP_TEST=1` in
`/etc/hms/env` and restart. While no SMS is set up, sign-up then shows the
six-digit code on screen (filled in for the owner) instead of sending it,
with a notice saying so. Anyone can sign up with any number while it's on, so
every hotel that registers then is **free with no end date**: billing skips
it completely (no bills, charges or reminders). It never shows password-reset
or phone-change codes. Once Termii is set up, codes go by SMS whatever this
setting says; remove it then. In the admin console, a hotel's billing panel
has **Make free (no end date)** and **End free use**, each needing a reason;
ending free use starts a normal free trial from that day.

**Contact page** at `/contact`, linked from every ghms.ng page. It shows what
you set in `/etc/hms/env` (any left out are hidden): `HMS_CONTACT_COMPANY`,
`HMS_CONTACT_PHONE`, `HMS_CONTACT_WHATSAPP`, `HMS_CONTACT_EMAIL`,
`HMS_CONTACT_ADDRESS` and `HMS_CONTACT_HOURS`. It also says how SMS is used
(codes, booking confirmations, messages about a guest's own stay; no
advertising), which SMS providers check when approving a sender name.
Messages from its form arrive with demo requests in **Admin → Directory**
and on Telegram.

## Each hotel's page and the ghms.ng main page

**The look (T71): clean white and deep blue.** Every page shares one bright
look: ghms.ng, each hotel's booking page and its confirmation, payment, review
and login pages, sign-up, the owner dashboard and the admin console. They use a
white background, near-black text, deep blue (`#1d4ed8`) for buttons and links,
and the Outfit font, served by the VPS itself (`/fonts/`). Pages fill the
screen: the top bar, hero and blue bands run edge to edge, with content lined
up in the middle. On computers a light footer holds Find a hotel, For hotels,
Pricing, List your hotel, Owner login, Contact, Privacy and Terms. On phones
there is no footer: those links are in the ☰ menu in the top bar, and the tab
bar stays at the bottom. A hotel's page opens with its cover photo across the
full width and the hotel's name over it; without a cover it's a blue banner.
Printed pages come out black on white. The logo is a white G on a
navy square, with a lit brass doorway inside it. `cmd/icons` draws every size of it: change
it there and run `go run ./cmd/icons`, never by hand.

**Privacy policy and terms** are at `/privacy` and `/terms`. They name the
company from `HMS_CONTACT_COMPANY` and the email from `HMS_CONTACT_EMAIL`.
They are a plain-English starting point describing what the system really
does (Paystack, SMS, email, Telegram, OpenStreetMap, nightly backups, the
Nigeria Data Protection Act 2023); have a lawyer review them before relying
on them.

Every hotel's own page is the one to share: it shows only that hotel's
rooms, prices, photos and announcements, with no other hotel on it.
ghms.ng itself is the shared shop window.

- **Announcements.** On the owner dashboard, under **Booking page →
  Announcements**, the owner posts news, offers or notices ("Christmas: 20%
  off weekends", "The pool is closed until Friday"): a title of up to 80
  characters, optional text of up to 500, and optional first and last days.
  Up to 10 can be saved and the 3 newest that are showing appear near the
  top of the hotel's page. Dates are in hotel time; one with no last day
  stays until it is deleted. Announcements appear on that hotel's page only,
  never on ghms.ng.
- **The ghms.ng main page** lists hotels (featured first) and, under **Rooms
  to book**, one room from each hotel: its cheapest room type that is sold
  online and has a photo. The rooms slide past on their own like a hotel's
  own page, with the room, price and hotel name; tapping one opens it bigger
  with a **See (hotel name)** button. Every card opens the hotel's own address, and
  **Share** sends that address, so a guest who follows a shared link lands
  on that one hotel.

## Deploy on the VPS

**Try a recovery.** `python tools/drill/drill.py path/to/hms` stops the hotel program hard in mid-booking, backs up, restores into an empty folder and checks every booking, with made-up data in a folder of its own.

**How big a VPS?** One vCPU and 2 GB is plenty for 200 hotels. In the load
test, 400 hotels used about 3% of one CPU core and 151 MB of memory, and 15%
at 7½ times the traffic. See [docs/load-test.md](docs/load-test.md), and
`cmd/hmsload` to run the test again.

Later figures (T243): 500 connected hotels use 449 MB, 1,000 use 837 MB, and
1,000 with 4,000 more registered 1,483 MB. Use 2 GB up to about 500, 4 GB for
1,000 ([how it was measured](docs/failure-register-t243.md)).

**Quickest: `deploy/linux/install-vps.sh`.** On an Ubuntu VPS with Caddy,
`sudo bash install-vps.sh` does the whole install, and running it again
updates to the newest `main`. It installs Go, builds `hms` from the code,
creates the `hms` user, `/var/lib/hms` and `/etc/hms/env` (with a new
`HMS_SECRET`; existing settings are never changed), backs up every database
before an update, installs the service on port 8090 (`PORT=` to change; it
refuses a port another program uses), and checks it answers. It puts the old
program back if the new one doesn't start. It adds the platform to an
existing Caddyfile without touching other sites, keeping the old file, and
restoring it if Caddy rejects the new one. Finally it says whether DNS points
at the VPS.

**Updates come from GitHub by themselves.** The install also adds the
`hms-update` command and a timer that runs `hms-update --auto` every 15
minutes. It does nothing unless `main` has a new commit whose GitHub checks
(the tests) have all passed. Then it backs up, builds that exact commit,
restarts and checks it answers, putting the previous version back if not.
So a merge into `main` reaches the VPS within about 20 minutes of its tests
passing, with nothing copied by hand. Update at once with `sudo hms-update`.
See what happened with `journalctl -u hms-update -n 50`, and turn automatic
updates off with `sudo systemctl disable --now hms-update.timer`. The commit
running now is in `/etc/hms/deployed-commit`. Keep `main` deployable: every
merge goes live.

It uses **on-demand certificates**: each hotel's address gets its own
certificate the first time someone visits it, using the normal HTTP check,
so any domain registrar works and Caddy needs no plugins. Before getting
one, Caddy asks HMS (`GET /tls/allow?domain=...`), which says yes only for
the platform domain, its `www` name and real hotel addresses. The first visit
to a new hotel's address takes a few seconds longer. Let's Encrypt allows 50
new names a week for one domain, so add hotels in batches of under 50 a week.

**Or, a wildcard certificate.** This needs the DNS challenge, so build Caddy
with your DNS provider's plugin (for example
`xcaddy build --with github.com/caddy-dns/cloudflare`).

See `deploy/linux/Caddyfile`:

```
ghms.ng, *.ghms.ng {
	tls {
		dns cloudflare {env.CF_API_TOKEN}
	}
	reverse_proxy 127.0.0.1:8080
}
```

DNS: an `A` record for `ghms.ng` and one for `*.ghms.ng`, both pointing at the VPS.

The systemd unit is `deploy/linux/hms.service`. Its secrets go in
`/etc/hms/env`. The main ones are `HMS_SECRET`, `HMS_PAYSTACK_SECRET`,
`HMS_PAYSTACK_WEBHOOK_SECRET`, `HMS_TELEGRAM_TOKEN` and `HMS_TELEGRAM_BOT`.
For guest messages, also set the `HMS_TERMII_*` and `HMS_SMTP_*` variables.
For off-site backups, set the `HMS_BACKUP_S3_*` variables (see [Backups](#backups)).
`HMS_SECRET_PREVIOUS` is only for changing `HMS_SECRET` (see [Security](#security)).

### Help centre (T158)

`/help` has six guides with pictures: book a hotel, register a hotel, set up
rooms and payments, run the front desk, post a job, and find hotel work. They
are linked from the foot of every page and can be printed or saved as PDF. The
words are in `internal/cloud/help.go`. When a screen changes, take the pictures
again (invented hotels, nothing leaves the machine):

```bash
python3 tools/uicheck/handbook.py
```

### Platform admin console

`/admin/` is your own view of every hotel. Its accounts are separate from
hotel owners. Create one on the VPS (it asks for the password, at least 10
characters; or set `HMS_ADMIN_PASSWORD`):

Long lists come a page at a time. Each says how many rows it has, shows 10, 25
or 50 of them, and opens at a page number (T155).

```bash
sudo -u hms hms cloud -data /var/lib/hms -create-admin you@yourcompany.com
```

Run the same command again to change that admin's password.

### The platform console at `/admin/`

What each screen is for, who may open it, and how it was tested:
[docs/platform-console.md](docs/platform-console.md).

- The menu follows the account's role: super administrator, reviewer, support,
  finance or marketing. The server checks the role on every request. Add
  people under **Admin accounts**: they get a link, once, to choose their own
  password.
- An imported record is never counted as a registered hotel. Every number
  opens the list it counts.
- Lists come a page at a time from the server. The screen, filters and page
  are in the address, so back, forward and a saved link work.
- Changes that can do harm (stopping a hotel's booking, prices, free days,
  providers, accounts) ask for your password or app code again after 10
  minutes.
- A forgotten owner password: open the hotel, **Send a password link**. The
  owner gets it on the phone they proved is theirs. No admin sees a password.
- Guest payments belong to the hotels and are kept apart from what hotels owe
  ghms.ng.

### Hotel subscriptions

Each hotel pays the platform every month.

- **Price.** Set it in the admin console under **Subscriptions → Prices**: a price per
  active room, and an optional monthly minimum per hotel. While both are ₦0 nobody
  is charged. A change applies from each hotel's **next** bill; a bill
  already sent keeps its amount.
- **More ways to price (T185).** Each is off until it is set on the same screen:
  a lower price for rooms after the first so many; a whole year for the price of
  fewer months, which the owner chooses on the bill; longer free time for the
  first so many new hotels (counted from when it is switched on); and counting
  the **most rooms switched on in the last month**, so rooms switched off on
  bill day still count. **See what it brings in** works out every hotel's bill
  with the prices typed in, and saves nothing. **Fill in the suggested prices**
  types in ₦1,500 a room, at least ₦7,500, ₦1,000 after 50 rooms, 2 months free
  for a year, and the first 100 hotels free for a year; nothing changes until
  **Save prices**.
- **One hotel's own price.** In its panel, under Subscription: a price per room and a
  minimum of its own, with a last day if you want one. It applies from its next bill.
- **Trial and grace.** New hotels get a free trial: one year (T83; 30 days before). The public
  pages say whatever is set here, and a change never moves the end date of a
  hotel that already has one. When
  a bill falls due and is not paid, the hotel has a grace period (3 days by
  default) before anything stops. Both are set under **Prices**. Hotels that
  existed before subscriptions were switched on got a full trial from that day.
- **Bills.** Each bill is made a week before it falls due, for the hotel's
  active rooms on that day, or the most in the last 31 days (T185). It keeps
  its rooms, prices and amount for good.
- **Paying.** The owner pays under **Subscription** on their dashboard, with
  **Pay now** (Paystack: card, bank transfer or USSD). Money goes to the
  platform's own Paystack account, not the hotel's subaccount. After paying by
  card, the owner can have that card charged automatically on each due date;
  a declined card is tried again once a day, and the owner can still pay
  another way.
- **Reminders** go to the owner by email, SMS and Telegram: a week before a bill
  falls due (or the trial ends), the day after it is overdue, when online
  booking is suspended, and when a card is declined. Receipts go by email and
  Telegram. Each message is sent once, however often the billing check runs.
- **Unpaid after the grace period:** online booking stops (the booking page
  says it is not available), guest confirmations and owner alerts stop, and
  the owner dashboard shows only the Subscription page. **Nothing at the hotel
  stops:** the hotel PC, its staff app, syncing to the VPS, and the staff app
  of cloud-only hotels all keep working, and no data is ever deleted.
- **Paying brings everything back at once.** A hotel that pays within the
  grace period keeps its billing day. A hotel that pays after it was suspended
  starts a fresh month on the day it pays, so it never pays for days it could
  not use.
- **Paid twice?** If an owner pays the same bill twice (for example in two
  browser tabs), the bill is settled once and the second payment is listed as
  needing a refund in the admin console. Refund it from the Paystack dashboard.
- **Paid by bank transfer or cash?** In the hotel's panel, **Paid by transfer or
  cash** settles its open bill for a month or a year, with the reference you
  write, and switches the hotel back on. It counts as income, as free days don't.
- **System health** in the console compares bills, payments and hotels, and says when they don't agree.
- **If a payment's answer is lost** (the server restarted, or Paystack didn't
  answer), the next check asks Paystack what happened and settles the bill. A
  card is never charged again while an earlier charge is still unknown.
- **Free days.** In a hotel's panel in the admin console, **Give free days**
  moves its due date on, for a promotion. The reason is recorded.
- **Admin console.** Every hotel's subscription state and due date, an
  "unpaid" filter, money received this month, and each hotel's bills and
  payment attempts.

The billing check runs once an hour on the VPS. With 1,000 hotels it takes one
to two seconds; see [docs/room-billing.md](docs/room-billing.md). Saved cards are kept as
Paystack authorization codes, which are secrets: they are never shown, logged
or sent anywhere except back to Paystack.

**Backups:** see [Backups](#backups). The VPS backs itself up every night
into `/var/lib/hms/backups`; copy that folder off the server too.

**Hotel PC:** keep it on an inverter or UPS. When it is off, online booking
pauses.

## Backups

**Every night, on both machines.** At 03:00 Lagos time the VPS copies
`control.db` and every hotel's database, and each hotel PC copies its own
`hotel.db`. If the machine was off at 03:00 (a power cut, or the PC is
switched off at night), the backup runs two minutes after it starts again.

- **Where:** `<data>/backups/YYYY-MM-DD/`, for example
  `/var/lib/hms/backups/2026-12-12/` on the VPS or
  `C:\HMS\data\backups\2026-12-12\` on a hotel PC. Choose another folder
  with `-backup-dir DIR` or `HMS_BACKUP_DIR`; `off` turns nightly backups off.
- **How long:** the last 7 nights, plus the newest copy of each of the 4 weeks
  before that (about five weeks in all). Older copies are deleted, but only
  after a backup that fully worked, so a full disk never eats the history.
- **How:** SQLite `VACUUM INTO`, which makes a consistent copy while staff keep
  working. Each copy is checked after it is written. Hotels that have not been
  used since the VPS started are backed up too.
- **If one hotel's file is damaged,** the others are still backed up, and the
  problem is written to `ERRORS.txt` in that night's folder and to the log.

**Off-site copy of the VPS backups (optional).** A backup on the same disk
as the data does not survive that disk. Set these on the VPS and each
night's folder is also uploaded to S3-compatible storage (AWS S3,
Cloudflare R2, Backblaze B2, Wasabi or MinIO):

| Variable | Example |
|---|---|
| `HMS_BACKUP_S3_ENDPOINT` | `https://s3.eu-west-1.amazonaws.com`, `https://<account>.r2.cloudflarestorage.com` |
| `HMS_BACKUP_S3_REGION` | `eu-west-1` (`auto` for R2; default `us-east-1`) |
| `HMS_BACKUP_S3_BUCKET` | `hms-backups` (setting this turns uploads on) |
| `HMS_BACKUP_S3_PREFIX` | `vps1` (optional folder in the bucket) |
| `HMS_BACKUP_S3_ACCESS_KEY`, `HMS_BACKUP_S3_SECRET_KEY` | a key that can only write to that bucket |

- **Where files go:** `<prefix>/YYYY-MM-DD/control.db` and `<prefix>/YYYY-MM-DD/tenants/<id>.db`. Booking-page photos go to `<prefix>/media/<hotel>/<photo>.jpg`, each one once (the list of photos already sent is `media-uploaded.txt` in the backup folder).
- **Failures:** if an upload fails, the local backup is still kept, and the error goes to the log. A photo that failed is sent the next night.
- **Old copies:** HMS does not delete anything in the bucket. Set a lifecycle rule on the bucket for the nightly folders only, for example "delete after 35 days" on the prefix `<prefix>/20` (every nightly folder starts with the year). Don't apply it to `<prefix>/media/`, or photos in use would be deleted.
- **Security:** keep the bucket private and switch on its encryption. Only `https` endpoints are accepted.

Hotel PCs never upload anywhere. Their off-site copy is the VPS copy, and a USB drive.

**Booking-page photos.** Each night, after the databases, the VPS copies
photos into `<backups>/media/<hotel>/`. A photo never changes once
uploaded, so only photos not copied yet are copied: the first night copies
everything (up to 20 MB per hotel), and later nights take seconds. A photo
the owner deletes is moved to `<backups>/media-trash/YYYY-MM-DD/` and
removed after 30 days. If the media folder is missing (a wrong path or a
lost disk), the copy is left alone. Photos are not in a USB copy made with
"Back up now", and hotel PCs have none.

**"Back up now" at the hotel.** Admins see Setup → Backups on the hotel PC.
It shows the last backup and any error. **Back up now** makes a copy at once.
To copy to a USB drive, plug it in and type its folder as the PC sees it (for
example `E:\`); the copy goes into `E:\HMS-backups\YYYY-MM-DD\`. Nothing on
the drive is ever deleted. Every manual backup goes in the activity log.
The nightly copy sits on the same disk as the data, so a USB copy now and
then is what saves a hotel whose PC is stolen or whose disk dies.

Cloud-only hotels have no button: the VPS backs them up.

**Backups contain secrets:** staff password hashes, Tuya device keys and the
hotel PC's link token. Files are created with permission `0600` and folders
with `0700`, so only the account running HMS can read them. On Windows these
permissions don't apply, so keep USB drives away from guests
and casual users. When you copy backups off the VPS, store them encrypted.

### Restore

Stop HMS, then restore into a **new, empty** folder:

```bash
# A hotel PC (a hotel.db copy, or that night's folder)
hms restore -from E:\HMS-backups\2026-12-12\hotel.db -data C:\HMS\data-restored
# The VPS (that night's folder: control.db plus tenants/)
hms restore -from /var/lib/hms/backups/2026-12-12 -data /var/lib/hms-restored
```

Then point the service at the new folder (or rename the folders) and start it.
The restore checks every file first, and refuses a folder that already holds
anything, so it can never overwrite a live hotel.

A VPS restore also copies the booking-page photos back from `media/` and
`media-trash/` beside the nightly folder, so photos deleted since that night
come back too; the VPS removes the ones no page uses an hour after it
starts. Restoring from the bucket instead? Download the night's folder and
`<prefix>/media/` side by side, in the same layout.

- **Hotel PC linked to the cloud:** if the internet works, restoring from the
  VPS copy (see *Replacing a dead or stolen hotel PC*) is usually newer than
  a local backup. If you restore a local backup that is *older* than the VPS
  copy, the hotel PC keeps working but stops uploading, and Setup → Online
  booking says why. Otherwise the two copies would quietly disagree. Contact
  support to merge them.
- **VPS:** after a restore, each hotel PC uploads whatever is newer when it
  reconnects. Anything that lives only on the VPS goes back to that night:
  cloud-only hotels' work, sign-ups, and hotel PCs paired since then (pair
  them again). **Online payments taken since that night are not in the
  restored `control.db`:** check them against the Paystack dashboard.

## API

**Staff app, at `/api/v1` next to the screens** (`Authorization: Bearer <token>`). Roles: `A` admin, `F` front desk, `H` housekeeping.

```
POST /auth/login                    {username, password} -> {token, staff}   401 {code: locked} after 5 wrong passwords
POST /auth/password                 all  {current, new} -> {token, staff}; other sessions end
POST /auth/sign-out-everywhere      all  ends every session, this one included
     staff.must_change_password: every other route answers 403 {code: password_change_required}
GET  /me  /status                   AFH
GET  /today                         AF   arrivals, departures, in-house, payments today
GET  /board                         AFH  every room: occupied/vacant/due out/arriving + cleaning state
POST /rooms/{id}/housekeeping       AFH  {status: dirty|cleaning|clean|inspected|out_of_order, note}; inspected: AF only
GET  /hk/tasks?date=&staff_id=      AFH  the day's rooms to clean (H: only their own, whatever staff_id says)
POST /hk/assign                     AF   {date?, room_ids, staff_id}: staff_id 0 takes them back; today to 7 days ahead
POST /hk/tasks/{id}/start           AFH  to_clean -> cleaning (H: own rooms only)
POST /hk/tasks/{id}/done            AFH  {supplies: [{stock_item_id, qty}], note?}: supplies come out of stock
POST /hk/tasks/{id}/inspect         AF   {pass, note}: pass -> inspected; else back to to_clean (note required).
                                          403 {code: own_room} for the person who cleaned it
GET  /hk/staff                      AF   active staff to give rooms to, housekeepers first
GET  /hk/amenities                  AFH  standard supplies per room type     POST: A {room_type_id, items: [{stock_item_id, qty}]}
GET  /hk/supplies                   AFH  stock items a housekeeper can record (names and units only)
GET  /reports/supplies?from=&to=&by=room|staff   AF   supplies used and their cost
GET  /maintenance?show=active|closed&room_id=   all  requests (costs only for AF); active: most urgent first
GET  /maintenance/places            all  rooms and areas used before, for the report form
POST /maintenance                   all  {room_id | area, title, details?, priority: low|normal|high|urgent, out_of_order?}
                                          out_of_order: AFH only
POST /maintenance/{id}/assign       AF   {staff_id} or {name} for someone from outside
POST /maintenance/{id}/start        all  the person given it (or anyone, if nobody was), or AF
POST /maintenance/{id}/done         all  {resolution, cost_kobo?}: the person given it, or AF; gives the room back
POST /maintenance/{id}/cancel       AF   {reason}
POST /maintenance/{id}/out-of-order AFH  {on}
GET  /reports/maintenance?from=&to= AF   reported, fixed, still open, costs, average hours to fix, by place
GET  /notifications                 all  {unread, items: [{id, kind, title, body, link, created_at, read}]}: the last
                                          7 days for your role or for you, newest first (30 at most)
POST /notifications/read            all  {ids?}: those ids, or all of them; -> the same as GET
DELETE /notifications/{id}          all  removes it from your list only; -> the same as GET
GET  /room-types  /rooms            AFH      POST: A
GET  /availability  /free-rooms     AF   ?check_in=&check_out=
GET  /bookings?from=&to=&status=    AF       GET /bookings/search?q=
GET  /calendar?from=&days=          AF   rooms + stays touching those days (default today, 14; at most 62)
POST /bookings/{ref}/change         AF   {check_in?, check_out?, room_id?, pricing: keep|list|rate, rate_kobo?, reason, preview?}
POST /bookings/{ref}/late-checkout  AF   adds the late check-out fee once
GET  /groups?all=1                  AF   groups staying or due (all=1: every group, newest first, at most 200)
POST /groups                        AF   {name, company, contact: {name, phone, email}, notes, check_in, check_out,
                                          rooms: [{room_id, rate_kobo?, guest?: {name}}], deposit_kobo?, deposit_method?}
                                          -> the group bill; every room or none (409 names a room that was taken)
GET  /groups/{id}                   AF   the group bill: group, rooms (booking + totals each), totals, statuses
POST /groups/{id}                   AF   {name, company, contact_name, contact_phone, contact_email, notes}
POST /groups/{id}/payments          AF   {amount_kobo, method, reference?}: shared out over the rooms that owe
POST /groups/{id}/check-in          AF   every room still to arrive, all or none
POST /groups/{id}/check-out         AF   {force?}: every room checked in; force (A only) while the group owes
POST /bookings                      AF   group_id adds a room to a group; with no guest name it goes on the contact
GET  /expenses?from=&to=            AF   A: every expense dated in the period; F: only their own, today and yesterday
POST /expenses                      AF   {date, category, amount_kobo, method?, description?, paid_by?, receipt_ref?}
GET  /expenses/categories           AF   the hotel's categories, most used first, then the usual ones
POST /expenses/{id}/void            A    {reason}
GET  /reports/expenses?from=&to=    A    totals by category and by payment method
GET  /reports/profit?from=&to=      A    revenue (rooms, bar and restaurant, other charges, discounts), expenses by category,
                                          profit, margin, money received, and the twelve months up to the period
GET  /reports/csv/expenses          A    every expense in the period, for the accountant
GET  /settings/checkout             AF   {check_in_time, checkout_time, late_fee_kobo, late_fee_pct}      POST: A
GET  /profile                       all  contact, logo (data URI), checkout, registration_required, invoice
POST /profile                       A    {address, phone, email, website}
POST /profile/logo                  A    the picture itself as the body (JPEG, PNG or GIF, up to 3 MB); DELETE removes it
GET  /day-close                     AF   next day to close: {date, ready, behind, last_closed, not_arrived, overstays, open_orders, totals, settings, recent}
POST /day-close                     AF   {date, no_shows: [ref]} -> the close (409 if not the next day, not over yet, or a no-show is no longer waiting)
GET  /day-closes/{date}             AF   a closed day: frozen totals, no_shows, not_arrived, overstays
GET  /settings/day-close            AF   {auto, time, no_show_unpaid}      POST: A (time 00:00–11:59)
     day_closed (409): a bill line or sale would land on a closed day
POST /bookings/{ref}/invoices       AF   {bill_to} -> numbered invoice with a snapshot of the bill
GET  /invoices?from=&to=&status=&booking=   AF      GET /invoices/{number}  AF (with snapshot)
POST /invoices/{number}/status      AF   {status: paid|unpaid}; {status: void, reason}: A
GET  /settings/invoice              AFP  {header, footer, receipt_width: 58|80}      POST: A
GET  /free-rooms?…&except=REF       AF   rooms free for a change to that booking; occupied = a guest still in
POST /bookings                      AF   {room_id, check_in, check_out, guest, guest_id?, rate_kobo?, check_in_now?, deposit_kobo?, deposit_method?, registration?}
GET  /guests?q=&limit=              AF   newest first; q matches name, email, company, ID number or phone (any format)
GET  /guests/{id}                   AF   profile: details, notes, stays, duplicates (same phone); a merged id opens the guest it went into
POST /guests/{id}                   AF   {name, phone, email, notes, details: {id_type, id_number, nationality, address, company}}
POST /guests/{id}/merge             A    {from_id}: moves that guest's bookings here; final
GET  /bookings/{ref}                AF   booking + bill lines + totals
POST /bookings/{ref}/folio          AF   {kind: charge|payment|discount*|refund*, amount_kobo, method, description, reference}  *A
POST /bookings/{ref}/folio/{id}/void A   {reason}
POST /bookings/{ref}/check-in | check-out {force*} | cancel {reason} | no-show     AF (*A)
     check-in answers 409 {code: registration_incomplete} while required details are missing
GET  /bookings/{ref}/registration   AF   ID, nationality, address, purpose, party size…   POST: AF (same fields)
GET  /register?from=&to=            AF   check-ins between two dates (at most 3 months)
GET  /settings/registration         AF   fields, ID types, required      POST {required: [...]}: A
GET  /reports/summary?from=&to=     A    occupancy, revenue, ADR, RevPAR, daily, money received by method
GET  /reports/payments?from=&to=    A    money received each day, by method (totals match summary)
GET  /reports/sales?from=&to=       A    bar & restaurant: by outlet, item, staff, method; voided orders
GET  /reports/taxes?from=&to=       A    each tax and rate, base and amount; the closed bills with their taxes
GET  /reports/stock                 A    stock on hand valued at cost, now
GET  /reports/sources?from=&to=     A    arrivals booked online, walk-in or reserved at the desk
GET  /reports/csv/{name}?from=&to=  A    Excel-ready CSV: rooms, payments, sales-items, sales-outlets,
                                         sales-staff, sales-methods, taxes, tax-bills, stock, sources
GET  /audit                         A
GET  /staff   POST /staff   POST /staff/{id}       A   {full_name, role, active, password?}: a password set here is temporary
                                         a new role clears the person's own permission changes
POST /staff/{id}/unlock   POST /staff/{id}/sign-out   A
GET  /permissions                   A    every permission {key, area, label} and each built-in role's defaults
GET  /roles                         A    roles with base, perms, added/removed (vs the built-in base), staff count
POST /roles                         A    {id?, name, base, perms[]}: new (id 0, based on a built-in role but admin) or change
DELETE /roles/{id}                  A    the hotel's own roles only, when nobody has them (409 otherwise)
POST /staff/{id}/permissions        A    {perms[]}: this person's permissions; {perms: null} back to the role's
POST /staff/{id}/clear-pin          A
POST /auth/pin                      approvers  {password, pin}: own supervisor PIN, 4–8 digits
GET  /settings/approvals            AF   {void_limit_kobo, discount_limit_kobo} (null = never ask, 0 = always)
POST /settings/approvals            A
GET  /shifts/current                AFS  {shift: null | the open shift with running totals}          (S = bar staff)
GET  /shifts?from=&to=              AFS  shifts opened in the period (last 7 days by default); everyone's with shift.all, else your own
POST /shifts                        AFS  {float_kobo}: open your shift; 409 if one is open
GET  /shifts/{id}                   AFS  a shift with its payments (the handover); someone else's: 404 without shift.all
POST /shifts/{id}/close             AFS  {counted_cash_kobo, counted_pos_kobo?, counted_transfer_kobo?, note}
                                         a cash difference without a note: 400 {code: note_needed}
     A permission the person lacks: 403 {code: no_permission, permission, error}.
     Voids and discounts over a limit: 403 {code: approval_required}; send the same request again with
     approval: {username, pin} (a wrong or locked PIN: 403 {code: approval_refused}).
     Letters above (A, F, H, S…) are the built-in roles' defaults; each route needs one permission
     (internal/hotel/permissions.go), and internal/e2e/testdata/access_matrix.txt lists them all.
POST /settings/online-booking       A    {enabled}
GET  /backup   POST /backup {folder} A   hotel PC only: last backup, "Back up now" (folder empty = nightly folder)

Bar, kitchen and stock (roles: S = admin, frontdesk, pos · K = S + kitchen · T = admin, store)
GET  /outlets  /menu?outlet_id=     all     POST: A
GET  /in-house                      S    checked-in guests, for charge to room
GET  /orders/open  /orders/closed?date=     S
POST /orders                        S    {outlet_id, table_id?, label}: one open bill per table (409 table_busy)
POST /orders/{ref}/items            S    {menu_item_id, qty, note}
POST /orders/{ref}/lines/{id}/void  S    (logged)
POST /orders/{ref}/pay              S    {method: cash|pos|transfer|other}
POST /orders/{ref}/charge           S    {booking_ref}
POST /orders/{ref}/void             A    a bill from a closed day: 409 day_closed
GET  /tables?outlet_id=             S    tables with their open bill (order_ref, total_kobo, opened_at)   POST: A {outlet_id, name, seats, active}
POST /orders/{ref}/table            S    {table_id} (0: none)
POST /orders/{ref}/hold  {label}    S    POST /orders/{ref}/resume   S
POST /orders/{ref}/split-items      S    {moves: [{line_id, qty}]} (qty 0: the whole line) -> the new bill
POST /orders/{ref}/split-pay        S    {parts: [{amount_kobo, method} | {amount_kobo, booking_ref}]}; all amounts 0 = equal
                                          parts; must add up to the bill (400 wrong_total); at most one room part
POST /orders/{ref}/discount         A    {amount_kobo | rate_bp, reason, approval?}; both 0 removes it; over the bill: 400 too_much;
                                         over the discount limit: 403 approval_required (see Roles above)
GET  /menu/categories?outlet_id=    S    POST: A {id?, outlet_id, name, sort, active}
GET  /settings/pos                  S    {allow_negative_stock}   POST: A
Menu items take {category_id | category, shop}. A shop item with no stock left: 409 out_of_stock.
Orders carry subtotal_kobo, discount_kobo, discount_bp, discount_reason, charged_kobo (on a room bill), table_id,
table_name, held, held_label and payments [{method, amount_kobo, staff_name, created_at}].
GET  /kitchen   POST /kitchen/lines/{id} {status: preparing|ready|served}     K
GET  /kitchen/served    POST /kitchen/lines/{id} {status: recall|undo}    K
GET  /kitchen/service   POST /kitchen/run/{id} {status: dispatched|delivered} S
GET  /kitchen/report?date=YYYY-MM-DD[\&csv=1]  kitchen.report
GET or POST /kitchen/printer/{id} {ip}  menu.manage, hotel PC only
GET  /stock   POST /stock   POST /stock/{id}/move {kind: receive|issue|count, qty, note}   GET /stock/{id}/moves   T

Prices and power
GET  /quote?room_type_id=&check_in=&check_out=   AF   nightly prices, taxes, total
GET  /seasons  /taxes                              POST: A   {…, effective_from}
GET  /power                          AF   devices (keys never returned)
GET  /power/discovered  A
GET  /power/energy?day=YYYY-MM-DD  or ?from=&to= (up to 92 days)  A  (owner equivalent GET /owner/api/energy)
POST /power/project   DELETE /power/project  A  (hotel PC only)
POST /power   POST /power/import (devices.json body)   A
GET  /power/rooms                    AFH  each room in words: state, guest, cleaning
POST /power/{id}/switch {on, reason, minutes?}   POST /power/{id}/automatic   A (power.override)
POST /power/bulk {ids, on, reason, minutes?}     POST /power/rooms/{id}/off {reason, minutes?}   A (power.override)
POST /power/{id}/check  AF
POST /power/rooms/{id}/cleaning   …/cleaning/more   …/cleaning/done   AFH
```

**Owner, `/owner/api`** (`Authorization: Bearer <token>`):

```
POST /login
GET  /status  /today  /board  /report  /bookings  /payments  /audit
POST /settings      {booking_enabled?, pay_online?, paystack_subaccount?, telegram_chat_id?, notify_guests?}
POST /telegram-test
POST /pairing-code
GET  /page          the Booking page tab: text, photos by room type, space used and limits
POST /page          {description, amenities, policies, map_url, whatsapp}
POST /photos?kind=cover            body: the photo itself (JPEG, PNG or GIF, up to 10 MB)
POST /photos?kind=room&room_type_id=N
DELETE /photos/{id}
```

**Public, per hotel:**

```
GET  /
POST /book          pay=online|hotel
GET  /pay/return
GET  /logo
GET  /media/<name>-1600.jpg | -800.jpg | -400.jpg     photos, cached for a year
GET  /api/availability
POST /api/book
```

**Platform admin, at `/admin/api`** (admin token from `POST /admin/api/login`): `GET /me`, `GET /totals`,
`GET /hotels?q=&filter=all|offline|suspended|edge|cloud&page=&fresh=1`, `GET /hotels/{id}/audit`,
`POST /hotels/{id}/suspend {suspended, reason}`, `POST /hotels/{id}/reset-owner`, `POST /hotels/{id}/pairing-code`, `GET /audit`,
`GET|POST /billing/settings {price_per_room_kobo, minimum_kobo, trial_days, grace_days, extra_after, extra_room_kobo, year_months,
founding_hotels, founding_days, count_highest}` (one left out stays as it is), `POST /billing/preview` (the same body; saves nothing),
`GET /hotels/{id}/billing`, `POST /hotels/{id}/billing/price {price_per_room_kobo, minimum_kobo, until, reason}` (null price: everybody's again),
`POST /hotels/{id}/billing/paid {invoice, months, reason}`,
`POST /hotels/{id}/billing/extend {days, reason}`. The hotel list also takes `filter=unpaid`.

**Owner subscription, at `/owner/api`** (owner token): `GET /billing`, `POST /billing/pay {months: 1|12} -> {url}`, `POST /billing/auto {on, yearly}`,
`POST /billing/forget-card`. Paystack sends the owner back to `GET /owner/billing/return`. While a subscription is
unpaid, every other owner endpoint except `GET /status` answers `402 payment_required`.

**Platform:** `POST /paystack/webhook`, plus the `/edge/v1/*` endpoints for hotel servers (`/edge/v1/snapshot` is used for restores).

## Done and tested

Run `go test ./...`. Highlights:

- **No double booking:** 50 simultaneous guests try to book 3 rooms, and exactly 3 succeed.
- **Late payments:** a payment that arrives after its hold expired, and one that arrives after the booking was cancelled, are both handled.
- **Bills:** deposits, charges, voided lines, duplicate transfer references, and check-out being blocked while money is owed.
- **Housekeeping:** check-out marks the room dirty, and out-of-order rooms are never sold.
- **Cash shifts (T16):** with a fake clock, a front desk cashier's shift counts only what she took while it was open: bill payments by cash, card and transfer, a cash refund, and a bar bill split between cash and card; money taken before it opened, by someone else, or voided doesn't count. Expected cash is ₦20,000 float + ₦34,000 − ₦2,500 = ₦51,500 to the kobo. A second open shift is refused, ₦500 short without a note is refused, the close-out is fixed afterwards even if a payment is voided later, and the activity log and the admins' bell both have the shortage. End to end, a cashier on the hotel PC closes ₦500 short with a note; another cashier can't see or close her shift; and the owner sees it on the VPS.
- **Roles and permissions (T15):** every staff route was sent to each of the six built-in roles before the change and after it; the record (`internal/e2e/testdata/access_matrix.txt`, 150 routes) is identical except for the nine new routes. A hotel's own role (front desk plus voids, minus new bookings), a built-in role with a permission taken away, one person's own additions and removals, a role change clearing them, admin always having everything, and unknown permissions from another release being ignored are all checked. Deleting a role in use is refused. Supervisor approval: no limits means no question; at the limit no question, a kobo over it asks; a ₦0 limit always asks; approvers never need anyone; a wrong name, a wrong PIN or someone who can't approve is refused; five wrong PINs lock it for 15 minutes even against the right one; a cleared PIN approves nothing; PINs never appear in the staff list or the copy on the VPS. End to end, a night auditor voids a ₦10,000 charge only with the owner's PIN, a ₦2,000 one without, the activity log says who approved it, and taking voids away from that one person stops them.
- **Bar and restaurant extras (T22):** one open bill per table (a second is refused, also by the database), the table map with how long a bill has been open, moving a bill between tables, hold and resume by another person; a 12.5% discount on ₦12,345 rounds half up to ₦1,543.13, a fixed discount can't exceed the bill, voiding the items leaves the total at ₦0 not below, discounts are audited and reported; ₦10,000 in three equal parts is ₦3,333.33, ₦3,333.33 and ₦3,333.34; a bill paid ₦5,000 cash and ₦3,500 by card writes exactly those two payment rows; one part to a room keeps the ORD- number on the guest's bill, two room parts are refused; split by items (part of a quantity), not leaving an empty bill; shop items take stock off and are refused at zero (and allowed below zero when the hotel says so), bar drinks are unchanged, and the tax report counts ₦750 of VAT inside ₦10,750 of shop sales; categories (created by name, renamed on their items, kept per outlet); closed-day refusals (day_closed for void, split or paying again a bill of a closed day); the money and sales reports by method with split bills; the upgrade filling in payments, room charges and categories for old sales, logged once so the VPS copy gets the same rows; tables, categories, discounts, held orders and payments on the VPS copy and after a restore. Through the API on a real hotel PC: bar staff can't add tables or give discounts, a split paid two ways reaches the VPS copy.
- **Staff notifications (T27):** with a fake clock, each role gets only its own: an online booking, low stock, a dish ready, a room cleaned, rooms given and a room sent back (that housekeeper only), a fault reported, given (that person only) and fixed, a power device not answering, and a guest still in after the check-out time (not before it, and once). Reading and removing are per person, someone else's ids are ignored, nothing goes into the change log, the list shows a week, and after 30 days they are removed. End to end, an online booking made on the VPS reaches the front desk's bell on the hotel PC once, even if the guest's request is sent twice, and no other role; a dish ready reaches the bar and not the kitchen or housekeeping.
- **Maintenance (T19):** bad reports are refused (no title, no place, out of order for an area, unknown priority or room); a fault takes its room out of order (an alert event, and it stops being sold), a second fault keeps it out until both are fixed, then it comes back as dirty; most urgent first; only the person given a job (or a manager) starts and finishes it, with what was done and a cost; someone from outside can be given it; out of order can be switched on and off later; cancelling needs a reason; the monthly report (counts, cost, hours to fix, by place); everything reaches the VPS copy. Through the API on a real hotel PC: the barman can report but not close a room, housekeeping can't give jobs out or read the report, the storekeeper can't cancel and doesn't see costs, and the activity log has the entries.
- **Housekeeping jobs (T18):** rooms given out today and up to a week ahead (not the past, not to unknown staff); each housekeeper sees and works only their own rooms; to clean, cleaning, done and inspected, with the room board following; a room being cleaned can't be moved; supplies come off stock (repeats added up), marked with the room and housekeeper; the cleaner can't inspect their own room, and a room sent back needs a reason and comes back to be cleaned; rooms out of order can't be started; the supply report by room and by housekeeper at the cost when used; standard supplies replaced (a removed item is deleted on the VPS copy too). Through the API on a real hotel PC: housekeepers can't give out rooms, inspect, mark rooms inspected by hand or read the supply report, and the jobs reach the VPS copy.
- **Online and offline:** a full online → offline → online booking cycle over real HTTP.
- **Paystack:** pay now through a fake Paystack, including a payment that arrives while the hotel is offline and is delivered when it reconnects. A forged webhook is rejected.
- **Cloud-only hotels:** their staff app works, and a staff token cannot be used at another hotel.
- **Load test (`cmd/hmsload`, [docs/load-test.md](docs/load-test.md)):**
  - 200 and 400 real hotel servers ran against one VPS on one CPU core, with guests viewing pages and booking.
  - Every hotel came back within 19 seconds of a VPS restart.
  - After all of it, 400 of 400 hotels' VPS copies matched their own databases.
  - It found a "database is locked" failure for transactions that read before they write; every database now uses `BEGIN IMMEDIATE`, covered by `TestReadThenWriteWaitsForOtherWriters`.
- **Group bookings:**
  - One taken room refuses the whole group: no booking, no group and nothing in the change log is left behind.
  - The group bill adds up the rooms, including a desk rate and a deposit shared out from the first room.
  - A group payment is shared out in room order; a repeated transfer reference counts once.
  - Group check-in is all or none: a missing ID number refuses every room and names the first.
  - Group check-out is refused while the group owes, is allowed once another room's payment covers the one that owes (a single room's check-out is still refused), and can be forced by an admin but not by the front desk.
  - The owner gets one alert per group action. The activity log records each one.
  - The group reaches the VPS copy and comes back on restore.
  - The all-or-nothing rule, the balance check and the reference check were each checked to fail when switched off.
- **Expenses and profit:**
  - Expenses are checked: no future dates, none over a year back, no empty category, no zero or absurd amounts. A void needs a reason and can't happen twice.
  - The report adds categories case-insensitively and leaves out voided expenses and other months.
  - Profit counts room nights in the month (a stay over New Year is split), bar sales, and other charges less discounts. A bar order charged to a room counts once; voided bill lines don't count.
  - The figures are checked to the kobo, including the twelve-month table.
  - The front desk can record expenses but sees only their own. Bar staff can't record any. The report, profit, download and voids are admin-only.
  - The download lists voided lines without adding them, and every action is in the activity log.
  - Expenses reach the VPS copy.
  - Counting bar sales once and leaving out voided expenses were each checked to fail when switched off.
- **Hotel profile:**
  - Settings saved the old way, on the hotel PC only, are copied into the profile by the upgrade.
  - Contact details are checked. Logos are shrunk, and transparency is kept.
  - Everything reaches the VPS copy and comes back on restore. That includes a new PC that was started once before being restored.
  - The public page shows the profile and links the logo (with caching); guest emails and SMS use it.
- **Booking page:**
  - The text is checked: lengths, `https` map links only, and WhatsApp numbers turned into the international form.
  - Photos: a sideways phone photo comes out upright with no camera data; 6 per room type, 40 and 20 MB per hotel; a new cover deletes the old files; a refused or failed upload leaves no files; deleting removes the files; leftovers older than an hour are cleaned up and newer ones kept.
  - Another hotel's owner can't delete or see the photos, or use a room type that isn't theirs, and its address doesn't serve them.
  - The page shows the text, amenities, policies, map, WhatsApp, cover and lazy-loaded room photos, plus the search and preview tags, and stays under 50 KB. It also works for a hotel with its own PC, whose room types come from the VPS copy.
  - The cover clean-up, the limit per room type and the clean-up after a refused upload were each checked to fail when switched off.
- **Security:**
  - Every staff route (91 of them), called with another hotel's token, is refused. The other hotel's rooms, bookings, staff, guests and activity log stay unchanged. An owner's token and a forged token are refused too.
  - A hotel's public pages, by path and by subdomain, never show another hotel's rooms, prices, guest or payment, and the other hotel's payment page answers 404.
  - Every page has the security headers, and no page has inline script. HSTS is sent on the VPS only.
  - Oversized requests get 413.
  - Login limits per address (shared across hotels and login pages) and per owner email, on the VPS and the hotel PC.
  - Pairing codes work once and expire. Changing `HMS_SECRET` with `HMS_SECRET_PREVIOUS` keeps people logged in.
  - Each of these tests was checked to fail when its protection is switched off.
- **Reports:**
  - One week at a test hotel, checked to the kobo: money received per day (refunds subtracted, bar sales included, totals equal to the summary); bar sales by outlet, item, staff and method, with a voided line and a voided order; VAT and service charge per tax, with an early departure counted on the day it left; booking sources; stock value at cost.
  - Every CSV file starts with the byte-order mark, ends with a total row, uses Excel line ends and gives each bill's taxes in its own column. A guest name that looks like a formula is made harmless. Only admins can download.
- **Closing the day:**
  - Days close in order, once only. Ten desks closing at the same moment produce one close.
  - The frozen figures match Reports for that day, with the no-shows included.
  - Only the guests the desk ticks become no-shows. A ticked guest who has just checked in stops the close.
  - With the clock set back to a closed day, bill lines and bar sales are refused, but online payments are still recorded.
  - The automatic close waits for its time and catches up missed days. Guests who didn't arrive and paid nothing become no-shows; those with a deposit stay booked. With that setting off it marks none, and a close by hand marks only the guests the desk ticks.
  - A bill line from a closed day can't be voided (whatever its kind) and the bill marks it locked; today's lines still can be.
  - It runs on the hotel PC for edge hotels and on the VPS for cloud-only hotels. The close reaches the VPS copy and the owner's morning summary.
- **Invoices:**
  - 20 invoices made at the same moment get numbers 1 to 20, with no gaps or repeats.
  - Numbers start again each year, and a void invoice's number is never reused.
  - Invoices are snapshots that later bill changes don't touch, and voided lines never appear.
  - Paid, unpaid and void (with reason) work; only an admin can void.
  - Invoices reach the VPS copy.
- **Stay changes:**
  - Extend, shorten, move the arrival and move rooms, with exact naira amounts for each pricing choice. A preview saves nothing.
  - A taken room is refused, and a room with a guest still checked in is refused for check-in, walk-ins and moves.
  - A guest moved out of a room leaves it dirty, and power follows them.
  - The history reaches the VPS copy, and revenue follows the change.
  - The late fee works as a fixed amount or a percentage, once only.
  - Overstays are flagged by date and by check-out time.
- **Booking calendar:**
  - The right stays are drawn: cancelled bookings and expired online holds are left out.
  - Stays crossing the edges of the view are included.
  - Rooms are in number order.
  - A 100-room hotel with a full month loads in a few milliseconds.
  - Housekeeping can't see the calendar.
- **Staff passwords:**
  - Five wrong passwords lock a login, and it unlocks on time or by an admin.
  - Changing a password signs out the other devices.
  - Imported staff and admin resets must choose a new password before doing anything else.
  - "Sign out everywhere" works for staff and for admins.
  - No password reaches the activity log.
- **Bar and kitchen:** a bar order goes through the kitchen screen, is paid in cash or charged to a room, and stock moves with every sale, void and count.
- **Telegram:** the test message, booking alert, a single morning summary, and the offline and back-online alerts (against a fake Telegram).
- **Replacing a PC:** a dead hotel PC is replaced from the VPS copy and syncing carries on. Restoring into a folder that already has data is refused.
- **Backups:** a backup restored into a new folder matches the original row for row, including a hotel whose database was not open. Old backups are pruned to 7 daily + 4 weekly, folders that are not backups are never touched, a restore into a folder with data is refused, and a PC restored from a backup older than the VPS copy stops uploading.
- **Photo backups:** a photo uploaded by a real owner is in the VPS's nightly backup and comes back on a restore. Only new photos are copied, half-written ones are skipped, a deleted photo moves to that night's trash and is gone after 30 days, a restore of an older night gets deleted photos back, a missing photo folder never empties the copy, a USB copy leaves photos out, and the off-site upload sends each photo once and retries one that failed.
- **Power all-off, bulk, types and schedules (three fake breakers):** room all-off switches both room devices off and is logged; several devices switch together; with only AC chosen, check-out switches the AC off and leaves the lights on without reporting tamper; a schedule whose time has just passed switches the corridor lights on, once. A unit test fires a schedule at 18:00 and 06:00 Lagos time (17:00 and 05:00 UTC), catches up after the PC was off, and skips switches more than 12 hours old.
- **Power incidents (fake Tuya breaker):** cleaning power comes on, is not reported while it runs, and goes off by itself; a second one for the same room is refused, and housekeeping cannot switch devices directly; power switched on again opens one tamper incident and one alert, resolved when the power goes off; staff resolving one while the power stays on stops it reopening until the power has been off; a check-in resolves it; a breaker that stops answering is marked unreachable after 3 checks with one alert, and a restart of the hotel PC does not alert again. Unit tests cover the 3-in-a-row rule, recovery, and the cleaning checks.
- **Daily email and weekly digest (fake SMTP and fake clock):** nothing on the day of signing up; nothing at 06:59; at 07:00 with the mail server down nothing is lost, and it goes on the next check; however often the loop runs, one a day; moving the time to 18:00 sends at 18:00 and not at 07:00; switched off sends none. The digest goes once on Monday (not Sunday, not again on Tuesday) and again the next Monday. The email has occupancy, revenue, money received, money owed and low stock, guest names escaped in the HTML, and no outside links or images. "Send me today's report now" does not use up the day's email. Unit tests cover money owed (in the house, left owing, dropped after 30 days), the power section, the week dates and the up/down wording.
- **Every alert:** against the fake Telegram: a desk booking, check-in, desk payment, late check-out, check-out, an overstay found at Close the day, low stock (once only), a room out of order, staff login (off by default, then on), power on in an empty room and a power device that stops answering (with a fake Tuya breaker); a switched-off alert is never sent; quiet hours make non-urgent alerts silent and leave urgent ones loud; bad settings are refused; test email, SMS and Telegram arrive.
- **Hotel events:** a check-in (desk or walk-in) records exactly one event in the change log, a failed check-in records none; the event becomes one Telegram message; with the hotel's internet cut (the hotel PC keeps running) the event waits and is sent on reconnection marked as delayed; repeated pushes and a VPS restart send nothing twice; an event older than the limit is dropped; cloud-only hotels' events are sent too.
- **Subscriptions:** against fake Paystack, Telegram, SMS and email: the trial, the first bill a week ahead with one reminder per channel, a price change that leaves an issued bill alone, overdue, suspension (booking, guest messages and dashboard stop; the hotel PC and the cloud staff app keep working), paying by link with the webhook arriving twice, paying one bill twice (refund flagged), automatic card payment on the due date, a declined card retried once a day, a failed link payment, reactivation, and free days. Unit tests cover billing dates (31st of the month, leap years), states and SMS length.
- **Admin console:** admin login, and owner, staff and admin tokens each refused on the others' APIs. The hotel list and totals (online, never connected, rooms, bookings, Paystack), search and filters. Suspending: the page stops offering booking and new bookings are refused, a guest already paying is still confirmed, the owner cannot switch it back on, and the hotel PC keeps working and syncing. Resetting an owner's password, a pairing code that connects a new PC, the audit log (with no passwords or codes in it), and "last seen" surviving a VPS restart.
- **Import:** an old-system dump with messy data is imported. The bills balance, staff roles map correctly, a dry run writes nothing, and a second import is refused.
- **Prices and taxes:** weekend rates, seasons (including one specific to a room type) and taxes are applied. A tax never changes earlier stays, and stopping one keeps it on the bills it already applied to. Changing a tax a guest has arrived under makes a new version from tomorrow at the earliest; one nobody has used yet is corrected in place. Adding a tax after a walk-in, stopping it on a day someone arrived, and restarting it after guests arrived while it was off all start the next day, leaving every arrived guest's bill as it was; each was checked to fail with the rule switched off.
- **Taxes inside bar prices:** a room bill leaves the bar items out of VAT, the tax report finds ₦2,250 of VAT inside ₦32,250 of drinks (on the spot and charged to rooms), profit leaves it out, and with two such taxes each gets its share. Unticking it the same day leaves the guest who arrived that morning alone, and the next day's new guest pays VAT on top of their drinks. Switching the rule off was checked to fail the test.
- **Guest messages:** SMS and email confirmations are sent (against a fake Termii and a fake SMTP server), Nigerian numbers are normalised, and owners can switch messages off.
- **Room power:** power goes on at check-in and off at check-out, power on in an empty room is flagged, manual switching works, and keys never appear in the change log.
- **Guest registration:** check-in and walk-ins wait for the details the hotel requires. The register lists arrivals in order, and it matches on the VPS copy. Housekeeping and bar staff cannot read ID numbers, and the booking record and activity log never contain them. The import maps the old system's IDs, including those kept only on the booking, and its car plates.
- **Tuya protocol:** the Go client works against a fake device built on tinytuya's own framing, and the real tinytuya client works against that same fake. Run `HMS_TINYTUYA_PATH=<dir with tinytuya> go test ./internal/tuya/`.

## Booking QR codes

The short BK- reference doubles as a verification code. The confirmation page and email show a QR with just that code. In staff Bookings, scan with a USB reader or type the reference and press Show. Supported browsers also offer Scan QR for a photo processed on the device. Check status, guest ID and payment separately. Owners can read their copy using `GET /owner/api/bookings?code=BK-XXXXXX` even when the hotel PC is offline. That copy may be behind.

## Room privacy and parking

In Rooms, set Do not disturb to pause cleaning and remove the room from pending counts. Clear it to resume work. Checkout clears it automatically. Desk and housekeeping can add signed, dated notes. Parking links a car to a confirmed or checked-in booking, or to a visitor's name when there is no booking. Search by plate, vehicle, guest, visitor, room or booking. Leave search blank for cars still here.

Staff API under `/api/v1` includes GET/POST `/rooms/{id}/notes`, POST `/rooms/{id}/dnd`, GET/POST `/parking` (`{plate, vehicle, ref}` for a guest or `{plate, vehicle, visitor}` for a visitor) and POST `/parking/{id}/leave`. Desk and admin get `rooms.dnd` and `parking.manage` by default.

## Download hotel data

Choose Setup → Backups & data (staff permission `data.export`, admin by default) or Settings → Hotel data in the owner dashboard. The audited routes are `GET /api/v1/export.zip` and `GET /owner/api/export.zip`. The server streams CSV files with amounts in kobo (100 kobo is ₦1). Browsers with a file picker can stream directly to disk. The owner's download uses the VPS copy, which can lag if the hotel is offline, and adds current photos from the VPS backup or new uploads awaiting backup. Keep this private file safe.

## WhatsApp confirmations

Set up a paid WhatsApp sender on the existing Termii account. Use **Integrations → WhatsApp** or set server defaults. In the VPS environment set `HMS_TERMII_WHATSAPP_DEVICE` to its device ID and `HMS_TERMII_WHATSAPP_TEMPLATES` to comma-separated approved name=ID pairs. Each template uses `hotel`, `reference` and `message` from the [Termii template API](https://developer.termii.com/messaging). Keep SMS configured. In owner Settings turn on guest messages, select the approved template name and enable WhatsApp (off by default). `POST /owner/api/settings` accepts `whatsapp` and `whatsapp_template`.

The queue attempts WhatsApp for online confirmations. Rejection or timeout falls back to one SMS part and retries failed SMS sends. Acceptance is not a delivery receipt. A timeout can result in both arriving. Sign-up codes always use SMS.

## Booking.com, Airbnb and Expedia calendars

In owner Settings choose one room and paste each site's private HTTPS iCal URL. Give the site the room's export URL. Copy it when shown and keep it private. Generating a replacement invalidates the previous URL immediately. Exclude calendar URLs from proxy access logs. Use `GET/POST /owner/api/calendars` and `GET /calendar/{token}.ics`. The exported dates include bookings and blocks on the VPS copy, which may lag during outages. No guest names are sent.

The VPS checks every 15 minutes. A complete all-day feed replaces that site's blocks by UID. A cancelled or missing event releases its dates. Removal takes effect on the next successful sync. The hotel PC applies changes for offline-capable hotels when connected. Invalid responses, unsupported recurrence or timed events, files over 1 MiB or 2,000 events, and requests exceeding ten seconds leave previous blocks intact.

**iCal is not instant. Sites can take 30 minutes to several hours to refresh. A room can still sell twice in that gap. Sell some rooms on one channel only.** If a site's reservation lands on dates one of your guests already has, the dates are still blocked, the front desk and admin get a **Possible double booking** notification naming both, and the owner gets one Telegram alert, so someone can call the site or move a guest straight away. Check that each site offers iCal for your listing and avoid feeds that re-export imported blocks back to their source.

## Change history on the hotel PC

Once daily during synchronisation the hotel PC removes superseded change records acknowledged by the VPS and older than 14 days. The latest change per record, all unacknowledged changes and the actual hotel records stay in place. If a recovered VPS copy is older than the retained history, synchronisation pauses. Restore a more recent VPS backup. No staff action or API call is needed for routine cleanup.

## Next

Use [the stability evidence and rollback steps](docs/stability-final-proof.md)
for the isolated capacity and physical recovery gates. The meter simulator
is test-only. A lost network connection cannot establish loss of mains.
The load generator requires numeric loopback and refuses off-origin
redirects. No new service or environment setting is required.

Review [the T159 audit and test plan](docs/ghms-engineering-2026-12-27.md).
Pilot the PC update, changed quotes, interrupted payments and recovery with
test credentials first. Verify a real settlement only during an approved pilot.

Pilot the [Telegram desk](docs/telegram.md) with one owner and one staff account before offering registration codes to everyone.

For the platform console, pilot one opted-in hotel with the actual Termii
and SMTP accounts. Check a received test message, its usage counter and
the admin activity log. Verify the location link on a physical phone.

The non-accounting work left (speed on a 2 GB VPS, release sign-off, search,
maps, pages, search engines, security), with what is proved and what waits on
the owner, is in [docs/non-accounting-final-roadmap.md](docs/non-accounting-final-roadmap.md).

Every remaining task, with its priority and what counts as done, is in
[BACKLOG.md](BACKLOG.md). The next ones are:

1. **Finish T01.** `go.sum` is committed and CI now tests with the real SQLite driver; obtain approval for the first tag and run the three native checks below, and run the load test again with the real driver (`cmd/hmsload`, see [docs/load-test.md](docs/load-test.md)).
2. **Real-world pilot checks (T09):** real Tuya breakers, Paystack, Termii, email (the daily report) and Telegram accounts, and the Windows installer on a real PC.
3. **Pilot the kitchen and store** with a thermal printer and real counts.
4. **Check the staff app** on Android, iPhone and Windows.
5. **Verify the travel calendars and message templates** before accepting online stays.
6. **Capacity beyond 1,000 hotels:** run `tools/loadtest/run.sh` on a staging VPS of the target size, and let the VPS let go of idle hotel copies ([docs/capacity-2026-12-20.md](docs/capacity-2026-12-20.md)).
7. **Hotel positions pilot (T111, T139):** the map index is on the VPS and a first pilot ran on 25 December; once T139 is live, run the 200-hotel pilot again (the index doesn't need rebuilding), check a sample by hand with `hms locate accuracy`, and record false matches, speed, CPU and memory before running all hotels.

## ghms.ng

Point both ghms.ng and *.ghms.ng to the VPS and use both names in the Caddy block above with DNS challenge. Set -domain ghms.ng and -public-url https://ghms.ng. Keep request query strings out of proxy logs. Explore at /, search at /find, favourites at /saved, and see live prices at /for-hotels. Install from the browser or Share → Add to Home Screen on iOS. Rebuild icons with go run ./cmd/icons. Saved pages shown offline say that prices may have changed; bookings and map tiles are never stored.

### SMS setup

Use /signup. Only final confirmation registers a hotel. Register the Termii sender ID, configure HMS_TERMII_KEY and HMS_TERMII_SENDER, and set HMS_OTP_SMS_CHANNEL=dnd for Nigerian DND numbers after approval. HMS_OTP_DAILY_CAP defaults to 300 per rolling day. Set HMS_ADMIN_CHAT_ID for Telegram notices. For isolated development only, without a sender, HMS_DEV_OTP_LOG=1 logs the code. Use HTTPS for the secure wizard cookie. Owners can sign in by phone or email and reset by SMS. Unverified drafts expire after a day and unfinished verified drafts after 30 days.

**Frequently asked questions (T82).** `/for-hotels` shows five, `/questions` all 120 in twelve topics for guests, hotel owners, staff and job seekers. The questions page has topic navigation and local, optional text filtering; privacy and terms have section navigation without changing their policy text. They live in `internal/cloud/questions.go` and say only what the system does today: change them when it changes. While no price is set the pages say there is no charge right now, not ₦0.

**Being found on Google (T78).** Titles, link previews, site maps, town pages, and trackers (Google, Facebook, TikTok, Microsoft) set in the admin console: [docs/seo.md](docs/seo.md).

**Hospitality jobs (T137).** `ghms.ng/jobs` lists jobs that registered hotels post from the owner dashboard (Jobs). People apply with a short form or call the hotel; the hotel sees who applied under Jobs → Applications, and gets a Telegram alert if alerts are on. People looking for work post the job they want at `/jobs/post` after an SMS code (needs SMS set up in Admin → Integrations); the public sees their first name, the work and the town, and registered hotels see their phone under Jobs → Find staff. Super admins take posts down under Hotel jobs. Job pages carry JobPosting data for Google's job search. Posts are deleted after 60 days and applications after six months.

**Directory pages that answer more searches (T153).** "Hotels with a swimming pool in Lagos" and similar lists have their own title and are offered to search engines from 6 hotels; state and town pages link to them and answer common questions from our own numbers; listed hotels are described in a sentence or two: [docs/seo.md](docs/seo.md).
**Jobs to Google at once (T154).** Each job page carries JobPosting data and is in the site map. To have Google show a new job within minutes, connect Google's Indexing API in Admin → Integrations → Google job search: make a Google Cloud project, switch on the Web Search Indexing API, add a service account with a JSON key, add its email as an Owner of ghms.ng in Search Console, and paste the key. Each new or changed job is sent as updated and each closed one as deleted, up to 180 a day. With IndexNow on, Bing and others are told too. A closed job's page answers 410 Gone. The directory lets a real search engine read faster than a person: Googlebot or Bingbot, confirmed by looking its address up both ways, may read 1,200 pages a minute from one address; everyone else keeps 90. Cloudflare's proxy (orange cloud) is safe to switch on: the server takes the visitor's address from CF-Connecting-IP when, and only when, the request comes from one of Cloudflare's published addresses (T157).

**Every hotel offered to Google (T136).** Every published hotel in the guide is in the site map, also those we know only by name and town; a super admin can keep those back (admin console, Google and adverts). Claim and stop pages are no longer blocked in robots.txt, so Google sees their noindex; each hotel's own address answers robots.txt. A new hotel's own address is in the site map from the day it signs up, and Bing and others are told within minutes (IndexNow on). What each Search Console reason means: [docs/seo.md](docs/seo.md).

**Finding a hotel (T83).** The home page is search, hotels near you, hotels to book, popular places, states, then what this phone viewed lately. Directory lists have numbered pages of 24 and filters for facilities, and cards have save, call and directions. In the admin console, Hotel guide has a page to approve photos together, an Undo for each import and the first-year goal. See `docs/hotel-guide.md`.

**The platform console (T88).** `/admin/` was rebuilt: one design, numbers that open their lists, server pages everywhere, photo and import centres, a follow-up list for hotels that haven't joined, roles, sign-ins that can be ended, and server measurements. The server's updater now waits while an import runs. See [docs/platform-console.md](docs/platform-console.md).

**Hotels' databases on the VPS (T104).** The VPS closes a hotel's database when nobody is using it: 20 seconds after it was only read, 5 minutes after it was written to. About one open database per 2 MB of the server's memory is kept (1,024 on 2 GB); `HMS_OPEN_HOTELS` sets another number. The console's System page shows how many are open, the most so far, and the open files against the limit. Measured figures: `docs/capacity-driver-2026-12-20.md`.

**Pressed twice, saved once (T106).** The staff app numbers every change it sends. If the same button is pressed again before the answer comes, or the Wi-Fi drops just after the hotel PC saved and the person tries again within two minutes, the hotel PC repeats its first answer and saves nothing more. The numbers are kept in memory for ten minutes; bill payments also keep theirs in the database. A new bar or restaurant sells from the *Main store* until you choose its department under Stock → Departments and outlets; the Stock page now says so when that looks wrong.

**Long lists (T105).** Every list in the staff app reaches its oldest row: guests and their stays, groups, invoices, expenses, shifts, stock movements and requests, repairs, closed orders (choose the day), closed days, cars and power incidents. The hotel PC sends one page at a time with the total, so a hotel with ten years of records opens them as fast as a new one. The figures above a list are for the whole list. Printing prints the page shown; for every expense of a month use *Download CSV*, which now has all of them.

**Rooms that aren't clean yet (T102).** No guest goes into a room marked *To clean* or *Cleaning*: not a walk-in, a booked guest, a group, or a guest moving rooms. The desk chooses another room, records that the guest is here and waiting, or asks a manager. A manager (anyone allowed to approve, under Setup → Roles & permissions) types their username and PIN on the same screen, with a reason; both go in the activity log. Set PINs under your name → Password. The bell tells the desk within about 15 seconds of housekeeping finishing a room a guest is due in. Closing the day never marks a waiting guest as a no-show. A room with a guest in it, or out of order, can't be opened this way. The front desk may still mark a room clean themselves, as before, because in small hotels they do the cleaning; that is in the activity log too, and the owner can take it away by unticking *Clean rooms and change their cleaning status* for the role.

**Publishing hotel photos (T92).** *Publish All Eligible Photos* publishes every photo a written permission covers, in one press, with live progress, pause, unpublish and undo. Guests get a gallery over the whole screen to swipe through. See "Photos" in [docs/hotel-guide.md](docs/hotel-guide.md).

**Tools for running the platform (T90).** The console has one search over everything, a score for each directory record, tools to mend many records at once, notes, saved lists, setup progress, income ahead, notices for owners, a month report and more. The *Hotel checker* compares records with the web (an AI service; needs a key, put in on the console) and with our own map (free), and shows guests the nearest landmarks. See [docs/platform-console.md](docs/platform-console.md) and [docs/hotel-guide.md](docs/hotel-guide.md).

**Approving hotel photos in bulk (T89).** In Photo centre, write a real permission down once, for photos, hotels or an import, then approve one photo or thousands. Photos without permission, without a file or with a doubtful hotel are left out and the reason is shown. See "Photos" in [docs/hotel-guide.md](docs/hotel-guide.md).

**The staff dashboards (T87).** The owner, front desk, cashier and housekeeper each open on one screen of their own: four numbers, four quick actions, the work list and what needs attention (`internal/staffapi/web/dash.js`, rules in `docs/design.md`). *Guest bills* lists who owes, most first; *Receipts* prints a receipt again without a new payment. A hotel adds the Cashier role under Setup → Roles & permissions → *Add a Cashier role*. Every list that can grow has numbered pages. A payment tapped twice on a bad network is recorded once (`folio_lines.request_id`, migration 0035). App files are sent compressed and by fingerprint, so an update never mixes old and new scripts (`internal/staffapi/static.go`). Going back: install the previous `hms`; it runs on the same database.

**Moving to another room from a day (T176).** Under **Change dates or room**, give the first night in the new room and choose it. The nights before stay in the old room, on the same booking and bill, and the old room can be sold from that day. Printed bills and invoices name both rooms, and Accounts credit each room type with its own nights. The desk chooses the price of the nights after the move: as now, the price list, or a special price. On the day, Home and the room board remind the desk; **Move to room … now** on the booking does it and sends the old room to cleaning, and **Stay in room …** drops the plan. See [docs/change-room-design.md](docs/change-room-design.md).

**One box, rooms that act, and what is next (T186).** Press `/` (or Ctrl+K), or tap the search on a phone. Type a name or a room, or a job with it: `in 104`, `out 204`, `pay ada`, `clean 108`, `book 105`, or a screen's name. Tapping a room offers what can be done there now: check in, take what is owed, check out, book, mark as clean. The board is grouped by floor when room numbers say so (101, 204), shows who owes money to staff who may see bills, and refreshes itself every 30 seconds. Home has a **Next** card with the most urgent guest or room and its button. Every action goes through the same checks as on its own screen, a guest who owes is never checked out from the box, and nobody sees an action their role doesn't allow. The code is `internal/staffapi/web/desk.js`; `python3 tools/uicheck/desk.py --hms ./hms` presses through it and checks the records.

**Dashboards that never guess (T92, T57).** Each part of a staff Home loads on its own. If one fails (room status, guest bills, the cash shift), Home says which, shows a dash instead of a number, keeps what it had with the time it was last right, and offers Try again; a cashier is never told "No shift open" when the shift could not be checked. The owner dashboard says "Can't reach ghms.ng" instead of showing the login form, and marks old figures with their time. `/today` carries `owing` (who in the hotel owes, from one query, for staff who may take payments) and the front desk's Take payment tile uses it. `tools/uicheck` checks that a failed request never shows as a figure. Audit: [docs/audit-2026-12-20.md](docs/audit-2026-12-20.md).

**Long lists a page at a time (T95).** `/api/v1/audit` and `/api/v1/bookings` (and the owner's `/owner/api/audit` and `/owner/api/bookings`) take `?page=&size=` (up to 100) and answer `{items, total, page, size}`; the activity log also takes `q`, `from`, `to`, and finds plain words ("payment taken") as well as codes. Without `page` they answer as before. Migration 0036 adds booking indexes (status, check-out, check-in and check-out times); on a 300-room hotel with 120,000 old stays Today went from 86 ms to 0.3 ms and guest bills from 15 ms to 0.2 ms. Going back: the old `hms` runs on the upgraded database; the indexes are only extra.

**Owner overview (T96).** `/owner/api/overview?month=YYYY-MM` and the Overview tab: earned and money received (kept apart) today and this month, against the same days of last month; occupancy, average room rate, RevPAR; what guests in the hotel and guests who left owe; expenses recorded and a profit estimate shown only when expenses were recorded, with what it leaves out; short cash shifts; money by staff and by method; room types; repair costs. To look at it in a browser without a real SMS: `HMS_OWNER_DEMO=/tmp/owner-demo.txt go test -run TestOwnerDemoServer -timeout 30m ./internal/e2e/` writes a local address and login to that file (test fakes only; nothing in `hms` changes).

**Emails (T117).** Every email goes out with a plain-text part and a clean HTML part made from the same words: the sign-up code shown large, links as a button, booking details as a table, the booking QR inside the email. The platform greets the mail server by the From address's domain, and marks its emails as automatic. If an email can't be sent, the log and the admin's "Send a test" say which step failed: the server, the secure connection, the user name and password (with Gmail, an app password), the From address or the recipient. Sign-up codes are sent while the page waits, so they arrive at once. For Gmail and Yahoo to trust the emails, the From domain needs SPF, DKIM and DMARC records at its DNS host.

**Pin from the address (T120).** At sign-up the address comes before the map pin. The pin step searches for it at once and places the pin to start, then says how exact it is: "This place", "This street, not the building", or only the area, where the owner taps the hotel. A town's middle is never used as the pin. It searches our own map index first (when `osm-index.db` is there), then OpenStreetMap's address search (Nominatim, at most one search a second, answers kept a day, only for sign-ups that proved their phone or email, 40 searches each). `HMS_GEOCODER_URL` points to your own Nominatim, or `off`. The pasted-link box takes any Google Maps link, including maps.app.goo.gl short links (opened on the VPS, Google's addresses only), place links, the 6°27'35.4"N 7°32'16.8"E form, and plain numbers.

**Several photos, made smaller first (T121).** The sign-up takes up to 6 photos at once: the first is the cover, the others become photos of the hotel. The dashboard has a "Photos of the hotel" section (up to 12: the building, the lobby, the pool) that opens the gallery on the hotel's page, before the room photos. Every photo, at sign-up and in the dashboard, is made smaller in the browser before it is sent: at most 1600 px on its long side, as a JPEG, so an 8 MB phone photo goes up as a few hundred KB. The VPS then keeps its usual sizes (1600, 800 and 400 px), so a card on a phone loads a small file. The sign-up photo step had the site's 1 MB request limit, which refused most phone photos with "the request is too large"; it now allows 6 photos of up to the usual photo limit each.

**A cleaner sign-up (T122).** The sign-up and the password reset are pages of their own, with a quiet header and footer and no site menu or phone tab bar. On a computer, the steps are listed beside the form, and a small preview shows the hotel page as it fills in. On a phone, Back and Next stay at the bottom of the screen. The review step groups everything under Hotel, Owner, Location and Photos.
**The same photo only once (T123).** A hotel can't add the same picture twice, also when the second copy was made smaller, saved again or sent as PNG: each photo keeps a fingerprint of what it shows (`photos.print`). The dashboard says where the photo already is; the sign-up adds it once and says so. Photos saved before this get their fingerprint the next time the hotel adds one. Different hotels may use the same picture.
**Photos and house rules from the staff app (T63).** The hotel admin, or anyone given "Change the booking page's photos and house rules" under Roles, opens **Booking page** in the staff app's Setup menu: the cover photo, photos of the hotel (with what each shows), each room type's photos and the house rules (Allowed, Not allowed or Not shown). Photos are made smaller on the phone or computer before they are sent and go through the same checks as the owner dashboard (picture type, size, 40 photos and 20 MB per hotel, no same picture twice). Removing a photo asks first. Staff can't change prices, rooms, the description or contact details here, and every change is in the activity log. The pictures and rules live on ghms.ng, so on a hotel PC this one screen needs the internet: without it, it says nothing was changed and offers "Send again"; the rest of the app keeps working offline.

**A professional hotel page (T124).** Each hotel's page opens with its cover photo, its area, town and state, the review average (once it has three reviews) and buttons to see the rooms, message on WhatsApp or call. The dates sit in a card under the photo. Below come a photo mosaic (one big photo and four small; any photo opens the bigger view, with "See all N photos"), the description with the amenities ticked off, the rooms (photo beside the details, the price per night and the total for the stay, "Only N left" when few are free), house rules and reviews. On a computer the contact card stays beside them: address, phone, email, WhatsApp, directions, map and share. The "Book directly with the hotel" points show only while online booking is open. A hotel with no rooms yet shows "Rooms and prices are coming soon" with its phone and WhatsApp, and a hotel that hasn't filled in its address shows its sign-up address. The page runs no script and stays under 50 KB.

**News from the hotel (T125).** In the owner dashboard, "News and notices" posts news, offers and notices to the hotel's page, each with an optional photo and dates. Up to 6 show as cards under "News from the hotel". A post marked "Show at the top of the page" (for example "We are closed on 25 December") also shows in a band over the banner.

**Fully booked dates and room alerts (T126).** When the chosen dates are sold out, the hotel's page says when each room is free again and offers the first free night. With the platform's Telegram bot set up (Admin, Integrations), guests can tap "Tell me on Telegram"; the bot messages them once, with the booking link, when a room frees up for their dates. Nothing is held for them, and /stop ends their alerts. The bot reads its messages with Telegram's getUpdates, so it must not have a webhook set. `WaitEvery` (5 minutes) sets how often waits are checked.

**Photo labels (T127).** In the dashboard, each photo of the hotel can be labelled (Frontage, Reception, Pool…). Guests see the label as the caption, and the frontage comes first.

**The premium look (T128).** One design language ("Night desk") runs through the product: a deep navy sidebar, cool white pages and brass only for what needs a second look. The sales page for hotels (/for-hotels) opens with a night hero showing the app on two phones. The owner dashboard has the staff app's shell: a sidebar on a computer, and an app bar with a floating tab bar on a phone. Hotel pages show a floating Call, WhatsApp and Book bar on phones. The shared tokens are at the end of `internal/staffapi/web/app.css` (apps) and `internal/cloud/platform_web/app.css` (public pages).

**Speed (T129).** The owner dashboard's files carry a fingerprint (`owner.js?v=…`) and are kept by the browser for a year; the page answers 304 when unchanged, so a repeat visit downloads almost nothing. Fonts are kept for a year. The home page fetches the shared stylesheet in the background for the pages people open next.

**Passwords (T130).** A hotel's own address sends /signup and /signup/reset to the platform, so "Reset password" works from a hotel's login. In the owner dashboard, Settings has "Your password" and, for hotels without a hotel computer, "Staff passwords": a temporary password for anyone, the admin included, confirmed with the owner's password and recorded in the activity log. Staff still change their own password in the staff app, under their name.

**Daily register for the Police and DSS (T131).** In the staff app, Guest register → "Daily register for the Police and DSS" downloads a PDF of every guest lodged on a chosen night: the hotel's name, logo and contacts, a summary, a table of the guests, Appendix A with each guest's full details, Appendix B with required details still missing, and a place to sign and stamp. "PDF of these arrivals" does the same for arrivals between two dates. The PDF is made by the hotel's own server (`internal/pdfdoc`, standard library only), so it works offline, and each download is in the activity log. Needs the "See the guest register for the police" permission.

**Registers that show they are genuine (T132).** Each register PDF carries a code, a fingerprint, a QR code, an engraved wave pattern and micro-text borders on every page. Scanning the QR code opens `https://<hotel>.ghms.ng/v/<code>`, which says whether ghms.ng knows that register and shows the hotel, the night, when and by whom it was made, the number of guests and the fingerprint (no guest details). The record of each register (`register_prints`) is kept at the hotel and copied to the VPS, so a register printed offline can be checked once the hotel is back online.

**Accounts and QuickBooks (T133).** Accounts (staff app, for people who may see reports) is a double-entry journal worked out from what the hotel already records: each guest's bill day by day, payments and refunds, bar orders with the tax inside their prices, expenses, and cash over or short at the end of a shift. Nothing is typed twice and past months are there too. It opens with the profit and a bar for each day, then the trial balance as a T-account, debits facing credits, checked against the reports, the journal by account, CSV downloads, and account names that can be matched to the hotel's own QuickBooks. QuickBooks → Export makes a zip for QuickBooks Online (chart of accounts and journal entries as CSV, cut into files of under 1,000 rows) or QuickBooks Desktop (one IIF file). A calendar shows which days were sent. An exported day can't be exported twice; if a bill or an expense on it changes later, the page shows what changed and exports a correction. An export that was never imported can be undone. Guests' names are never in the files. Written journals are in the files; opening balances and stock on hand are not (stock is a cost when it is recorded as an expense). Tested against the formats Intuit documents, not yet in a real QuickBooks company. Code: `internal/hotel/books.go`, `quickbooks.go`.

**The full ledger (T164).** Accounts is now a complete set of books for what the system covers. *Overview* sets what the hotel has against what it owes and the owner's money. *Statements* has profit and loss (beside the period before), balance sheet, cash flow, owner's money and the full trial balance, on screen, as CSV and as one PDF made offline, with a front page, notes and a place to sign (its fonts, Source Sans 3 and Outfit, are inside the program: `tools/pdffonts.py`). *Accounts* lists over 125 ready-made accounts and the hotel's own; each opens on its page with a running balance, and each line leads to the bill, shift or journal behind it. *Journals* records what daily work can't show (cash banked, a Paystack payout and its charges, equipment, loans, owner's money) in plain words; the debits and credits are worked out. A journal is written, approved and then never changed, only reversed; a hotel can insist on a second person. *Opening balances* are typed or read from a trial balance saved as CSV. *Closing* checks a month and keeps its figures as they were; the desk goes on working, and later changes to a closed month are brought into an open one by one journal. New permissions: write journals, approve and reverse, change accounts, close months (Admin by default). What the figures leave out is always listed: stock isn't valued yet, and no VAT is claimed back by itself. No accountant has reviewed it yet. Plan and measurements: [docs/accounting-engine-roadmap.md](docs/accounting-engine-roadmap.md). Code: `internal/hotel/journals.go`, `periods.go`, `statements.go`, `opening.go`, `ledger_chart.go`, `internal/staffapi/ledger.go`, `web/accounts.*`.

**Shorter web addresses (T119).** At sign-up, under the web address box, a hotel can tap one of up to six free addresses made from its name. For "Danny White Hotel": dannywhitehotel, danwhite, danny-white, dwhotel, dannyw, or with the town. Only free, allowed addresses are shown, and the owner can still type their own.

**How email is sent (T118).** Integrations → Email (SMTP) → Change asks how the platform sends: a Gmail account, Google Workspace, Microsoft 365, Zoho, a sending service (Brevo, SendGrid, Mailgun, Postmark) or another mail server (custom SMTP, such as your web host's). Each way checks what it needs before saving. A Gmail account always sends from its own address, because Gmail blocks mail it sends from any other address (550 5.7.30, DKIM). Workspace and the others send from their own domain, and a custom server must be on the public internet. The password can be left empty when only the From address or port changes. "Check what Gmail checks" looks up the From domain's SPF, DKIM and DMARC records.

**Is the map right? (T220)** Hotel checker → **Map audit** answers it with
people, not with a guess. The server draws exact positions by chance, two
people look at each without seeing the other's answer, and "99%" is said only
when the numbers carry it (299 looked at and none wrong, 473 with one wrong).
The claim ends by itself after six months or when many positions are new. How
many hotels *have* an exact position is shown beside it as a different number.
**Look again** lists checked positions with something against them, such as an
address that changed since: those stop being exact until a person looks. How it
works: `docs/geospatial-trust-architecture.md`, section 2b.

**Placing hotels by hand (T143–T145).** Hotel checker → Map positions has "Needs a closer look" for thin matches; a directory record can make a link the hotel opens at its gate; the Pin desk gives staff one unplaced hotel after the other beside our own map. See [docs/locate.md](docs/locate.md).

**Before SMS is ready (T151).** With a mail server set up and no SMS, job seekers confirm their email instead of their phone; hotels are told the number wasn't checked. Once SMS works, codes go to the phone again by themselves. A phone checked by SMS takes over a post with its number; an email never can. Limits a day: 300 sign-up texts (`HMS_OTP_DAILY_CAP`), 1,000 sign-up emails (`HMS_OTP_EMAIL_DAILY_CAP`; keep it under what your mail service allows), and for one internet address 40 texts or 150 emails, because phone networks put many people behind one.

**The home page (T150).** The hotel at night (`images/hotel-night.svg`, made from the day drawing by `docs/design/night.py`) with the search in front, and the number of listed hotels and states from the directory itself. Styles are still written into the page, which stays under 50 KB.

**Where every hotel stands, and safe review (T148, T149).** Hotel checker → Map positions gives each directory hotel one outcome, by state, with its list and the way left to 4,000 buildings. An approved position changes only from the hotel's record, with a reason; a decision made on an old screen is refused. See [docs/locate.md](docs/locate.md).

**Every hotel on the map (T142).** The directory's map shows a number on each state, and closer in on each town, for the hotels whose exact place nobody has checked; only approved positions are pins. It needs `osm-index.db` for more than the 40 biggest towns. See [docs/locate.md](docs/locate.md).

**Hotel positions from our own map (T111).** `hms locate index` turns the OpenStreetMap extract of Nigeria into `osm-index.db` (on the scraper VPS; copy it to `/var/lib/hms/guide/osm-index.db`, or set `HMS_OSM_INDEX`). In the console, Hotel checker → Map positions starts a run (a pilot of 200 hotels first), shows its speed, finish time and GPS coverage by state, and applies a finished run as candidate positions after copying the directory; a run can be tried first and taken back. Each result has a class (high-confidence hotel match, street, area, conflict, not found) and its evidence; nothing is approved without a person, a town's middle is never a hotel's place, and only positions a person approved measure distance in "hotels near me". `hms locate` does the same from a terminal and moves results between servers; `hms locate compare` puts a second free list, Overture Places, beside a finished run without changing anything (T140), and `hms locate overture` makes its good fits a run of proposals for a person to check (T141); `tools/locate/monitor.sh` shows progress, CPU and memory. See [docs/locate.md](docs/locate.md). For the 200-hotel review with people (T175), `hms locate pilot-sample` draws the same stratified list for the same seed and `hms locate pilot-report` adds the reviewers' files up; it only reads ([docs/map-pilot.md](docs/map-pilot.md)). Links a hotel opens at its gate (T144) now also say how the pin was placed (the phone's location and how close it said it was, by hand, typed, or the address search), as evidence for the person approving. Map console speed at 11,000 and 20,000 hotels: `HMS_MAPBENCH=11000,20000 go test -run TestMapConsoleSpeed -v ./internal/guide/` ([docs/agent1-discovery-map-completion.md](docs/agent1-discovery-map-completion.md)).

**Search Console (T107).** Submit only `https://ghms.ng/sitemap.xml` (built fresh on every request; see [docs/search-console.md](docs/search-console.md)). Every public page in the site map carries schema.org data (the questions page as an FAQPage, the contact page as a ContactPage, a breadcrumb on each), and `www.ghms.ng` redirects permanently to `ghms.ng`.

**Several rooms in one online booking (T160).** A hotel's page links to
`/rooms`, where a guest picks 2 to 5 rooms, of the same kind or different ones,
and says who sleeps in each. The page shows each price, the taxes and the
total, and only offers to book when every room can be had. The hotel's own
system then holds all the rooms in one step, or none. The guest gets one code
(`GR-…`) and one receipt and pays once, on Paystack or at the hotel; the payment
is shared over the rooms' bills. At the front desk it is an ordinary group:
search or scan its code. If a guest pays after the hold ran out and any room has
gone, no room is booked and the payment shows as owed back, as for one room.
A hotel PC must be on this release or later: older ones refuse with a clear
message and hold nothing. Bank transfer to the hotel is not offered here.
**Destination photos (T161).** The "Popular destinations" tiles show a real
landmark of the state, from Wikimedia Commons. Photographers are credited on
the terms page (`/terms#photos`), as their licences require: keep that list.
To add a state, follow the note at the top of `internal/cloud/landmarks.go`; a
state without a photo shows our own drawing. Use only photos marked public
domain, CC BY or CC BY-SA, never one copied from a search page.

**Search by dates (T162).** When a guest gives dates, `/find` says which hotels
have rooms available for their party and what the whole stay costs with taxes.
Available hotels come first. Sold-out hotels come last, along with the next
day the same stay fits. Hotels without capacity for the party are left out.
“Available on my dates” shows only hotels with confirmed availability. The VPS keeps a small summary of each
listed hotel's booked nights in memory and reads it again only after a change at
that hotel, so searching opens no hotel's database. After a restart it takes a
moment to read every hotel; until then a hotel shows as before, with no claim
about the dates. A hotel whose PC is offline is never said to have a room. The
summary only helps guests choose: the hotel's own system checks again when they
book. Totals follow the hotel's weekend prices, seasons and taxes, and match its
own page. Guests can also compare nearby days, filter by free cancellation,
facilities (from the list on the hotel's page) and paying online.

**Drop-down lists (T163).** Public pages style `<select>` once, in `app.css` and
`templates/layout.html`. Set `background-color`, not `background`, on a select, or
its arrow is lost. The open list is ours with a mouse in Chrome, Edge and Opera;
phones, Safari and Firefox open their own. While no job is open, `/jobs` shows
kinds of work that each start a "work I want" post.

**The look of the public site (T86).** One stylesheet, `internal/cloud/platform_web/app.css`. Its colours, corners and shadows are named once at the top; green means "you can book" and nothing else. The home page carries the part above the marker "the home page stops here" inside itself, so keep that part small. The hotel and the destinations are our own drawings (`docs/design/art.py` makes them) and stand for a place, never for a hotel: a verified hotel that takes bookings gives the home page its photo instead, and a listed hotel with no approved photo gets a plain row of buildings. Filters and "More" open without a script.

**How a search is read (T187).** `internal/guide/plan.go` finds the place, what the hotel must have ("with a pool") and the words left; `ranking.go` puts the exact name first. A name or town in several states is asked about, not guessed. To see why a hotel comes where it does: `hms search why -data /var/lib/hms -q "hotels in Aba"`. To measure search on the directory (reads only): `hms search check -data /var/lib/hms -part holdout`. See [the standard](docs/discovery-quality-standard.md).

**A whole sentence in the search box (T210).** "Hotel in Uyo for 2 this weekend under 30k" fills in the form: `internal/guide/trip.go` reads dates, people, rooms and money, and never makes up a date. Each result says why it is there (`reasons.go`). `hms search coverage -data /var/lib/hms` counts what the directory has and lacks by state (`-towns` by town), and `hms search doubts` lists public hotels whose address names another state, for a person to check. All only read. Evidence and what is left: [docs/agent3-discovery-completion.md](docs/agent3-discovery-completion.md).

**Search, reports and health (T84).** The search box offers places and hotels while typing (`/api/suggest`, 300 requests a minute for each address) and forgives spelling (`internal/guide/search.go`); the page says when it shows something other than what was typed. Guests can report a listing, and ask to cancel from their receipt: the hotel is told and decides, nothing is cancelled by itself. Admin has System health (backups, disk, messages, payments, errors, features) and answers for reports and messages. Owners of a paid plan hear a month before their free time ends. What was checked for safety, and what wasn't: `docs/security.md`.

**Collected hotels (T85).** `hms-hotels` on the VPS backs up, tests on a private copy, asks, and puts them on the site; `hms-hotels undo` goes back. See `docs/hotel-guide.md`.

**The console (T230).** Press Ctrl K, or /, to go to any screen, hotel or payment. The menu has nine areas; Overview starts with what needs a person. Its look, checks and every screen: [docs/console-pinnacle-evidence.md](docs/console-pinnacle-evidence.md).

**Hotel guide (T77).** Hotels that haven't signed up, by state, name, map and distance, with no booking. Off until `HMS_DIRECTORY=1`. The admin console counts visitors to the public pages, what they do and the most wanted hotels, as daily totals that don't say who anyone is. Imports, checking, ownership claims, invitations, going back and what isn't done: [docs/hotel-guide.md](docs/hotel-guide.md).

**Our own map (T75).** The VPS holds one file with the whole map of Nigeria, `/var/lib/hms/map/nigeria.pmtiles` (about 1.3 GB), and serves small squares of it at `/map/<version>/<z>/<x>/<y>`. Browsers keep each square, so nothing is fetched twice, there is no map fee or API key, and visitors' map views no longer go to an outside map service. `hms-update` sets it up (a good file in `/root/map/nigeria.pmtiles` is moved into place, otherwise it is downloaded in the background) and the `hms-map` timer fetches a fresh one every month; a damaged or wrong download is refused and the old map stays. Refresh by hand with `sudo systemctl start hms-map` and see `journalctl -u hms-map -n 20`. Allow 5 GB of free disk. `HMS_MAP_FILE` gives another path, and `HMS_MAP_FILE=off` turns our map off. The map isn't in the nightly backups because it can be downloaded again.

**Kept fast (T76).** Squares are sent without what the pages never draw (shops, landmarks, names in other languages, and buildings except close up), and the busiest are kept ready in memory (24 MB at most). The map's scripts come as one file, `map-own.js` (or `map-outside.js` without our map), joined when the server starts. The home page carries its stylesheet inside it, shows the nearest hotel before it fetches the map, and asks for the map's squares while the map's script is still on its way. A cookie named `near` (1, never a place) says this browser lets us see its location, so the page leaves room for the nearest hotel. Timings and how they were taken: `docs/speed-t76.md`.

**The hotel map answers at once (T232).** Checked positions and the console's totals are kept in memory until the directory's file changes, whoever changed it (`internal/guide/kept.go`, `spots.go`). The page asks `/api/directory/view` once for a view a little bigger than the screen. Above the map, guests can find the hotels closest to an airport, a market or an area (`findplace.go`, our own map file). Before and after: [docs/map-speed-t232.md](docs/map-speed-t232.md).

**What we really know (T233).** Console → Map → *Numbers and lists of work* counts what is checked and what isn't, by state, town and LGA, each number with what it is a part of, and lists what to put right next (`internal/guide/truth.go`; `hms search truth`, `hms search work`). A rounded point, the middle of an area or a point several hotels share is never approved as a building. `hms search people` lets people who don't work on search judge it ([how](docs/search-people.md)). Evidence: [docs/discovery-map-final-evidence.md](docs/discovery-map-final-evidence.md).

The outside picture map below takes over by itself when there is no good file, when the squares or the drawing library don't load, and for places outside Nigeria.

Our map is cut from the free [Protomaps](https://protomaps.com) build of OpenStreetMap (ODbL; keep the credit on the map) and drawn by protomaps-leaflet 5.1.0, served locally with its BSD licence.

Leaflet 1.9.4 is served locally with its BSD licence. HMS_MAP_TILE_URL defaults to https://tile.openstreetmap.org/{z}/{x}/{y}.png. HMS_MAP_ATTRIBUTION adds provider credit alongside OpenStreetMap. Respect the tile usage policy, keep browser caching and attribution, never download areas in bulk and switch providers before heavy traffic. City centres adapted from [GeoNames](https://www.geonames.org/) under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).

**The landing page (T72)** has two actions: find a hotel (a search box and **Use my location**) and **List your hotel**. Product screens, steps, questions and the request form are on `/demo` only, so the everyday pages stay short (T74). In the owner dashboard, listing status, featured placements, referrals and guest reviews are under **More → Listing and reviews**.

- **Sign-up checks (T116).** Admin console → *Integrations* → *Sign-up checks*: a new hotel proves who it is with a code by SMS, by email, or both (then both codes are needed). At least one stays on, and a channel can be switched on only once it is set up (or in test mode, `HMS_SIGNUP_TEST=1`, which shows its code on screen). Password resets use SMS while it is on, else email. A phone that took no code is kept as not verified, and never opens an earlier sign-up's draft. One account per phone and per email.
- **Sign-up, step by step (T116).** Contact and code, hotel, owner, plan, address, map pin, **photo**, review. *Use my current location* starts a fresh high-accuracy browser location watch on a tap, aiming for 10 m for up to 45 seconds. A fix within 20 m may place the pin; within 100 m requires explicit acceptance, and rougher fixes only show a search area. The owner can cancel, retry or place the pin by hand. Old fixes and late callbacks cannot replace a manual pin. Accuracy is an estimate from the device, not a verification of the hotel. Run the mocked browser GPS regression checks with `node --test tools/uicheck/signup-gps.test.cjs`. The photo (JPEG, PNG or GIF, up to 10 MB) is made afresh as one 1600 px JPEG, so nothing from the camera such as where it was taken is kept, waits in `data/signup-photos` and becomes the hotel's cover. It can be skipped; unfinished ones are removed after two days.
- **Guest search.** Type a place or hotel, or try “Hotels in Enugu with a pool and parking under ₦50k tonight”. On `/find`, a complete phrase starting with “hotel(s) in”, “at” or “around” can set facilities, a whole-naira nightly limit, adults and dates. “Under” excludes the amount and “up to” includes it. Tonight and tomorrow mean one night in Nigeria. This weekend runs from the coming Friday through Sunday, or one night on Saturday. Shorter requests such as “Ikeja tonight for 3 nights” and “Enugu tomorrow for 2 adults and 1 child” also work for known states and listed city centres. A duration alone never supplies a start date. The resulting URL contains the actual dates and filters. Hotel data and booking rules still decide which stays qualify.
  - **Dates and guests.** The form works without scripts. In supporting browsers, `trip.js` adds date shortcuts, guest and room controls, a summary and quick facility filters. Escape or the close button discards edits. Done keeps them for the next search. Guests can adjust the number of nights with plus and minus, or change a selected place without resetting the trip. Each room needs at least one adult. When no hotels match, guests can remove price, rating and facility filters together while keeping the trip.
  - **Browser check.** With Playwright and Chromium installed, run `python3 tools/uicheck/trip_search.py ./hms` against a local build. The test starts a disposable server and checks phone, tablet and desktop widths, keyboard navigation, location refusal and the fallback form. Optionally set `CHROMIUM` to a local browser executable.
- **Hotels near me (T109).** *Use my location* lists every hotel we know the place of, registered or only in the directory, in strict order of distance: within 1 km, then 3, 5, 10, 25 and 50, ten at a time. A featured hotel is labelled and never moved up. Only a registered, approved hotel gets a booking button. The map shows the visitor, each hotel with its distance, and the way to the one chosen; it is fetched only when it is about to be seen.
  - *Finding the device* (`near.js`): the quick position first, satellites when that is slow, rough or fails, then where the phone was in the last half hour. A new tab waits for the guest to tap *Near me*, even if permission was granted previously. A recent result can be reused within the same tab. After denial the guest can retry or enter a place using the existing search box.
  - *Privacy.* The browser sends the position in the body of `POST /api/nearest`; it is used for that answer and never stored, logged or put in an address, and the answer is `no-store`. Search and the directory pass it to the home page in the tab's own memory, wiped as it is read. Addresses such as `/find?lat=6.60&lng=3.35` hold two decimals at most (about 1 km).
  - *Hotels nobody has placed on the map* are listed by the neighbourhood or town in their address, with no distance and a note that says why. A town's centre is never used as a hotel's place.
- **Hotels near you in the big picture (T112).** Once a visitor's position is known (after a tap or from a recent result in this tab), the home page's big picture becomes a slider of up to 8 hotels near them: photo, name, distance, area and a few facilities or the price. Only hotels within 50 km with an approved position carry a distance; hotels of their area found by address follow with none. Before that, or with nothing near, it stays the drawing: never a hotel from another state. A hotel without a photo of its own shows the drawing, never another hotel's photo.
- **The home page on a phone (T113).** The heading, then search with labelled location and search buttons on small phones, then the hotels near the visitor (or the drawing), then a small *Browse by state*. *Send my location on WhatsApp* is beside the hotels found. After the first quick position the phone's satellites are asked up to three more times, until the position is right to about 20 m; each better one quietly updates the list and the distances. The nearby and enhanced search styles are in `near.css`, which `near.js` loads, so the home page stays under 50 KB.
- **Easier for a first-time guest (T224).** A town spelt like a much bigger one is answered *and* offered ("Did you mean Ikeja, Lagos?"), never swapped by itself. "Near" a landmark on our own map (an airport, a mall, a university) lists the hotels within 10 km first, with the distance, but only those whose position a person has checked; until there are any, the page says so. Search results for a place have the directory's map. Lagos and Abuja lead the home page's destinations. On a phone the first result starts about 360 px down instead of 520. "Directory listing" is now "Call to book" or "No online booking yet", and a hotel without a checked number offers a look on Google Maps, other hotels in the town, and a way for guests to send the number to the review list.
- **Doors that open (T238).** Place addresses people type lead to the right page: `/hotels/lagos`, `/hotels/port-harcourt`, `/hotels/lagos/victoria-island` (301 to the one address each place has) and `/hotels/near/abuja-airport` (a search). A town in two states is asked about, never chosen. An unknown place gets our own *Page not found* with a search box. The search results page no longer jumps as it loads: the server sends the search bar in its final shape. On a phone the bar at the foot is *Home, Explore, Map, Saved, Account*; *Account* opens the menu (owner login first), as guests have no accounts. `/saved` has *Data and storage*: use less data (also on when the browser sends `Save-Data`), and clear kept pages and photos. [Evidence](docs/guest-doors-t238.md).
- **A tidier home page (T115).** One spacing scale (56 px between sections on a computer, 40 on a phone), four popular destinations a row from 600 px wide, hotel features kept to one line (a feature that doesn't fit is left out, never cut), a quieter *Directory listing* label and three footer columns on a tablet.
- **Share on WhatsApp (T110).** Every hotel near me, directory page, card and booking page opens WhatsApp with the hotel's name, address, map link and page ready to send; without an approved position the map link is left out. *Send my location on WhatsApp* on the home page finds the phone and opens WhatsApp with a map link to it. The visitor picks who gets it and presses send; the position doesn't pass through our server.
- **Hotel positions (T109).** Console → *Hotel positions* counts, in all and by state, the hotels with an approved position, with only a proposed one, with a street address alone, and those a visitor can find by distance. *Look for more on our map* proposes a position where our own map has a hotel of that name in that state; where the map also has the road in its address within 300 m, it goes on a list where a person can open each, tick the right ones and approve up to 50 together. Nothing is approved by itself. After this update the server reads the map once more by itself, for roads and neighbourhoods: some minutes, in the background.
- **Road routes (optional).** Set `HMS_ROUTE_URL` to an OSRM server to draw the road and show its length and driving time (`POST /api/route`), to registered hotels and to directory hotels with an approved position. A road that starts or ends more than 1 km from the two places is not shown. The guest's position, to about 10 m, is passed on to that server, so use one you run or trust. Without it the page shows the straight-line distance and says so.
- **Order.** Around a guest's own position, hotels are strictly closest first, with featured ones labelled. City, state and name searches still start with up to three featured hotels.
- **Search** understands plain words such as "hotels in Lekki". Near me looks within 25 km, then shows the closest there are.
- **Places without a listed hotel (T252, #278).** Search used to know only places that hotels name. It now also reads the towns, villages, neighbourhoods, landmarks and bus stops of our own map, so "Hotel in Trans-Ekulu" says where Trans-Ekulu is and shows the hotels of the closest town under that town's own name.
  - A real place is never put right into another one ("Ogui" is not Ogun). A likely slip is only offered: "Did you mean Awka?". Several places with one name are asked about, not guessed.
  - The state comes from the file of borders when it is installed (`HMS_GEOGRAPHY_DB`, default `/var/lib/hms/geodata/nigeria-geography.db`). Without it the page says "near Benin City", and no state.
  - *Near me* keeps the facilities and the highest price asked for. They show as buttons that can be tapped off. A reading right only to 500 m to 5 km (a phone indoors, most computers) still gives the hotels, each "less than" so far, and says that we can't tell which is closest. Rougher than that, or older than two minutes, no hotel is measured: the page gives the hotels of the closest town by address when only one town can be meant, and the state only when the whole circle is inside it.
  - After the update the server reads the map once more in the background, for the bus stops. Optional files, the trial on the server and how to go back: [tools/geodata/DISCOVERY.md](tools/geodata/DISCOVERY.md).
- **Pages.** Lists have 24 hotels a page from the server ("25–48 of 86 hotels"). The address holds the search, filters, order and page, so it can be shared. Changing a filter starts at page 1.
- **Repeat visits.** CSS, scripts and pictures have an address with the build's fingerprint (`/platform_web/v/<build>/…`) and are kept for a year. Pages are checked on every visit and answer 304 when nothing changed, so paused bookings show at once. The service worker keeps public directory pages (25, for 7 days) and public hotel photos (80, for 30 days). It shows a saved page only when offline or after 6 seconds without an answer, under a note with the time it was saved. It never keeps hotel booking pages, sign-up, owner or staff pages, API answers, map tiles or any address with a position.

Saved names and recent text searches stay on the device. The owner dashboard shows setup progress and lets owners update their location. A listing needs a pin, an active room with a positive online rate, a photo and no suspension.

### Bank transfers to the hotel's own account (T73)

For hotels that don't use Paystack. The owner adds an account under **Payments** in the dashboard (changing it needs the password again, and the owner is told by SMS and Telegram). Guests then see **Bank transfer** when they book.

1. The room is held for the time the owner chose (1 to 24 hours, 2 at first). The guest gets a private page, also by SMS, with the account, the amount and the booking code.
2. **I have paid: send proof on WhatsApp** opens WhatsApp to the hotel with the message written, and tells the owner. The room is then kept until the hotel answers, for up to 24 hours past the deadline.
3. The owner taps **Money received** in the dashboard, or the front desk does on the booking (`folio.post`, `POST /api/v1/bookings/{ref}/transfer-received {amount_kobo}`). That puts the payment on the bill, confirms the booking and texts the guest. Part payments leave the rest owed.
4. With no word from the guest by the deadline, the room is released and the guest is told. Late money can still be confirmed: the room is kept if free, and otherwise the owner is told to refund.

**Front desk QR card.** Payments → **Print card** opens a page to print and stand on the desk (`/desk-card`). Guests scan it (`/d`), type their booking code and phone, and see where to pay, what is left to pay, or their receipt. A walk-in with a balance sees the hotel's account there; staff record that payment on the bill as usual. The guest's receipt page has a QR of the booking code for staff to scan.

**Owners can also** give a guest two more hours, send the SMS again (three times at most), message the guest on WhatsApp at no cost, and download a month as a spreadsheet. **Guests can** cancel before paying, which frees the room at once.

The platform never sees or checks the money: only the hotel can say it arrived. A hotel PC that is offline gets the confirmation when it is back. **Update hotel PCs before switching this on there:** an older version holds the room for only 15 minutes and lacks the front desk button.

Owner API: `GET /owner/api/transfers`, `POST /owner/api/transfers/account`, `POST /owner/api/transfers/{id}/received {amount_kobo}`, `POST /owner/api/transfers/{id}/not-received`, `POST /owner/api/transfers/{id}/more-time`, `POST /owner/api/transfers/{id}/resend`, `GET /owner/api/transfers.csv?month=YYYY-MM`, `POST /owner/api/receipt-sms {on}`.

### Receipts (T73)

Guests who pay online or by transfer get a receipt link in their confirmation SMS and email: `/r/<private code>`, with a complete payment history and a downloadable A4, 80 mm or 58 mm PDF. The A4 PDF uses coordinated forest-and-brass styling, serif amount and hotel typography, and a compact verification panel. Thermal PDFs have their actual roll width and short receipts use a variable page height. Long receipts paginate without dropping earlier payments. Guest receipt PDFs embed the hotel's actual uploaded logo and a vector verification QR, with a separate signed verification link and a security fingerprint tied to the logo and current payment record. The verification page shows only hotel, booking reference and current financial amounts; it never exposes the guest's name or private receipt link. Compare the printed amounts and fingerprint with live records; refunds, voids, profile logo changes or key rotation may change the fingerprint. Microtext is a visual security cue rather than certified anti-counterfeit printing. Staff can download a real PDF from the preview in 58 mm, 80 mm or A4. Payment and POS issuance uses the authoritative local record, writes an append-only issuance event in the existing replicated audit log, and never posts another payment. Its unguessable QR capability opens a privacy-safe issued/current record check after synchronization. Unpaired hotels print a local reference; an unsynchronized edge receipt is not claimed verified, and verification shows the last synchronized state. Open orders download as provisional bills, not paid receipts. If a URL exceeds the built-in QR encoder capacity, the full verification URL is printed as text. The guest can share the private link on WhatsApp, choosing the recipient themselves; anyone holding the link can open it until it expires. It is read from the hotel's bill each time, so refunds and voided payments show. No automatic WhatsApp message or payment is triggered. Owners can also send one whenever staff take a payment (off at first, as each SMS costs money).

**A receipt stays genuine (T242).** The QR on a guest's receipt leads to what that receipt said when it was given (amounts, fingerprint, day), kept in `receipt_issues` and never changed, and next to it what the hotel's records say now. A later payment, a refund, checking out, a new logo, a new private link or the link ending never makes a genuine receipt look false; changed amounts, a code from another receipt and a code at another hotel do. The same bill always gives the same code; only new amounts give a new one. The desk's receipts are compared by their own payment or order, not by the booking's balance. The page shows no name, phone, room or dates. Codes were read from black-and-white pictures at a thermal printer's resolution (203 dots an inch); a real printer still has to be tried.

### Guest messages

Messages to guests wait in `control.db` until sent, so a restart or an SMS outage loses none. Each is tried nine times over about ten hours, then the owner is asked to call the guest. SMS and email are ticked off separately, and a payment reported twice sends one message. If the VPS stops in the moment between a provider accepting a message and noting it, that message can go out twice.

### Featured placements

In Admin → Featured hotels set 7 and 30 day prices (₦0 disables sales), and capacity (initially six per state). Grants use Lagos dates with an exclusive end date. The owner pays via platform Paystack. Only signed successful webhooks activate placements. If another payment fills the last slot first, review the payment manually in Admin. A suspension or state change flags the placement for follow-up. No automatic refunds. Configure a billing+<hotel ID>@ghms.ng mailbox alias for Paystack when the owner has no email.

### Directory response checks

The guest server reads public cards in batches of up to 100 IDs. It checks
publication status on each read and checks both coordinates for nearby
results. Search scratch space and small render buffers can be reused.
No changes to booking, prices, ranking weights or availability checks.

Run `go test -run '^$' -bench '^BenchmarkGuestResponse$' -benchmem -benchtime=120x -count=3 -cpu=2 ./internal/cloud`.
For the comparison copy guest_response_test.go to the same package on
73fe327. Deterministic 8,000 hotels (SQL sequence 1..8000), warm in-process
HTTP, Go 1.24.6 linux/amd64, modernc SQLite v1.38.2, AMD EPYC 9V74,
about 9.7 GiB visible, virtual 20 GiB volume. No network or live guests.
Median of three per-run p50 / p95 / p99 (microseconds) / bytes allocated per request.

| Request | Before | After |
|---|---|---|
| Home | 1681 / 5101 / 9557 / 292440 | 1693 / 6688 / 14141 / 190029 |
| Browse | 3716 / 8326 / 13241 / 748734 | 2666 / 7064 / 10126 / 344446 |
| Town | 4475 / 10283 / 22489 / 615736 | 2744 / 7584 / 11888 / 402956 |
| Hotel | 1790 / 6325 / 8356 / 417870 | 1434 / 4363 / 7087 / 212414 |
| Suggest | 2990 / 5944 / 13071 / 710436 | 1219 / 1764 / 4886 / 93430 |

Home showed worse tail times despite fewer allocated bytes. Recheck under
controlled mixed load before drawing conclusions. These short runs on a
shared host cannot establish a production latency or capacity guarantee.

### Directory operations

During a room update the hotel stays listed but dated search and comparison
withhold availability until a fresh read completes. A second change during
that read requires another refresh. Guests can retry after the next directory
pass. Booking still checks with the authoritative hotel.

Admin → Directory handles listing verification, hiding with a reason, guest reports, demo leads and referral days (default 0). The reward in effect on registration is used after the first paid bill. The owner's Listing and reviews tab shows the referral URL and 30 days of aggregate activity. Counts are batched once per minute and may lose the last minute on restart.

### Guest reviews

A checked-out booking can receive one invitation through the existing message queue. Guest notifications must be on. Email goes to the guest when available. Owners must explicitly switch on paid review SMS under Guest reviews. The one-use link is tied to that checkout. The owner can reply and Admin → Review moderation can remove abuse with a reason. Cards show an average from three published reviews onwards.

### Launch checks

Use HMS_BASE_DOMAIN=ghms.ng and HMS_PUBLIC_URL=https://ghms.ng. Behind the supplied Caddy reverse proxy only, set HMS_TRUST_PROXY=1 so per-address SMS limits work. Keep the Go listener on localhost. The current load-test command needs -fake-sms and the isolated dummy Termii settings shown at the top of cmd/hmsload/main.go.

Before launch test the production SQLite build, HTTPS and wildcard routing, DND delivery, guest email, actual payment settlement, the map provider, Android and Safari installation. See docs/platform-checks.md for the local test results.


## Kitchen and room service

In Setup → Menu, select a kitchen printer for each outlet using its private IP. Leave it blank for screen-only service. The hotel PC sends each addition to an ESC/POS printer on TCP 9100 after saving the sale. If the connection fails, choose an 80 mm printer in the browser. Check paper separately, as a printer may accept a job while out of paper.

In Kitchen, start each dish and tap Ready. Recall returns it to preparation. Served removes a table dish from the board. Undo served is available for recent dishes from an open day. Timings shows the number ready and the average time from sending to ready by item and Lagos hour. Admins can download the CSV.

To deliver to a room, choose the checked-in guest and **Charge & send room service** before serving. This adds the order once to the room bill. Waiters see their open tables and ready dishes on Service board. Tap Dispatch to record who took the dish, then Delivered at the room. Front desk and bar receive alerts at ready and delivered. The new permissions are roomservice.dispatch and kitchen.report.

## Department stock

Existing quantities start in Main store. Receive deliveries there. Under Stock → Departments and outlets, add departments and choose which one supplies each outlet. Until assigned, an outlet uses Main store. Use Transfer for a return to Main store or a move between departments. A transfer leaves the hotel total unchanged. Use up records consumption, separate from transfers. A count replaces the balance of the chosen department only.

Any staff member with stock.request can ask the store for an item. Store staff review requests, approve or cancel, and tap Issue stock to transfer the approved quantity. Balances and use shows current balances and net use over the selected dates, including waste and reversing voids. Housekeeping supplies come from Housekeeping. Transfer supplies there before cleaning. Regular sales and housekeeping can show a negative balance if issues are missing. Shop sales follow the existing negative-stock switch in the selling department.

In Setup → Menu, add the stock used for one sale and any additional ingredients. Quantities have up to three decimal places. A void restores the original recipe to the original department. Stock categories group similar items by name.

GET /api/v1/departments?from=YYYY-MM-DD&to=YYYY-MM-DD returns the request catalogue, or balances, usage and requests with stock.manage. POST /api/v1/departments accepts request, approve, cancel, dispatch, create, transfer, count, waste and assign. Only request is available without stock.manage. Assign also needs menu.manage.

## Staff handbook

Open **Help** in the staff menu. The [guide](docs/guide/index.html) and demo screenshots are bundled with HMS at the staff app's relative path `help/` and available over hotel Wi-Fi without internet. It is a static page with no account data and no new API. The guide covers setup, daily work, backups and what to do during an outage.

## Checking a candidate release

After the owner approves publishing a tag, download the binaries and SHA256SUMS from that release on a separate test machine. Use one clean machine of each type (Windows 10 x64, Linux x64 and Linux ARM64). Keep the filenames as supplied and mark Linux downloads executable with `chmod +x dist/hms-linux-*`. With Python 3.9 or later, run `python deploy/check-release.py dist` in the source checkout. The test checks all three names in the checksum file, verifies the local executable, starts a temporary unpaired hotel and opens its staff app on loopback. It removes the test data on exit. Record each result on the release pull request. A checksum catches damaged downloads but cannot prove who published them.

## Hotel PC

The Windows installer adds the hotel's own name, with its initials as the picture, to the desktop for everyone on that PC. In the staff app choose **Hotel PC**, then **Refresh** to check when this PC last reached the VPS, whether it can take web bookings, backup age and disk space. Staff can also see private network addresses and configured kitchen printers. A printer address means it is configured, even if switched off. The staff endpoint `GET /api/v1/computer` is local only. Admin and front desk have `computer.view` by default.

## Opening the staff app on Wi-Fi

The PC answers multicast DNS requests for `hms.local` on private hotel networks. Try `http://hms.local:8080/` with the port chosen at installation. Allow UDP 5353 on the private LAN. Use a single hotel PC per network. On Android and networks that block multicast, scan the QR on **Hotel PC** or type the address under it. Reserve that IP on the router and restart HMS after changing the PC's network. The local `GET /api/v1/computer` response contains these links and their QR codes. Next, check on a physical Android phone, iPhone and Windows PC.

## Put staff work on a phone

On the hotel's Wi-Fi, open the staff address and choose **Menu → Add to Home Screen**. Android Chrome can create a shortcut on a plain HTTP address, where the browser cannot register a service worker. In Safari use Share → Add to Home Screen. A secure cloud address such as `https://ghms.ng/h/grandview/staff/` or localhost supports full installation in compatible browsers. Housekeepers start on their assigned rooms and kitchen staff start on their tickets. The bottom menu gives access to settings and logout.

The manifest and `staff-sw.js` live beside the staff app. The worker uses the local staff scope and allows only the dedicated PC's static shell into its cache. It leaves every cloud `/h/` request and every API response alone. The app needs its server for all data. The PC continues serving staff during an internet outage, while a cloud hotel requires internet.

## Signed releases and hotel PC updates

### Your first release

You do these once. Nobody else, and no assistant, should see the seed.

1. **Make the signing key**, on the VPS or any Linux computer:

   ```bash
   umask 077
   openssl genpkey -algorithm ed25519 -outform DER -out release-key.der
   echo "HMS_RELEASE_SEED:";   tail -c 32 release-key.der | base64
   echo "HMS_RELEASE_PUBLIC:"; openssl pkey -inform DER -in release-key.der -pubout -outform DER | tail -c 32 | base64
   ```

   Copy `release-key.der` to a USB stick you keep in a safe place, then delete
   it from the computer: `shred -u release-key.der`. If the key is lost, hotels
   can't be updated by themselves any more and need a new setup file each. If
   someone steals it, they could sign a false update: tell your developer the
   same day.
2. **Give it to GitHub:** the repository → Settings → Secrets and variables →
   Actions. Under **Secrets**, add `HMS_RELEASE_SEED`. Under **Variables**, add
   `HMS_RELEASE_PUBLIC`.
3. **Publish:** the repository → Releases → Draft a new release → Choose a tag
   → type `v1.0.0` → Create new tag → Publish release. GitHub then builds,
   signs and checks everything and adds the files, in about half an hour. Watch
   it under Actions → Release.
4. **Tell the server.** On the VPS, add two lines to `/etc/hms/env`, then
   restart with `sudo systemctl restart hms`:

   ```
   HMS_RELEASE_SOURCE=https://github.com/tonyikegod/hotel/releases/latest/download
   HMS_RELEASE_PUBLIC=(the public one from step 1)
   ```

   Within a minute, **Download for Windows** shows for hotels that have their
   own computer. From then on, paired PCs also update themselves at night.
5. **A Windows certificate (optional).** Without one, Windows warns people who
   open the file. Buy an *OV* or *EV code signing certificate* in your
   company's name, as a `.pfx` file, and add two more secrets:
   `WINDOWS_CERTIFICATE` (the file in base64) and
   `WINDOWS_CERTIFICATE_PASSWORD`. Many sellers now give the key only on a USB
   token or in their cloud: ask first whether they can give a `.pfx`, because
   the others need a change to `build-setup.ps1`.

**Inno Setup's licence.** The setup file is made with Inno Setup 6.7.1. Its
makers ask businesses that earn more than US$5,000 a year to buy a licence, by
the time the installer is given to customers; they say it isn't strictly
required (<https://jrsoftware.org/isorder.php>). WinSW, which runs the service,
is under the MIT licence; its text is installed with the program.

**Going back.** To stop offering a setup file, remove `HMS_RELEASE_SOURCE` and
the files in `/var/lib/hms/releases`, and restart. To replace a bad release,
publish a new one with a higher tag: hotels never go back to an older number.

### How it works

The owner approves each tag and holds the private signing key. The release job expects a protected GitHub Actions **secret** named `HMS_RELEASE_SEED` (base64 of a random 32-byte Ed25519 seed) and a **variable** named `HMS_RELEASE_PUBLIC` (base64 public key). Keep a protected copy of the seed offline. Never paste it into an issue, command argument or hotel setting. Restrict releases to approved tags. Publication fails if the signing material is missing or mismatched. The build number is the release workflow run number. Keep that counter increasing and never reuse it to publish different binaries.

Hotel PCs get their first signed release with `GHMS-Setup.exe`. On the VPS, set `HMS_RELEASE_SOURCE` to the HTTPS directory containing the public .signed files, and `HMS_RELEASE_PUBLIC` to the public key (the VPS builds the program from the source, which has no key in it). For a public GitHub release this can be `https://github.com/tonyikegod/hotel/releases/latest/download`. For a private repository use a public read-only release mirror. The VPS verifies and caches each platform's signed bundle for an hour. A paired PC requests `GET /edge/v1/releases/{target}?after={build}` from that VPS only and refuses redirects, wrong signatures, a different architecture or a repeated or older build.

Run the normal `hms edge` service after pairing. Once a night, at a time of its own between 02:00 and 04:59 Lagos time (shown under **Hotel PC**; set `HMS_UPDATE_TIME` in HH:MM to choose it), the PC checks once, waits until another night if offline or if any cashier shift is open and restarts for a verified release. The admin can choose **Hotel PC → Update now** (`POST /api/v1/computer/update`, permission `computer.update`) to interrupt work after a warning. Staff may need to refresh after a restart. The installed launcher stays in place and checks signatures on startup. It keeps the previous build in `data/updates` and tries the last good build if a new server cannot start and bind its port within two minutes. Protect that folder like the rest of the data directory. The VPS checks each release's signature once when it fetches it, then streams the file from disk to at most 16 hotels at a time (others wait their turn), so update night doesn't strain its memory. Rollback restores software only. Always back up hotel data and check migration compatibility before releasing.

## Pilot checks

Run `hms doctor -data DIR` on the hotel PC or `hms doctor -vps` on the VPS with the service environment. These list configuration status without printing credentials. Add `-check` explicitly for harmless calls. Only the VPS checks messaging and payment accounts. The PC reads device status and checks local printers and its VPS. SMTP checks connectivity only. Next, complete the [pilot checklist](docs/pilot-checklist.md) on real equipment and accounts, recording costs and outcomes before ticking T09.

The combined export includes outlets, menu recipes, departments, requests, the stock journal and daily room energy. Journal units are thousandths of a stock unit. Divide by 1,000 for the original quantity.

**Companies that pay later (T222).** Accounts, **Companies**: add the company, how many days it has to pay, and the most it may owe (only someone who approves journals sets that; until then nothing can be charged). On a guest's bill, **Charge to a company** moves what the guest owes, or part of it, to the company; the guest can check out, and the money isn't counted as received. When the company pays, enter it with any withholding tax it kept back and tick the bills it settles. Credit notes, disputes and debts that will never be paid are written on the same page. **Who is late** shows each company by how late it is on any day, and compares the total with the books. Statements download as CSV. The permission **Charge a guest's bill to a company** is the admin's until you give it to the front desk. Code: `internal/hotel/parties.go`, `internal/staffapi/parties.go`, `web/company.js`.

**Suppliers, orders and deliveries (T222, T223).** Accounts, **Suppliers**: a supplier's bill is a cost on its date and is paid later; it is in Expenses and Profit too. **Orders** are written, approved and received line by line; what the store holds goes into its count. A bill for more than what came needs a reason, and whoever approves it sees the difference. The same invoice number can't be entered twice. The program never pays anyone. Code: `internal/hotel/purchases.go`.

**Equipment and budget (T223).** **Equipment** lists what the hotel owns, and each month's depreciation is worked out from what you typed: cost, worth at the end, how many months. Ask your accountant for those. **Budget** keeps a plan for each month of the financial year beside the actual figures; changing it makes a new version. In **Cash shifts**, a manager notes whether a cash difference is accepted or to be paid back. When "a second person must approve every journal" is on, it covers all of these. Questions for the accountant: [docs/finance-pinnacle-decisions.md](docs/finance-pinnacle-decisions.md); what was tested: [docs/finance-pinnacle-evidence.md](docs/finance-pinnacle-evidence.md).

**Easier staff screens (T236).** *Stock* opens on what is in the store, with a search box, what is running low, and what departments are asking for; moving stock and the departments have pages of their own. *Room power* opens on the rooms; connecting a breaker, the Tuya keys and the device file are under *Set up*. *Setup* has *Backups & data* for the backups and the download of the hotel's data. On a phone every long list, report and guest bill is shown as cards.

**Reports don't hold up the desk (T237).** A long report used to open the hotel's records as if it were going to write, so a check-in or payment waited for it and could fail. Reports now only read, at most three run at once for a hotel, and sales are found by their day however many years came before. The tax report sends its bills a page at a time; its totals are always for the whole period, and the download for Excel has every bill. When something fails, staff read what to do next.

**Finding your way in Accounts (T235).** The pages are in six groups: *Overview*, *Results* (statements, departments, budget), *Owing* (companies, suppliers), *Bank and pay*, *Stock and equipment* and *The books*. *Overview* has a *To do* list with what waits for you: things to approve, companies that are late, bills to pay within three days, goods without a bill, deliveries without a cost, a month that can be closed. You only see what you may do. The search box at the top finds these pages too: try "wages" or "supplier".

**Very large books (T243).** Stock value goes on from notes of what was worked out before, so it stays quick after years without a signed count. The notes are on this computer only (`stock_marks`), go by themselves when an older cost or count changes, and can be deleted at any time. After an update the first report takes a few seconds longer on a very long history.

**Stock value (T225).** *Accounts, Stock value* shows what the store holds in money, for comparison only: the books still count goods as a cost when they are bought. Count the store, sign the count with what those goods cost, and sort your categories. A delivery on an order takes the order's price; type the cost of any other under *What deliveries cost*. An item that can't be valued is named with the reason and left out, never guessed. *Suppliers, No bill yet* lists goods that came and weren't billed on any day.

**Departments (T226).** Room nights and profit use the same database snapshot. If salary allocations disagree with a posted expense, check the payroll and its journal before relying on the report. Profit for rooms, each bar and restaurant, and services. *Share the costs* says which part of diesel, salaries or cleaning belongs where, from a month on; closed months keep the rules they had. What no rule covers stands on its own line, so the total is always the profit in the books.

**Salaries (T227).** Type a month's totals for each department, or read them from a CSV file with only these columns: department, people, gross, paye, pension, housing fund, advances, employer pension. The system doesn't work out tax or pension. One journal is written; reverse it to correct the month. When staff are paid, write a journal that takes the money from Salaries Owed, not an expense. Seeing this needs its own permission, "See and write a month's salaries by department".

**Statements of account.** Open a company or a supplier, choose the dates and download a PDF with the hotel's logo, or a CSV file.

### Check a bank statement in Accounts

**Bank statements (T200).** Accounts, **Bank**, keeps a check of the bank's
statement against the books:

- Add the bank's CSV file (day before month, naira only, up to 5,000 lines).
  The headings decide which column is which. Rows that can't be read are
  listed and nothing is guessed. The opening balance and the movements must
  make the closing balance, and each statement starts where the last ended.
- Lines with the same slip number or booking code are offered together. When
  only the amount and days agree, or several entries fit, a person chooses.
  One line can take several entries, or part of one.
- A line the books don't have is written as an ordinary journal, with its
  usual approval. **Matching never posts anything.**
- A statement is finished only when every line is matched and the balances are
  explained. It can then be undone (last one first, with a reason), never
  changed. If a matched payment is voided later, it says so.
- Money from before the first statement is taken to have reached the bank
  already. Start with a month when nothing was on its way.
- Adding and matching need the right to write journals; finishing and undoing
  need the right to approve them. The activity log keeps totals, never lines.

Tried only with made-up files, not yet with a real Nigerian bank's.

Staff with journal-writing and report access can open **Accounts → Accounts → Hotel Bank Account → Check a bank statement**. Select the statement dates first. Enter the two bank balances in naira. Choose a UTF-8 CSV with the exact header `Date,Reference,Amount` or `Date,Reference,Debit,Credit`. Use YYYY-MM-DD dates, plain amounts with up to two decimal places and no quotes or thousands separators. For money out use a negative amount or a positive debit. A reference can be blank. Use only NGN statements for the selected account. Confirm the account and currency yourself.

The file stays in this browser. The check compares against the displayed ledger snapshot. Reload the ledger after new postings. A positive difference means the bank figure is higher. Possible repeats share a day, amount and reference. All rows count. Review individual entries even if both balances agree. No import, match, payment or journal is saved. Next steps require approved formats, persistence and independent review.

### Sold-out stay recovery
When a listed hotel's rooms cannot accommodate the selected stay, or online booking is paused, its public page can offer up to three bookable nearby hotels within a strict 3.5 km straight-line radius. Alternatives preserve dates, party and room requirements, match every supported advertised facility, requested facility, and affirmative detailed hotel answer (such as in-room Wi-Fi, included breakfast or wheelchair access), and exclude unavailable, offline or unknown inventory. When the original hotel's current inventory supports it, the page also offers the closest complete earlier stay within 14 days (never before today) and the first complete later stay within 60 days. When no nearby hotel has every facility, a guest can choose to search again without them. Distances are not driving distances; prices and availability are checked again when booking. No radius widening or facility substitutions are automatic.

When either map pin is unverified, distance is described as approximate. Missing pins suppress nearby recommendations, never the original hotel's confirmed later stay. Guests can explicitly open a wider dated search without expanding the strict recommendation radius. Search links retain normalized amenity filters; redundant card markup is removed to retain the unchanged dated-results byte budget. Recovery retains only the best three candidates while scanning the catalogue.
