# Owner decisions

These are product choices the owner asked us to make on their behalf
(December 2026). Each one says what was decided, why, and how a hotel can
change it. If you change one of these, update this file and the README.

## 1. Daily and weekly owner emails are on by default

**Decided:** a new hotel gets the daily report email and the Monday digest
without doing anything. The owner can switch either off, or change the time,
under **Alerts → Email reports** in the owner dashboard.

**Why:** most owners never open settings. An email they didn't ask for costs
one click to stop; a report they never knew existed is worth nothing. The
emails have no outside links or images, and an unpaid subscription gets none.

**Code:** no change; this is how T30 shipped (`internal/cloud/reports.go`,
`owner_reports.go`).

## 2. Profit is "earned minus expenses", with money received beside it

**Decided:** Reports → Profit keeps counting what the hotel *earned* in the
period (room nights stayed, bar and restaurant sales, other charges, less
discounts, before taxes) minus the expenses dated in the period. **Money
received** is shown next to it, not used for profit.

**Why:** a guest who stays on 30 December and pays on 2 January earned the
hotel money in December. Counting it in January would make December look
like a loss and January look too good. Owners who think in cash still see
the cash figure on the same page.

**Code:** no change (`internal/hotel/expenses.go`, `Profit`).

## 3. The automatic day close marks unpaid guests who didn't arrive as no-shows

**Decided:** when the day closes by itself (Setup → Close the day →
Automatic close), guests who were due, never checked in **and paid nothing**
become no-shows, so their rooms are free to sell. Guests who paid anything,
a deposit or the full amount, stay "not arrived": they are listed for the
desk, who decides. A desk closing the day by hand still ticks no-shows
themselves, as before.

**Why:** a guest who hasn't paid and hasn't come is almost never coming, and
a room held for them is a room the hotel can't sell tonight. A guest who
paid has money at stake (a refund, a late arrival, a change of date), so a
person should decide.

**Change it:** untick "Mark guests who didn't arrive and paid nothing as
no-shows" under Automatic close. It is on by default.

**Code:** `day_close_no_show_unpaid` (a local setting, not copied to the
VPS), `CloseDayRequest.NoShowUnpaid` in `internal/hotel/dayclose.go`.
Tests: `TestAutomaticDayClose`, `TestAutoCloseNoShowsCanBeSwitchedOff`.

## 4. Bill lines from a closed day can't be voided

**Decided:** once a day is closed, no line dated that day can be voided
(charges, payments, discounts or refunds). The bill shows "Day closed"
instead of the Void button. To correct a mistake, add a line today: a
discount for a wrong charge, a refund for a wrong payment, and so on.

**Why:** a closed day's figures were printed, signed by the night auditor and
sent to the owner. A void that quietly changes them would make the signed
report wrong and hide what happened. A correction dated today is visible in
today's figures and in the activity log.

**Code:** `VoidFolioLine` in `internal/hotel/folio.go` answers `day_closed`
(HTTP 409); `FolioLine.Locked` tells the app. Test: `TestNoVoidsOnClosedDays`.

## 5. A tax can be "already included in bar and restaurant prices"

**Decided:** each tax charged on "room + extras" has a tick box, **Already
included in bar and restaurant prices** (Setup → Seasons & taxes). It is off
by default. When it is on:

- bar and restaurant items charged to a room don't have that tax added again
  on the bill (the bill marks that tax line "not on bar items");
- Reports → Tax shows how much of that tax is inside the bar and restaurant
  sales of the period. For example, VAT at 7.5% inside ₦10,750 of drinks is
  ₦750 (10,750 × 7.5 ÷ 107.5). With two such taxes, each gets its share;
- Reports → Profit leaves that tax out of the bar sales earned, because it
  belongs to the government.

**Why:** in Nigeria bar and restaurant menus are normally priced with VAT
in. Adding VAT again when a drink goes on a room bill charges the guest
twice, and leaving it out of the tax report under-declares it.

**Prices never change after the fact (rule 8).** Once any guest has arrived
while a tax was in force (today included), changing its rate, what it is
charged on, or this tick box starts a new version of the tax from the
chosen date, tomorrow at the earliest. Those guests keep the old version,
even one who arrived and left today. A tax nobody has stayed under yet, for
example a typo fixed the same morning, is corrected in place. The same
holds for adding, stopping or restarting a tax: if a guest has already
arrived on a day the change would cover, it starts tomorrow. (Before this
change, a tax added or stopped "from today" changed the bills of guests who
had arrived that day, and restarting a stopped tax added it to guests who
arrived while it was off.) A bar sale
charged to a room follows the version of that guest's stay; a sale paid on
the spot follows the version in force that day. The old version is kept and
can't be edited.

**Code:** `taxes.in_bar_prices` (migration `0020`, copied to the VPS),
`computeTaxes` and `SaveTax` in `internal/hotel/rates.go`, `barTaxes` in
`internal/hotel/reportdetail.go`. Tests: `TestTaxIncludedInBarPrices`,
`TestChangingTaxRateKeepsEarlierStays`.

## 6. Booking-page photos are in the nightly VPS backup

