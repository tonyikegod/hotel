# Screen review against the modern design checklist

## T62 Part 1: known failures fixed (Mon 14 Dec 2026)

`tools/uicheck/uicheck.py` now fails on more things (see README), so it was
run on main first with the new checks: all six roles, 360 · 390 · 768 ·
1024 · 1280 · 1920 px, light and dark (768 screen views), plus the menu at
700/800/900 px tall and the "hotel PC can't be reached" check.

| Finding | Main | After Part 1 |
|---|---:|---:|
| Text contrast under 4.5:1 | 144 screens | 0 |
| Raw dates, 24-hour times, codes, kobo, "(s)" | 108 screens | 0 |
| Tap targets under 44 px | 84 screens | 0 |
| Text under 14 px | 36 screens (108 pieces) | 0 |
| Hidden behind a fixed or sticky bar | 0 | 0 |
| Empty list with no message | 0 | 0 |
| Layout shift over 0.1 | 0 | 0 |
| Menu item out of reach (700/800/900 px) | 0 | 0 |
| Shows Sign in when the hotel PC can't be reached | yes | no: "Can't reach the hotel computer" |
| **All findings** | **373** | **0** |

The 768 views cover the staff app only. The menu check and the hotel-PC
check run once per person on top of them.

**Tap counts** for the six daily jobs (360 px phone, after signing in) are
the same as on main: walk-in check-in 3, take a payment 3, check-out 3, mark
a room clean 3, waiter order 4, close a cash shift 2.

**Size:** the staff app's HTML, JS, CSS and icons grew from 463,368 to
about 472,000 bytes (+1.9%; the limit is +10%).

**Speed** (`tools/speedcheck`, cheap phone on hotel Wi-Fi, middle of 5
runs; this machine varied ±40 ms between runs, so each was run 2–3 times):
opening the app 1.46–1.65 s on main and 1.56–1.77 s here; screen switches
Home → Today 174–235 ms on main and 192–269 ms here; Rooms → a booking
297–360 ms on main and 329–391 ms here. These ranges overlap. A first
version of the menu fade used a CSS mask and an `html:has()` rule, which
made screen switches about 15% slower; both were replaced before this
measurement.

**Before and after** (main on the left):

| | |
|---|---|
| ![Activity log, phone](design/shots/t62/audit-360-light.png) | ![Activity log, computer, dark](design/shots/t62/audit-1280-dark.png) |
| ![New booking, phone](design/shots/t62/new-360-light.png) | ![New booking, phone, dark](design/shots/t62/new-360-dark.png) |
| ![Hotel PC can't be reached, phone](design/shots/t62/unreachable-390-light.png) | ![Hotel PC can't be reached, dark](design/shots/t62/unreachable-1280-dark.png) |
| ![Home](design/shots/t62/home-1280-light.png) | ![Room power schedules](design/shots/t62/power-1280-light.png) |

**Found by the new checks, not in the brief (item 10), all fixed:**
- Disabled buttons were faded to 55%: "Choose a room first", "Power on for
  cleaning" and "Send request" read at 3.4–3.6:1. Disabled buttons now keep
  full-strength grey text on a grey, dashed button (6:1 or more), clearly
  different from a button that works.
- Calendar: past days were faded the same way (day names at 2.5:1). They now
  use a grey background and grey text that stays readable.
- Bar & restaurant: menu prices were 13.3 px (the browser's own size for
  `<small>`), and the "All" filter was 43 px wide on phones.
- "1 bar & restaurant order(s) are still open" on Close the day, and "Try
  again in 15 minute(s)" when a sign-in is locked.

**Left for later phases (not counted by the check today):**
- Chart labels inside the SVG charts are 11 px (Reports, Home). Phase 5.
- The owner dashboard, admin console and public page are not in `uicheck`
  yet. Phase 7 adds them, and phase 8 the public pages.
- Telegram and email texts to owners still say "room(s)" and "payment(s)".
  Phase 7.

