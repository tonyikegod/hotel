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
| Guest | `https://<slug>.yourdomain.com` | Availability, book and pay now (Paystack) or pay at hotel |
| Front desk | Hotel server, `http://<hotel-pc>:8080` (cloud-only: `/h/<slug>/staff/`) | Today board, arrivals and departures, new bookings, bills (charges, payments, voids), check-in and check-out, room board |
| Housekeeping | Same staff app, on a phone | Room board only: mark rooms clean, dirty, inspected or out of order |
| Bar / restaurant cashier (`pos`) | Same staff app, on a tablet | Tap-to-order menu, open tables, pay cash/POS/transfer or charge to a guest's room, kitchen screen |
| Kitchen | Same staff app, on a screen in the kitchen | Tickets that refresh every 5 seconds: start → ready → served |
| Storekeeper (`store`) | Same staff app | Stock: receive deliveries, issue to departments, record counts, see what's low |
| Admin | Same staff app | Everything, plus setup (rooms, menu, staff, seasons, taxes), room power, reports, activity log, online booking switch |
| Platform admin (you) | `https://yourdomain.com/admin/` | Every hotel: online or offline, rooms, bookings and Paystack status; platform totals; suspend online booking, reset an owner's password, new pairing code, a hotel's activity log |
| Owner | `https://yourdomain.com/owner/` | Today and monthly figures, bookings, live room board, bar sales, staff activity, online payments and refunds, Paystack and Telegram setup, connecting a hotel computer |

**Staff roles**

- Roles are re-checked on every request, so disabling someone takes effect at once.
- Only admins can give discounts or refunds, void bill lines or whole bar orders, or check out a guest who still owes money.
- Bar staff can remove an item from an open order. Every such void goes to the activity log, which is copied to the owner's dashboard.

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
deploy/windows/          WinSW service config + install.ps1 for the hotel PC
deploy/linux/            systemd unit and Caddyfile for the VPS
```

Money is stored as integer kobo. A bill's balance is worked out as:

```
balance = room charge + charges − discounts − payments + refunds
```

Bill lines are never deleted, only voided with a reason.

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

## Online payment (Paystack)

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
guests, bookings, completed payments, bill extras and discounts, stock (as
opening balances), the bar and restaurant menu, and staff with their roles.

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
  settled. Online guests pay the total including taxes.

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

## Room power (Tuya breakers and plugs)

The hotel server switches Tuya devices over the hotel network, so it works
with no internet. Protocols 3.5 and 3.3 are supported. The protocol code is
checked against the open-source tinytuya library in
`internal/tuya/tuya_test.go`.

**Setup**

1. Run `python -m tinytuya wizard` once to get `devices.json`, with each
   device's ID, local key and IP.
2. Import that file under Power. Devices whose names contain a room number
   are linked to that room.
3. Give each device a fixed IP address in the router.

**What happens**

- **Check-in and check-out:** power goes on at check-in and off 2 minutes after check-out.
- **Empty rooms:** every 10 minutes, power found on in a room nobody is checked into goes into the activity log, so the owner sees it.
- **Manual control:** staff can switch any device on or off, or check it, from the Power page.

**Keys stay at the hotel.** Device local keys never leave the hotel PC: they
are not copied to the VPS. After restoring a replaced PC, import
`devices.json` again.

## Telegram alerts for owners

1. **Create the bot.** Make one bot for the whole platform with @BotFather.
2. **Configure the VPS.** Set `HMS_TELEGRAM_TOKEN` to the bot's token and
   `HMS_TELEGRAM_BOT` to its `@username`.
3. **Owner setup.** In the owner dashboard under Settings → Telegram alerts,
   the owner:
   - presses **Start** on the bot,
   - pastes their chat ID (they can get it from @userinfobot),
   - presses **Send test message**.

Owners then get:

- each online booking (paid or pay-at-hotel),
- any refund needed,
- "hotel system OFFLINE" after 10 minutes without contact, and "back ONLINE" when it returns,
- a morning summary at 08:00 Lagos time: yesterday's occupancy, room revenue,
  bar sales and money received, today's arrivals and departures, low stock,
  and waiting refunds.

## Set up a hotel PC (Windows)

Put these in `C:\HMS`:

- `hms.exe`
- `hms-service.exe` (WinSW-x64.exe from the WinSW releases, renamed)
- `deploy/windows/hms-service.xml`
- `deploy/windows/install.ps1`

Then, in PowerShell as Administrator:

```powershell
cd C:\HMS
.\install.ps1 -CloudUrl https://hms.example.com -PairCode ABCD-EFGH
```

The script:

1. Pairs the PC and prints the first admin password.
2. Opens port 8080 on the private network.
3. Stops the PC from sleeping.
4. Installs a service that starts with Windows and restarts if it crashes.

Staff then open `http://<pc-ip>:8080` from any device on the hotel Wi-Fi. Give
the PC a fixed IP address in the router.