**Decided:** every night, after the databases, the VPS copies booking-page
photos into `<backups>/media/`. Only photos not copied yet are copied, so
after the first night it takes seconds. A photo the owner deletes is moved
to `<backups>/media-trash/<day>/` and kept for 30 days. With off-site
storage set up, new photos are also uploaded once each to
`<prefix>/media/`. A VPS restore copies the photos back, including ones
deleted in the last 30 days, so an older backup still finds its photos; the
VPS removes unused ones an hour after it starts.

**Why:** a hotel that loses its photos loses its booking page until the
owner finds and uploads them again. A photo never changes once uploaded, so
copying only new ones costs almost nothing, unlike copying up to 20 MB per
hotel every night.

**Code:** `SyncMedia`, `restoreMedia` in `internal/backup/media.go`,
`Job.MediaDir`, `S3.UploadNew`. Tests: `TestNightlyPhotoBackup`,
`TestJobBacksUpPhotos`, `TestUploadNewPhotosOnce`, and
`TestVPSNightlyBackupIncludesClosedHotels` end to end.

## 7. Public platform scripts (13 December 2026)

The owner approved a rule 12 exception for same-origin scripts on ghms.ng platform pages. Hotel booking and payment pages remain script-free. The root worker leaves staff and sensitive routes alone.

## 8. Verified registration

Only final confirmation after Termii SMS verification and a required location creates a hotel. Email is optional. Keep unfinished applications separate from tenants and trials.

## 9. Directory

Use embedded Leaflet 1.9.4 with attributed OpenStreetMap tiles. List completed hotels automatically once pinned, priced, equipped with rooms and photographed. Exclude suspensions. Keep offline hotels visible with booking paused.

## 10. Featured hotels

Label placements. Allow admin grants and platform Paystack purchases for 7 or 30 days at admin prices, limited per state. No automatic refunds.

## 11. WhatsApp confirmations (13 December 2026)

Use Termii on the SMS account. Each message costs money, so each hotel must opt in. Fall back to SMS when WhatsApp fails.

## 12. Travel sites

Use iCal calendar links for Booking.com, Airbnb and Expedia. There is no paid channel manager. Delayed calendar updates can still lead to double sales.

## 13. Hotel PC helper

Use a desktop shortcut and a status page. This keeps the installer simple and avoids another dependency or tray icon.

## 14. Optional Tuya setup

An administrator can use a Tuya developer login during setup on the hotel PC only. Keep it off the VPS, let the administrator delete it after setup and keep daily switching local.

## 15. Near me is in order of distance (16 December 2026)

The owner's landing page brief asks for nearby hotels sorted by distance, with featured hotels clearly labelled. So around a guest's own position a featured hotel keeps its label but not a place at the top. City, state and name searches still list up to three featured hotels first.

## 16. Bank transfers to the hotel (16 December 2026)

The owner asked for hotels to be able to take payment into their own account without Paystack, with proof sent on WhatsApp and an SMS once the hotel has the money. Only the hotel confirms a transfer; the guest's word and picture never do. Chosen while building, and easy to change: 2 hours to pay at first, 24 hours more for the hotel to check a reported transfer, part payments allowed, and desk receipts by SMS off at first.

## 17. Our own map of Nigeria (16 December 2026)

The owner asked for a map without outside API calls, saw the size (1.3 GB on a disk with 55 GB free) and approved adding one browser library, protomaps-leaflet 5.1.0 (BSD). It is an embedded file served from our own address; the Go side reads the map file with the standard library. Saving squares from OpenStreetMap's own server as people look at them was turned down because its rules forbid building up a stored copy. The map tool on the VPS (go-pmtiles) is a pinned version with a fixed checksum, and the monthly download runs as the hms user, not root.

## 18. The hotel guide is kept apart from bookings (17 December 2026)

The owner asked for a nationwide directory of hotels that haven't joined, which must never be bookable. They live in a database of their own (`guide.db`) instead of as half-made hotels in `control.db`, so no page or address can take a booking or a payment for one. Everything imported is private until a person approves it, and each part has its own switch, off at first.

## 19. The first year is free (18 December 2026)

Owner's decision. New hotels get 365 days instead of 30. Hotels already on a
free trial keep the date they were given until the owner decides otherwise:
giving more time can be done later, taking it back can't.

## 20. How the accounts are worked out (23 December 2026)

The owner asked for detailed accounts that export to QuickBooks. Chosen while building, to be confirmed with an accountant:

- **Earned, not received,** as in decision 2: a night is income on its day; what a guest pays ahead or still owes sits in one account, Guest Accounts.
- **Tax by day.** Each day gets the tax on the bill so far less the tax already counted, so the days add up to the bill's own tax.
- **Kept from cancelled bookings and no-shows** is income on the arrival day, as in the tax report. Reports → Profit leaves it out, so the accounts can show more income by that amount.
- **Stock is a cost when bought** (recorded as an expense). Counting stock used as well would count it twice.
- **Exports are final.** A changed bill is sent as a correction dated the day it is exported, never by sending the day again.
- **No guests' names** in the QuickBooks files: only the booking code and room.