**Not checked on real devices:** a cheap Android phone in sunlight, an
iPhone, Windows PC browsers, a screen reader, and a real printer. The phone
checks use Chrome's 4× slower CPU on this machine.

---


Done on Mon 14 Dec 2026 (T53, before Phase 2). It covers main plus the
unmerged T53 Phase 1 (#63), because that is what staff will get next.

**How it was checked**
- The staff app: `tools/uicheck/uicheck.py`, for all six built-in roles
  (admin, frontdesk, housekeeping, pos, kitchen, store), at 360, 390, 768,
  1024, 1280 and 1920 px, in light and dark. That is 768 screen views.
- The owner dashboard (all 10 tabs) and the public hotel page, at the same
  widths and themes: 240 more views.
- The demo hotel was a real `hms cloud` with a paired `hms edge` and demo
  data.

**What the checklist means here:** one main action and the key number
biggest; consistent spacing, words and colours; clear order (title → key
numbers → list → details); feedback within 100 ms, saves that say so,
errors that say what to do; fast on a slowed phone; 44 px targets; 16 px
text, AA contrast, works at 200% zoom; status never by colour alone;
designed empty, loading and error states; keyboard use with a visible
focus.

**Scores:** 5 = as good as a top banking or booking app; 3 = works, but
staff will hesitate; 1 = confusing or showing computer words.

## What is already good

- **No errors:** no console errors on any of the 1,008 views.
- **No sideways scrolling** anywhere.
- **Speed:** on a phone with the CPU slowed 4× (Playwright, local hotel
  network), the front desk is usable about 1 second after logging in, and
  screens switch in 60–140 ms. The owner dashboard is usable in 0.5 s.
  This is a fast test machine, so it is not yet proof on a real cheap
  phone.
- **Small public pages:** the public hotel page is 7 KB and the platform
  home 5 KB (the limit is 50 KB).
- **Phase 1 fixed the basics:** every staff screen now has 16 px text, the
  new colours, a menu that fits, and a focus ring.

## The worst problems first

### 1. The Activity log speaks computer: score 1
![Activity log](design/shots/review/activity-log-1280.png)
- **Problem:** entries read "login admin", "hk assigned rooms",
  "department request item 3 request 0", "out_of_order". Details show
  2026-12-13 and "cash 45000" (no ₦, no commas). 200 rows on one page.
- **Fix:** plain sentences per action ("Amaka took ₦45,000 cash for
  diesel") need the action names from T58. Until then, the screen will
  format dates, money and codes it can recognise and page the list
  (Phase 6).

### 2. The owner dashboard on a phone: score 2
![Owner overview](design/shots/review/owner-overview-360.png)
- **Problems:**
  - the 10 tab buttons wrap into 4 rows;
  - the two status pills squeeze into bubbles;
  - folded setup boxes sit above the money figures;
  - "Log out" is a 47×21 px link;
  - it stays dark even when the phone is set to light;
  - shift and activity times are in 24-hour form ("19:51").
- **Fix (Phase 7):** the same frame as the staff app (bottom bar of
  Overview, Bookings, Money, Rooms, Menu); key numbers first; setup items
  in a checklist card; theme follows the device; shared date and time
  helpers.

### 3. Long lists are not split into pages: score 2 on every list screen
- **Where:** Activity log, Bookings, Guests, Guest register, Stock,
  Invoices, Expenses, and the owner's Bookings and Staff activity.
- **Problem:** they show everything at once. The owner asked for paging on
  every list.
- **Fix:** the shared pager from Phase 1 (`paged()`, `pageInfo()`) on
  every list, phase by phase: 25 rows on a computer, 20 on a phone. Server
  paging is follow-up T59.

### 4. Small tap targets: 155 of 768 staff views have controls under 44 px
- **Worst screens:** Repairs, Kitchen, Rooms, Housekeeping, Bar & restaurant,
  Cash shift, then New booking, Calendar, Guest register, Stock, Hotel PC
  and Today's guests.
- **Most common:** folded sections ("▸ More") 24 px tall, small table
  buttons, calendar booking bars, the "Refresh" buttons.
- **Fix:** in each screen's phase, use full-height fold headers (44 px),
  table actions as `.btn.sm` (40 px) inside 44 px rows, and calendar bars
  28 px with a 44 px tap area.

### 5. The calendar on a phone: score 2
![Calendar on a phone](design/shots/review/calendar-360.png)
- **Problems:**
  - guest names cut to "Chin…";
  - day labels 10–12 px;
  - the date box shows 12/12/2026 (the browser's US order);
  - the legend sits above the grid and takes a third of the screen;
  - four controls share the first row.
- **Fix (Phase 2):** a phone shows a list by day ("Sun 13 Dec: 6 free,
  arriving: Ada Obi room 101 …"); a computer keeps the grid with bigger
  bars and names; the week buttons and a "Sun 13 Dec ▾" button replace the
  raw date box.

### 6. Today's guests on a phone: score 2
![Today on a phone](design/shots/review/today-360.png)
- **Problem:** seven number cards stacked one per row fill the first two
  screens, so the arrivals and departures lists (the actual work) start
  below the fold. There is no page title or main action.
- **Fix (Phase 2):** three small numbers in one row (arriving, leaving, in
  house); then "Arriving today" and "Leaving today" lists, each row with
  its one action (Check in / Check out); money totals move to Home and
  Reports.

### 7. New booking is one long form: score 2
![New booking](design/shots/review/booking-new-1280.png)
- **Problem:** 22 fields at once, with registration fields that most
  walk-ins fill later. The price shows "₦0 for 1 night(s)" until a room is
  picked. The main button looks disabled, with no reason given.
- **Fix (Phase 2):**
  - the order becomes dates and room → guest → payment;
  - registration fields fold under "Add ID and address now (optional)";
  - the price is shown on each room choice;
  - the button says what is missing ("Choose a room");
  - the same number of taps or fewer.

### 8. 24-hour times and US dates are still shown
- **Where:**
  - Room power: "lights from 18:00 to 06:00";
  - owner cash shifts and activity: "19:51";
  - public page: "Check-in from 14:00";
  - native date boxes show 12/13/2026 on US-English phones.
- **Fix:**
  - staff screens use `fmtTime` (Phases 2 and 6);
  - the owner dashboard gets the shared helpers (Phase 7);
  - public page wording only with the owner's OK (Phase 8).

### 9. Repairs: score 2
![Repairs on a phone](design/shots/review/repairs-360.png)
- **Problem:** the menu says "Repairs" but the page says "Maintenance". The
  report form fills the first screen, so the list of things to fix is
  below it. "Refresh" is a secondary button that looks like the main one.
- **Fix (Phase 3):** title "Repairs"; the list first, with "Report a
  fault" as the one main button (opens a sheet); it updates by itself.

### 10. The public hotel page: score 3
![Public page](design/shots/review/public-hotel-360.png)
- **Problem:** "Book this room" is a fold 25 px tall rather than a button,
  the times are 24-hour, the date boxes are in browser format, and there is
  no photo-led top.
- **Fix:** Phase 8 and T54 part I. Nothing guests see changes without the
  owner's OK; mock-ups come first.

### Also seen

- **Stock (2):**
  ![Stock](design/shots/review/stock-1280.png)
  - it is one long page: departments, items, moves and counts all at once.
  - **Fix (Phase 4):** tabs for Requests · Items · Deliveries · Counts.
- **Room power (2):**
  ![Room power](design/shots/review/power-360.png)
  - dense forms, 24-hour times, technical words ("DPS", "local key"
    labels).
  - **Fix (Phase 6):** a card per room with the switch; schedules in plain
    words; device setup folded.
- **Kitchen (3):**
  ![Kitchen](design/shots/review/kitchen-360.png)
  - the tickets are clear, but the Start/Ready buttons are small and "late"
    is shown by colour only.
  - **Fix (Phase 4):** big full-width buttons and a "Late: 22 min" badge.
- **Names that don't match:** "Repairs" vs "Maintenance", "Today's guests"
  vs no title, and "Bar & restaurant" vs "POS" in some messages.
  - **Fix:** `docs/ui-words.md` in every phase.
- **No designed loading or empty states on most lists.** A blank card
  shows while data loads.
  - **Fix:** a shared skeleton and an empty state with a next action in
    each phase (T54 part C after).

## Score for every screen

| Screen | Who | Score | Main fix | Phase |
|---|---|---:|---|---|
| Login | everyone | 4 | – | – |
| Home | admin, front desk | 4 | loading skeleton; recent items (T54 B) | 1 ✓ |
| Today's guests | front desk | 2 | lists first, one action per row | 2 |
| New booking | front desk | 2 | three steps, prices on room choices, optional registration folded | 2 |
| Bookings | front desk | 2 | cards on phones, search as you type, paging | 2 |
| Booking and bill | front desk | 2 | one main action by state, bill totals first, payment form near the top | 2 |
| Change a stay | front desk | 3 | plain summary of the price change | 2 |
| Calendar | front desk | 2 | day list on phones, bigger grid on computers | 2 |
| Groups | front desk | 2 | card list, paging, clear group total | 2 |
| Guests | front desk | 3 | cards on phones, paging | 2 |
| Guest register | front desk | 3 | paging, clear "print for police" action | 2 |
| Rooms | front desk, housekeeping | 3 | 44 px tiles with word + icon status | 3 |
| Housekeeping / My rooms | housekeeping | 2 | one big button per room ("Start", "Done") | 3 |
| Repairs | everyone | 2 | list first, report in a sheet | 3 |
| Parking | front desk | 3 | cards, times via helpers | 3 |
| Bar & restaurant | waiter, admin | 3 | the waiter's last outlet remembered, tables first | 4 |
| Kitchen | cook | 3 | big buttons, "Late" in words | 4 |
| Stock | store | 2 | tabs, paging | 4 |
| Cash shift | everyone with a shift | 3 | 44 px buttons, clear "expected cash" | 5 |
| Invoices | front desk | 3 | paging, cards on phones | 5 |
| Expenses | front desk, admin | 3 | paging | 5 |
| Close the day | admin | 3 | checklist with what is left | 5 |
| Reports | admin | 2 | key numbers first; charts with a title that says the finding | 5 |
| Activity log | admin | 1 | plain sentences, paging, formatted values | 6 |
| Setup | admin | 2 | simple cards, advanced folded | 6 |
| Room power | admin, front desk | 2 | card per room, plain schedules | 6 |
| Hotel PC | admin | 3 | plain status, 44 px buttons | 6 |
| Owner: Overview | owner | 2 | key numbers first, phone frame | 7 |
| Owner: Bookings | owner | 2 | cards on phones, paging | 7 |
| Owner: Rooms | owner | 3 | same tiles as staff | 7 |
| Owner: Online payments | owner | 3 | paging, method icons | 7 |
| Owner: Staff activity | owner | 1 | same fixes as the Activity log | 7 |
| Owner: Cash shifts | owner | 2 | 12-hour times, shortages highlighted in words | 7 |
| Owner: Booking page | owner | 2 | preview next to the form | 7 |
| Owner: Alerts | owner | 3 | – | 7 |
| Owner: Subscription | owner | 3 | – | 7 |
| Owner: Settings | owner | 2 | grouped cards | 7 |
| Public hotel page | guests | 3 | owner's OK first (see 10) | 8 |
| Platform home | hotels signing up | 3 | owner's OK first | 8 |

The platform admin console is being rebuilt in #64 by another agent and is
not scored here.