### Replacing a dead or stolen hotel PC

1. In the owner dashboard, open Settings → Hotel computer and get a new code.
2. On the new PC, run `.\install.ps1 -CloudUrl … -PairCode NEW-CODE -Restore`.

What happens:

- **Data comes back.** The new PC is filled from the VPS copy: rooms, bookings, bills, bar orders, stock and the activity log.
- **Sync carries on.** It continues the change log from where the VPS copy ended, so syncing simply resumes.
- **The old PC is locked out.** Its token is revoked, so it can never sell rooms again.
- **Staff logins start fresh.** Staff accounts are kept only on the hotel PC, so recreate them after the first admin login.

## Deploy on the VPS

Caddy in front gives every hotel `https://<slug>.hms.example.com`. A wildcard
certificate needs the DNS challenge, so build Caddy with your DNS provider's
plugin (for example `xcaddy build --with github.com/caddy-dns/cloudflare`).

See `deploy/linux/Caddyfile`:

```
hms.example.com, *.hms.example.com {
	tls {
		dns cloudflare {env.CF_API_TOKEN}
	}
	reverse_proxy 127.0.0.1:8080
}
```

DNS: an `A` record for `hms.example.com` and one for `*.hms.example.com`, both pointing at the VPS.

The systemd unit is `deploy/linux/hms.service`. Its secrets go in
`/etc/hms/env`. The main ones are `HMS_SECRET`, `HMS_PAYSTACK_SECRET`,
`HMS_PAYSTACK_WEBHOOK_SECRET`, `HMS_TELEGRAM_TOKEN` and `HMS_TELEGRAM_BOT`.
For guest messages, also set the `HMS_TERMII_*` and `HMS_SMTP_*` variables.
For off-site backups, set the `HMS_BACKUP_S3_*` variables (see [Backups](#backups)).

### Platform admin console

`/admin/` is your own view of every hotel. Its accounts are separate from
hotel owners. Create one on the VPS (it asks for the password, at least 10
characters; or set `HMS_ADMIN_PASSWORD`):

```bash
sudo -u hms hms cloud -data /var/lib/hms -create-admin you@yourcompany.com
```

Run the same command again to change that admin's password.

- **Hotels:** name, address, owner, online or offline (and since when), rooms,
  bookings made this month, Paystack status and whether online booking is
  open. You can search and filter (offline 24 hours or more, suspended,
  with or without a hotel PC). The list shows 50 hotels a page.
- **Totals:** hotels, bookings and online payments this month, hotel PCs
  offline for 24 hours or more, suspended hotels, and payments needing a
  refund. Room and booking counts are read from each hotel's file and
  reused for 2 minutes; press **Refresh figures** for new ones.
- **Suspend online booking:** the hotel's booking page says booking is not
  available, and new online bookings are refused. A guest who had already
  started paying is still confirmed. Nothing else stops: the hotel PC, its
  staff app, syncing and the owner dashboard all keep working, and the owner
  sees that the platform suspended booking. A reason is required; only admins
  see it.
- **Reset owner password:** gives the owner a new random password, shown to
  you once to read out by phone. The old password stops working at once, but
  an owner already logged in stays logged in for up to 12 hours.
- **New pairing code:** for a new or replacement hotel PC, valid 24 hours.
- **Activity:** a hotel's own activity log, and every admin action (logins,
  suspensions, resets, codes, and each time a hotel's log is opened) in
  `admin_audit`. Passwords and codes are never written there.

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

- **Where files go:** `<prefix>/YYYY-MM-DD/control.db` and `<prefix>/YYYY-MM-DD/tenants/<id>.db`.
- **Failures:** if an upload fails, the local backup is still kept, and the error goes to the log.
- **Old copies:** HMS does not delete anything in the bucket. Set a lifecycle rule on the bucket, for example "delete after 35 days".
- **Security:** keep the bucket private and switch on its encryption. Only `https` endpoints are accepted.

Hotel PCs never upload anywhere. Their off-site copy is the VPS copy, and a USB drive.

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
permissions don't apply, so keep `C:\HMS` and any USB drive away from guests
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
POST /auth/login                    {username, password} -> {token, staff}
GET  /me  /status                   AFH
GET  /today                         AF   arrivals, departures, in-house, payments today
GET  /board                         AFH  every room: occupied/vacant/due out/arriving + cleaning state
POST /rooms/{id}/housekeeping       AFH  {status: clean|dirty|inspected|out_of_order, note}
GET  /room-types  /rooms            AFH      POST: A
GET  /availability  /free-rooms     AF   ?check_in=&check_out=
GET  /bookings?from=&to=&status=    AF       GET /bookings/search?q=
POST /bookings                      AF   {room_id, check_in, check_out, guest, rate_kobo?, check_in_now?, deposit_kobo?, deposit_method?}
GET  /bookings/{ref}                AF   booking + bill lines + totals
POST /bookings/{ref}/folio          AF   {kind: charge|payment|discount*|refund*, amount_kobo, method, description, reference}  *A
POST /bookings/{ref}/folio/{id}/void A   {reason}
POST /bookings/{ref}/check-in | check-out {force*} | cancel {reason} | no-show     AF (*A)
GET  /reports/summary?from=&to=     A    occupancy, revenue, ADR, RevPAR, daily, money received by method
GET  /audit                         A
GET  /staff   POST /staff   POST /staff/{id}       A
POST /settings/online-booking       A    {enabled}
GET  /backup   POST /backup {folder} A   hotel PC only: last backup, "Back up now" (folder empty = nightly folder)

Bar, kitchen and stock (roles: S = admin, frontdesk, pos · K = S + kitchen · T = admin, store)
GET  /outlets  /menu?outlet_id=     all     POST: A
GET  /in-house                      S    checked-in guests, for charge to room
GET  /orders/open  /orders/closed?date=     S
POST /orders                        S    {outlet_id, label}
POST /orders/{ref}/items            S    {menu_item_id, qty, note}
POST /orders/{ref}/lines/{id}/void  S    (logged)
POST /orders/{ref}/pay              S    {method: cash|pos|transfer|other}
POST /orders/{ref}/charge           S    {booking_ref}
POST /orders/{ref}/void             A
GET  /kitchen   POST /kitchen/lines/{id} {status: preparing|ready|served}     K
GET  /stock   POST /stock   POST /stock/{id}/move {kind: receive|issue|count, qty, note}   GET /stock/{id}/moves   T

Prices and power
GET  /quote?room_type_id=&check_in=&check_out=   AF   nightly prices, taxes, total
GET  /seasons  /taxes                              POST: A   {…, effective_from}
GET  /power                          AF   devices (keys never returned)
POST /power   POST /power/import (devices.json body)   A
POST /power/{id}/switch {on}   POST /power/{id}/check  AF
```

**Owner, `/owner/api`** (`Authorization: Bearer <token>`):

```
POST /login
GET  /status  /today  /board  /report  /bookings  /payments  /audit
POST /settings      {booking_enabled?, pay_online?, paystack_subaccount?, telegram_chat_id?, notify_guests?}
POST /telegram-test
POST /pairing-code
```

**Public, per hotel:**

```
GET  /
POST /book          pay=online|hotel
GET  /pay/return
GET  /api/availability
POST /api/book
```

**Platform admin, at `/admin/api`** (admin token from `POST /admin/api/login`): `GET /me`, `GET /totals`,
`GET /hotels?q=&filter=all|offline|suspended|edge|cloud&page=&fresh=1`, `GET /hotels/{id}/audit`,
`POST /hotels/{id}/suspend {suspended, reason}`, `POST /hotels/{id}/reset-owner`, `POST /hotels/{id}/pairing-code`, `GET /audit`.

**Platform:** `POST /paystack/webhook`, plus the `/edge/v1/*` endpoints for hotel servers (`/edge/v1/snapshot` is used for restores).

## Done and tested

Run `go test ./...`. Highlights:

- **No double booking:** 50 simultaneous guests try to book 3 rooms, and exactly 3 succeed.
- **Late payments:** a payment that arrives after its hold expired, and one that arrives after the booking was cancelled, are both handled.
- **Bills:** deposits, charges, voided lines, duplicate transfer references, and check-out being blocked while money is owed.
- **Housekeeping:** check-out marks the room dirty, and out-of-order rooms are never sold.
- **Online and offline:** a full online → offline → online booking cycle over real HTTP.
- **Paystack:** pay now through a fake Paystack, including a payment that arrives while the hotel is offline and is delivered when it reconnects. A forged webhook is rejected.
- **Cloud-only hotels:** their staff app works, and a staff token cannot be used at another hotel.
- **Bar and kitchen:** a bar order goes through the kitchen screen, is paid in cash or charged to a room, and stock moves with every sale, void and count.
- **Telegram:** the test message, booking alert, a single morning summary, and the offline and back-online alerts (against a fake Telegram).
- **Replacing a PC:** a dead hotel PC is replaced from the VPS copy and syncing carries on. Restoring into a folder that already has data is refused.
- **Backups:** a backup restored into a new folder matches the original row for row, including a hotel whose database was not open. Old backups are pruned to 7 daily + 4 weekly, folders that are not backups are never touched, a restore into a folder with data is refused, and a PC restored from a backup older than the VPS copy stops uploading.
- **Admin console:** admin login, and owner, staff and admin tokens each refused on the others' APIs. The hotel list and totals (online, never connected, rooms, bookings, Paystack), search and filters. Suspending: the page stops offering booking and new bookings are refused, a guest already paying is still confirmed, the owner cannot switch it back on, and the hotel PC keeps working and syncing. Resetting an owner's password, a pairing code that connects a new PC, the audit log (with no passwords or codes in it), and "last seen" surviving a VPS restart.
- **Import:** an old-system dump with messy data is imported. The bills balance, staff roles map correctly, a dry run writes nothing, and a second import is refused.
- **Prices and taxes:** weekend rates, seasons (including one specific to a room type) and taxes are applied. A tax never changes earlier stays, and stopping one keeps it on the bills it already applied to.
- **Guest messages:** SMS and email confirmations are sent (against a fake Termii and a fake SMTP server), Nigerian numbers are normalised, and owners can switch messages off.
- **Room power:** power goes on at check-in and off at check-out, power on in an empty room is flagged, manual switching works, and keys never appear in the change log.
- **Tuya protocol:** the Go client works against a fake device built on tinytuya's own framing, and the real tinytuya client works against that same fake. Run `HMS_TINYTUYA_PATH=<dir with tinytuya> go test ./internal/tuya/`.

## Next

1. **Tuya protocol 3.4.**
2. **Power reports.** Energy use per room, where devices report it.
3. **A tax report.** VAT collected per period, for remittance.
4. **WhatsApp confirmations.** These need approved templates.
5. **Finer permissions.** For example, a supervisor role.
6. **Maintenance.** Change-log compaction, `hms.local` discovery, and auto-update.
