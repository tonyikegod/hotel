# Screen design: review, plan and direction (T53)

This is the plan for redesigning the staff app, then the owner dashboard,
then a light polish of the public and allhotel.ng pages, so the three look
like one product and anyone on the staff can do their daily work in a few
taps without training.

**Status: approved by the owner on Sun 13 Dec (see "Decisions" below).**
Phase 0 changed no app code. "Merge lanes 1–4 (T21–T46) with fixes" (#62) is
now on main, with the same screens that were reviewed, so the code phases
start from main.

## Decisions

The owner answered the questions in section 13:

1. **Colours: yes.** The staff app moves to the allhotel.ng green, lime and
   warm paper.
2. **Light or dark: follow the device** the first time (light on most
   phones and PCs). The light/dark switch stays, and a person's own choice is
   remembered as today.
3. **Home tiles: as listed** in section 5.
4. **New data:** the two follow-ups in section 12 are opened as separate
   tasks (T57 and T58), not built inside this redesign.
5. **Page every list, on every screen** (the owner's addition). See "Lists
   and paging" in section 7. Server-side paging is a third follow-up (T59).
6. **Carry on alongside #64** (Mon 14 Dec). The other agent's platform
   admin console doesn't touch the staff app or the owner dashboard.
7. **Hotel brand:** every hotel's logo shows on its staff app, receipts and
   public page. A hotel's own accent colour comes on paid plans only, and
   it is checked so text stays readable. This is built in T54, not T53.
8. **Languages:** English only for now. Every word stays in
   `docs/ui-words.md`, so Pidgin, Yoruba, Hausa or Igbo can be added later
   once translators check them.
9. **Sounds:** a short sound for new kitchen tickets and new online
   bookings at the desk, on by default, with an on/off switch on each
   screen. Built in Phase 4 (kitchen) and Phase 2 (desk) if the existing
   answers show a new online booking; otherwise in T54 part D.

**Who does what between phases** (to keep each PR to one area):
- Phase 2: Today, New booking, Bookings, the booking page and bill, Change
  a stay, Calendar, Groups, Guests and Guest register.
- Rooms and Parking move to Phase 3, with housekeeping.
- Invoices move to Phase 5, with the rest of the money screens.

Contents:
1. How this review was done
2. What is wrong today, across the whole app
3. Every screen: who uses it, the main job, what is confusing
4. New navigation
5. Home: "What do you want to do?"
6. Guided steps for the common jobs
7. Design direction: colours, type, spacing, components
8. Words staff see
9. The three mocked screens
10. How each phase is checked
11. Phases
12. Follow-ups that need new data (not done here)
13. Questions for the owner

---

## 1. How this review was done

- I reviewed the staff app as it is on `integration/hotel-pilot`. That branch
  combines the four lanes and is the closest thing to what "Merge lanes 1–4"
  will put on main. It includes parking, departments and requests, the kitchen
  service board, Hotel PC and the install button.
- A demo hotel was filled through the API: 12 rooms, 4 guests in, 2 arriving,
  a bill with payments, open orders and kitchen tickets, stock with low items,
  a stock request, parking, housekeeping jobs, faults and an open cash shift.
- I signed in as each built-in role (admin, front desk, housekeeping, bar,
  kitchen, store) and opened every screen they can reach at 360 px and
  1280 px. A script measured sideways scrolling, tap targets under 40 px, text
  under 14 px and console errors. The same checks become
  `tools/uicheck/uicheck.py` in Phase 1.
- I read the allhotel.ng platform CSS (`internal/cloud/platform_web/app.css`),
  the public hotel pages (`internal/cloud/templates/layout.html`) and the owner
  dashboard, to match the brand.

What the script found (admin, 360 px):

| Screen | Tap targets under 40 px | Pieces of text under 14 px | Console errors |
|---|---:|---:|---|
| Today | 3 | 37 | none |
| Housekeeping | 12 | 72 | none |
| Calendar | 7 | 61 | none |
| Guest register | 0 | 44 | none |
| Stock | 4 | 38 | **yes, for staff who can only ask for stock** |
| Reports | 2 | 37 | none |
| Setup | 2 | 31 | none |
| Activity log | 2 | 122 | none |

No screen scrolled sideways. The full numbers for every screen and role are
re-measured in each phase.

## 2. What is wrong today, across the whole app

1. **Too many menu items, in one long list.** The front desk sees 20 items
   and an admin 23, with no grouping. Phones get a fixed bottom bar ("Home,
   Repairs, Rooms") that isn't built from what the person does.
2. **Part of the menu can't be reached on a laptop.** At 1280×860 the menu
   is cut off after "Power": Maintenance, Cash shift, Expenses, Reports, Setup
   and the Activity log sit behind the "Add to Home Screen" button and the
   menu doesn't scroll. (A real bug; fixed in Phase 1.)
3. **Some screens decide by role name.** 16 menu items still use
   `can('admin','frontdesk')` instead of a permission. The redesign shows
   items by permission only, without changing who can do what (the access
   matrix stays the same).
4. **Small text everywhere.** The base size is 15 px, with many labels at
   12–13 px. On a phone held at arm's length this is hard to read.
5. **The look doesn't match allhotel.ng.** The staff app is purple on
   near-black. The platform and public pages are deep green, lime and warm
   paper. Owners see both.
6. **Technical words and codes.**
   - Order codes (ORD-V4H3E5) on kitchen tickets.
   - Lowercase state codes on chips: "clean", "dirty", "checked in", "new",
     "preparing", "desk".
   - Words like "Post", "Void", "Source" and "Updates every 5 seconds".
   - Internal action names in the Activity log ("login admin").
   - Times in 24-hour format and browser-formatted dates in forms (12/13/2026).
7. **Everything at once.**
   - New booking shows 20 fields on one screen, including the police
     register.
   - The booking page puts "take a payment" at the very bottom, under
     "Post to bill", with a Type menu set to Payment.
   - The bar screen puts the bill below the whole menu on phones, so the
     waiter scrolls to see it.
8. **States shown by colour alone.** The room board uses coloured left
   edges and a colour legend for vacant, occupied and arriving rooms.
9. **Phones lose space at the top.** The "Not connected to cloud" status
   takes a whole row above the bell and the New booking button.
10. **Tables don't fit phones.** Arrivals, departures and the bill are tables
    that scroll inside their cards at 360 px.
11. **Buttons that wait without saying why.** For example, "Create booking"
    stays greyed out until a room is chosen, with no message.
12. **Stock screen errors.** For everyone who can only ask for stock
    (front desk, housekeeping, bar, kitchen), the screen throws errors
    ("Cannot read properties of undefined (reading 'toFixed')"). This is
    fixed in Phase 4, in the screen code only.

## 3. Every screen: who uses it, the main job, what is confusing

"Who" names the permission that opens the screen; the built-in roles that
have it by default are in brackets.

### Signing in and the shell

| Screen | Who | Main job | Confusing today |
|---|---|---|---|
| Sign in | everyone | sign in | Plain, but small; no "Forgot password? Ask a manager" line |
| Choose a new password | everyone, first sign-in | set a password | Rules shown only after an error |
| Supervisor PIN | `approve` (admin) | approve a void or discount | Appears without saying what is being approved, or for how much |
| Menu, top bar | everyone | move around | See section 2, points 1–3 and 9 |
| Bell | everyone | see what needs attention | Fine; keep it |

### Front desk

| Screen | Who | Main job | Confusing today |
|---|---|---|---|
| Today | `desk.today` (admin, desk) | see the day | 7 number tiles first, then lists; the most common jobs (check in, take payment, check out) are buttons inside tables or on other screens; charts on the front desk's first screen |
| Rooms board | `rooms.view` (admin, desk, housekeeping) | see and change room states | Colour edges + legend carry the meaning; lowercase "clean/dirty"; actions hidden in a drawer |
| Calendar | `booking.view` | see who is where on which night | 61 tiny labels at 360 px; week buttons 30 px tall |
| Bookings | `booking.view` | find a booking | Empty until "Show" is pressed; four fields before anything appears |
| Booking page and bill | `booking.view`, `folio.post` | take payment, check out, change stay | Payment is at the bottom under "Post to bill"; "Void" next to every line; three cards of empty registration dashes first |
| New booking | `booking.manage` | walk-in or reservation | 20 fields at once; US date format; "Room ₦0 for 1 night(s)" before a room is chosen; greyed button with no reason |
| Groups / group page | `booking.view` | book several rooms | Fine, but a second way into booking with different words |
| Guests / guest page | `guest.manage` | find a returning guest | Separate from booking search |
| Guest register | `guest.register` | print the police register | 44 small labels; date range controls small |
| Invoices | `invoice.manage` | invoices for companies | Empty until "Show" |
| Parking | `parking.manage` | log cars in and out | A form first, the list second; asks for a booking code typed by hand |

### Rooms and cleaning

| Screen | Who | Main job | Confusing today |
|---|---|---|---|
| Housekeeping (supervisor) | `housekeeping.assign` (admin, desk) | give rooms out, inspect | One long page: assign, progress, supply report, standards |
| My rooms | `housekeeping.work` (housekeeping) | clean my rooms | Good start; "Done" before "Start"; manual Refresh; "To clean" here vs "dirty" on the board |
| Maintenance | `maintenance.report` (everyone) | report and fix faults | 16 buttons on one screen; the report form is always open at the top; called "Repairs" in the phone bar |
| Power | `power.view` | room power | Setup tools (scan, import, schedules) mixed with daily use |

### Bar, kitchen and store

| Screen | Who | Main job | Confusing today |
|---|---|---|---|
| Bar & restaurant | `pos.sell` (admin, desk, bar) | take an order, take payment | The bill sits under the menu on phones; 5 small extra buttons (split, discount, hold, table); the outlet must be picked each time |
| Kitchen | `kitchen.work` (and dispatch/report) | cook and send dishes | Order codes and lowercase states; "Updates every 5 seconds" |
| Stock (store) | `stock.manage` (admin, store) | receive, issue, count, approve requests | Called "Departments" on phones; action picker first; balances folded away |
| Stock (others) | `stock.request` (everyone) | ask the store | Errors in the console (section 2, point 12); same form as the store sees |

### Money and reports

| Screen | Who | Main job | Confusing today |
|---|---|---|---|
| Cash shift | `shift.own` (admin, desk, bar) | open and close my shift | Fine; the close needs counted cash only, but the screen reads like a report |
| Close the day | `dayclose.run` | night audit | Fine; settings sit under the button |
| Expenses | `expense.record` | record money spent | Form and list fine; CSV button prominent |
| Reports | `report.view` (admin) | read the figures | 7 tabs; charts fine; small table text |

### Setup and system

| Screen | Who | Main job | Confusing today |
|---|---|---|---|
| Setup | `settings.view` / `settings.manage` (admin) | set up the hotel | 11 tabs, with "Get keys from Tuya cloud" and "Download CSV files" above them; no grouping by how often things are changed |
| Roles & permissions | `staff.manage` | who may do what | A matrix: right for admins, but needs plain group headings |
| Hotel PC | `computer.view` | check the server, updates, backups | Technical headings ("Server running", "Staff addresses") |
| Activity log | `audit.view` | who did what | Internal action names; 24-hour times; 122 small labels |
| Help | everyone | open the handbook | One link at the bottom of the menu; not per screen |

### Owner dashboard and public pages (later phases)

- The **owner dashboard** (Phase 7) has its own look and tabs. It will take
  the same tokens and components.
- The **public hotel page and the allhotel.ng pages** (Phase 8) already use
  green, warm paper and Outfit. They only get matching tokens, spacing and
  states. Guests see no changed wording, prices or booking steps without the
  owner's OK.

## 4. New navigation

**Sections.** Each item shows only if the person has its permission. A
section with nothing in it is hidden.

| Section | Items (permission) |
|---|---|
| Home | Home: "What do you want to do?" (everyone) |
| Front desk | Today's guests: arrivals, departures, who is in (`desk.today`) · Rooms (`rooms.view`) · Bookings and Calendar (`booking.view`) · New booking (`booking.manage`) · Groups (`booking.view`) · Guests (`guest.manage`) · Guest register (`guest.register`) · Invoices (`invoice.manage`) · Parking (`parking.manage`) |
| Rooms & cleaning | Housekeeping or My rooms (`housekeeping.assign` / `housekeeping.work`) · Maintenance (`maintenance.report`) · Power (`power.view` / `power.cleaning`) |
| Bar & kitchen | Bar & restaurant (`pos.sell`) · Kitchen (`kitchen.work`, `roomservice.dispatch`, `kitchen.report`) |
| Store | Stock (`stock.manage`) or Ask the store (`stock.request`) |
| Money | Cash shift (`shift.own`) · Close the day (`dayclose.run`) · Expenses (`expense.record`) |
| Reports | Reports (`report.view`) |
| Setup | Setup (`settings.view`) · Roles (`staff.manage`) · Hotel PC (`computer.view`) · Activity log (`audit.view`) |

**Desktop (900 px and wider).**
- A left menu with these sections, which scrolls on its own, so nothing is
  ever cut off.
- A top bar with the search box "Find a guest, room or booking code", the
  cloud status (a small dot; a clear warning only when offline), the bell,
  and the person's menu: light or dark, password, Add to Home Screen, help,
  sign out.

**Phones (under 900 px).**
- A top bar with the hotel name, search and the bell.
- A bottom bar with **the person's four main shortcuts plus Menu**. Menu opens
  the full grouped menu as a sheet from the bottom. The four shortcuts are
  the first four home tiles for that person, so they come from permissions
  too.

**Search** uses lists that already exist:
- bookings by name, phone or booking code (`/bookings/search?q=`);
- guests (`/guests?q=`);
- room numbers (the room board).

Each part is used only if the person may see it.

## 5. Home: "What do you want to do?"

Each person sees big tiles for their daily jobs, with today's number on
each. The tiles come from permissions, never role names; the order is
fixed, so the same jobs are always in the same place.

| Tile | Shown with | Number on the tile (existing data) |
|---|---|---|
| Check in | `booking.manage` | arriving today (`/today`) |
| Walk-in / New booking | `booking.manage` | rooms free tonight (`/today`) |
| Take payment | `folio.post` | guests in house (`/today`); "guests who owe" needs new data, see section 12 |
| Check out | `booking.manage` | leaving today (`/today`) |
| Rooms | `rooms.view` | rooms that need cleaning (`/today` or `/board`) |
| Parking | `parking.manage` | cars in (`/parking`) |
| My rooms | `housekeeping.work` without `housekeeping.assign` | ready to clean · in progress · do not disturb (`/hk/tasks`) |
| Housekeeping | `housekeeping.assign` | rooms to inspect (`/hk/tasks`) |
| New order | `pos.sell` | open bills (`/orders/open`) |
| My tables | `pos.sell` | tables in use (`/tables`) |
| Ready to serve | `pos.sell` or `roomservice.dispatch` | dishes ready (`/kitchen`) |
| Room service | `roomservice.dispatch` | waiting to go (`/kitchen`) |
| Requests waiting | `stock.manage` | requests to approve (`/departments`) |
| Receive delivery · Count stock | `stock.manage` | low items (`/stock`) |
| Ask the store | `stock.request` without `stock.manage` | my open requests |
| Cash shift | `shift.own` | open or closed, and my cash so far (`/shifts/current`) |
| Report a fault | `maintenance.report` | open faults |

Who sees what with the built-in roles (nothing in this table changes
permissions):

- **Front desk:** Check in, Walk-in / New booking, Take payment, Check out,
  Rooms, Parking. Then today's arrivals and departures as lists with one
  button each.
- **Housekeeping:** My rooms, with three counts: ready to clean, in
  progress, do not disturb.
- **Bar:** New order, My tables, Ready to serve, Room service, Cash shift.
- **Kitchen (cook):** someone whose daily work is only the kitchen (has
  `kitchen.work` but not `pos.sell` or `booking.manage`) goes straight to the
  kitchen screen, as today.
- **Store:** Requests waiting, Receive delivery, Count stock.
- **Admin or manager** (`report.view`): today's summary and alerts first
  (money in today, occupancy, low stock, faults, offline warnings), then all
  their tiles.

## 6. Guided steps for the common jobs

One clear question per step, with what we already know filled in, and a
summary to check before saving. Each step is a screen on a phone; on a
desktop the summary sits on the right and stays visible.

1. **Walk-in booking and check-in:**
   - Room and nights. Today and 1 night are filled in, with the cheapest
     clean free room chosen, which can be changed.
   - Guest: name and phone. A returning guest is found by phone. ID, address
     and the police register are folded away and can be added later.
   - Payment, with the amount owed filled in, or "pay later".
   - Check and save, then check in.
2. **Check-out:** show what's owed → take payment → check out → the room
   goes to "Needs cleaning".
3. **Take a payment:** choose the guest (search or the in-house list) →
   amount (the balance filled in) and method → confirm "Take ₦19,500 cash
   for room 101?".
4. **Open and close a cash shift:**
   - Open: starting cash.
   - Close: count cash, then card and transfer if used, then compare with
     what is expected → confirm. The handover prints as today.
5. **Send room service:** ready dishes → who takes it → delivered.
6. **Ask the store:** item → how many → for which department → send.

**Safety.**
- Anything about money, or that can't be undone, asks first, with the amount
  and the room in the question ("Refund ₦15,000 to room 104?").
- The supervisor PIN step says what is being approved, by whom, and for how
  much, in a calm dialog: one field, one button. The current flow (`api()`
  retrying with the approval) is kept as it is.

## 7. Design direction: colours, type, spacing, components

**One product.** The staff app takes the allhotel.ng brand:
- deep green `#0f5c4d` (the public pages' brand colour, close to the
  platform's `#093e35`);
- lime `#daf79e` for the platform's highlights;
- warm paper backgrounds;
- the Outfit font, already embedded, so nothing is downloaded.

Staff, owners and guests then see one product.

All colours are CSS variables in one place (`app.css` from Phase 1), so
changing the look later means editing one file.

### Colours

| Token | Light | Dark | Use |
|---|---|---|---|
| `--bg` | `#f6f5f0` warm paper | `#0b1917` | page background |
| `--surface` | `#ffffff` | `#12241f` | cards, bars |
| `--surface-2` | `#efeee7` | `#183029` | quiet fills |
| `--line` | `#dedcd2` | `#26403a` | borders |
| `--text` | `#11241f` | `#eef5ef` | text |
| `--text-2` | `#4a5b55` | `#a8bbb4` | secondary text |
| `--accent` | `#0f5c4d` green | `#daf79e` lime | the one main button, current menu item |
| `--accent-ink` | `#ffffff` | `#0b2a24` | text on the main button |
| `--good` | `#1b6e3f` on `#e3f3e8` | `#6fd69c` on `#173a2a` | room ready, paid, done |
| `--warn` | `#8a5300` on `#fcefd6` | `#f2b84b` on `#3a2e14` | needs cleaning, owes, late |
| `--bad` | `#b3261e` on `#fde8e6` | `#ff8f86` on `#3d1d1b` | out of order, failed, offline |
| `--info` | `#1d5bb8` on `#e6eefb` | `#93b8ff` on `#1b2b45` | in progress, information |

**Contrast** (WCAG AA needs 4.5:1). Every text pairing above was measured.
The lowest is 5.45:1 (good text on its light background); body text is 14.8
to 16.3:1, and secondary text 6.2 to 9.0:1.

### Type, spacing, shape

- **Type.** Outfit 400/500/600 (already embedded).
  - Body text is **16 px**, and nothing is under **14 px**.
  - Headings: 24 px on phones, 30 px on desktop. Section headings 20–22 px,
    card titles 18 px.
  - Big numbers 28–32 px, with tabular figures so amounts line up.
- **Spacing** on a 4/8 scale: 4, 8, 12, 16, 24, 32, 48 px.
- **Corners:** 8 (small), 12 (buttons and fields), 16 (cards), 24 (sheets).
  **Shadows:** one soft and one raised.
- **Touch and focus:**
  - Every tap target is at least **44×44 px** (48 px fields; 52 px for the
    big kitchen and step buttons).
  - Keyboard users get a 3 px focus ring.
- **Motion:** at most 150 ms colour fades, and none when the device asks for
  reduced motion.

### Components (built once, used everywhere)

- **Buttons:**
  - **main**: filled green, or lime in dark mode, and **only one per
    screen**;
  - **second**: outlined;
  - **danger**: red;
  - **quiet**: text only.

  Repeated row actions (the kitchen's Start and Ready) use a stronger
  outline, not the main style.
- **Page header** with a title, one line of context, one main action, and
  the "?" help link.
- **Cards** and section headings.
- **Form fields.** The label goes above, short help text below it, and an
  error under the field in plain words with an icon. Special fields:
  - money, with ₦ shown and commas;
  - phone, with +234 shown;
  - date, using the device's own date picker, with the chosen date also
    written as "Sun 13 Dec";
  - search.
- **Status badges** always have a word, an icon and a colour. The same
  state has the same colour on every screen:

  | Colour | Rooms | Bookings | Orders / dishes | Jobs | Payments |
  |---|---|---|---|---|---|
  | good | Room ready | Checked in, Paid | Ready | Done | Paid |
  | warn | Needs cleaning, Do not disturb | Arriving, Owes | Waiting | To do | Owes |
  | info | Being cleaned, Occupied | Booked | Cooking | In progress | Part paid |
  | bad | Out of order | Cancelled, No-show | Void | Sent back | Refused |
  | plain | Free | Checked out | Served | Cancelled | Void |

- **Navigation controls:** tabs, segmented choices (as on the kitchen mock),
  and the step bar ("Step 2 of 4: Guest" on phones).
- **Overlays:** a dialog on desktop and a sheet from the bottom on phones;
  toast messages with Undo where the API allows it.
- **Empty states** say what to do next, with a button. While a screen loads,
  grey placeholders show where things will appear.
- **Lists and paging (every list, every screen).**
  - Each list shows 25 rows at a time on desktop and 20 on phones, with
    "Previous · Page 2 of 5 · Next" under it and the total ("48 bookings").
  - A list keeps its page while staff open an item and come back.
  - Lists that are searched or filtered go back to page 1 when the search
    changes.
  - Live screens (the kitchen, My rooms, the bell) show the newest first,
    with "Show older" instead of numbered pages, so a new ticket never
    jumps a cook to another page.
  - Printed views (the guest register, reports, the cash handover) print
    every row, not one page.
  - This is done in the screen code from the lists the server already sends.
    The server still cuts some lists short (for example the last 50
    expenses, 50 kitchen tickets, 100 parking entries); T59 adds real paging
    on the server so phones download less and older records can be reached.
- **Tables turn into cards under 700 px.** On phones, each step and form ends
  in a bar of buttons stuck to the bottom of the screen.
- **Icons:** one local SVG sprite file (`web/icons.svg`), about 25 icons in
  simple lines, also listed in `staff-sw.js` so it works offline.

**Size budget.** Today's staff app is 396 KB on the integration branch (the
brief counts 416 KB after the merge). The limit is about +20%, roughly
500 KB. The new CSS replaces the old rather than adding to it, and the icon
sprite is about 6 KB. Every PR reports the size.

## 8. Words staff see

`docs/ui-words.md` (Phase 1) will hold the full list. The main choices:

| Say | Not |
|---|---|
| Bill | folio |
| Booking code | ref, booking ref, BK-… on its own |
| Room ready · Needs cleaning · Being cleaned · Out of order | clean, inspected, dirty, cleaning, out_of_order |
| Take payment | post, post to bill, record payment |
| Add a charge | post a charge |
| Remove (with a reason) | void (on bills: "Cancel this line") |
| Cash shift | shift, till session |
| Close the day | night audit, day close |
| Ask the store | requisition |
| Report a fault | maintenance request (and never "Repairs" in one place and "Maintenance" in another) |
| Arriving · In house · Leaving today · Checked out | confirmed, checked_in, due_out |
| Walk-in | desk (as a booking source) |
| Order (with the table or room) | ORD-… codes, except on the receipt |
| Ask a manager | 403, not allowed, no permission |

**Errors** say what happened and what to do next, never a code:
- "This room is already booked for these nights. Choose another room or
  other dates."
- "Only a manager can give discounts. Ask a manager to approve it with their
  PIN."

**Dates and times.** One shared set of helpers formats:
- money as **₦25,000** (kobo only when not zero: ₦1,543.13);
- dates as **Sun 13 Dec**;
- times as **2:57 pm** in Lagos time.

No raw dates (2026-12-13T13:57:14Z) appear anywhere.

## 9. The three mocked screens

The mocks are plain HTML in `docs/design/mock/`, using the proposed tokens
(`mock.css`) and the same component names that `app.css` will use. To
regenerate them: `python3 docs/design/mock/mockgen.py`. They are a
proposal, not part of the app.

### Today (front desk home)

| Today, 360 px | Proposed, 360 px | Proposed, dark, 360 px |
|---|---|---|
| ![](design/shots/before-today-360.png) | ![](design/shots/today-360.png) | ![](design/shots/today-dark-360.png) |

| Today, 1280 px | Proposed, 1280 px |
|---|---|
| ![](design/shots/before-today-1280.png) | ![](design/shots/today-1280.png) |

- "What do you want to do?" with six tiles and today's number on each.
- One main tile (Check in).
- A plain alert line, then arrivals and departures as lists with one button
  each.
- Charts move to Reports and the manager's summary.

### New booking (walk-in, step 2 of 4)

| Today, 360 px | Proposed, 360 px |
|---|---|
| ![](design/shots/before-new-booking-360.png) | ![](design/shots/new-booking-360.png) |

| Today, 1280 px | Proposed, 1280 px |
|---|---|
| ![](design/shots/before-new-booking-1280.png) | ![](design/shots/new-booking-1280.png) |

- One question per step, with the booking summary always in view.
- Plain error messages under the field.
- Common answers as big choices.
- The police register folded away for later.
- Back and Next stay at the bottom of the screen on phones.

### Kitchen (dark)

| Today, 360 px | Proposed, 360 px |
|---|---|
| ![](design/shots/before-kitchen-360.png) | ![](design/shots/kitchen-360.png) |

| Today, 1280 px | Proposed, 1280 px |
|---|---|
| ![](design/shots/before-kitchen-1280.png) | ![](design/shots/kitchen-1280.png) |

- Table or room names, not order codes, with the minutes waiting on each
  ticket. A ticket waiting too long is outlined in warning colour, with the
  minutes written on it, so it never relies on colour alone.
- One big button per dish ("Start", then "Ready").
- The cook's menu shows only the kitchen, "Report a fault" and "Ask the
  store".

All six mock views passed the same checks as the app: no sideways
scrolling, no tap target under 40 px, no text under 14 px, no console
errors.

## 10. How each phase is checked

- **`tools/uicheck/uicheck.py`** (committed in Phase 1, for development only):
  - starts a demo hotel and fills it through the API;
  - signs in as each built-in role and opens every screen it may use at 360,
    390, 768, 1024, 1280 and 1920 px, in light and dark;
  - fails on console errors, sideways scrolling, overlapping text or tap
    targets under 40 px;
  - saves screenshots, which are not committed.
- **Tap counts** for six jobs, before and after, in every PR. These are
  today's counts, taken by hand on the current screens. Phase 1 adds them to
  `uicheck.py`, so later phases count them automatically.

  | Job | Taps today | Fields typed today |
  |---|---:|---:|
  | Walk-in check-in (with a cash payment) | 7 (8 on a phone, to open the menu) | 3 (name, phone, amount) |
  | Take a payment (guest in house) | 5–7 (Bookings, search, Show, open, Post; +2 for card or transfer) | 1 (search) |
  | Check-out (guest owes) | 4–6 (Bill & check out, Post, Check out, confirm; +2 for card) | 0 |
  | Mark a room clean (housekeeper) | 3 (Start, Done, Room is clean) | 0 |
  | Waiter order to a table (2 dishes) | 3 (table, dish, dish) | 0 |
  | Close a cash shift | 3–4 (menu, Cash shift, count, Close) | 1 |

  The waiter's order is already short. The aim there is fewer mistakes and
  no scrolling to see the bill, not fewer taps. The brief asks for a lower
  number for every job, so I'll try to save its one tap by opening "New
  order" straight on the table map.
- **Keyboard:** every field has a label, the Tab order follows the screen,
  and the focus is visible.
- **Before and after screenshots** at 360 px and 1280 px in every PR.
- `gofmt`, `go vet` and the race tests pass, and GitHub CI is green.
- Each PR says what wasn't checked on real devices: a low-end Android phone,
  an iPhone, a Windows PC browser.

## 11. Phases (one PR each)

0. Review and plan (this document).
1. Design system and app shell: tokens, components, icons, navigation and
   the phone bottom bar, home tiles, search, dialogs and sheets, toasts,
   shared money, date and time helpers, `docs/ui-words.md`, `uicheck.py`.
2. Front desk: Today, Rooms, Calendar, Bookings, booking page and bill, New
   booking (guided), Groups, Guests, Guest register, Invoices, Parking.
3. Rooms, housekeeping (both views), maintenance, parking.
4. Bar, kitchen, stock (including the Stock error fix).
5. Money and reports: bills, payments, cash shifts, close the day, expenses,
   invoices, reports.
6. Setup, roles, power, Hotel PC, notifications, Activity log, help links.
7. Owner dashboard.
8. Public pages and platform polish (no wording, price or booking-step
   changes without the owner's OK).
9. Handbook screenshots, guide text and README.

**What stays exactly as it is:**
- the supervisor PIN approval (`api()` retries with the approval);
- cash shift open and close;
- the "Not connected to cloud" status (still shown, just smaller unless
  offline);
- Add to Home Screen;
- light and dark mode;
- every print view: A4 bills and receipts, the cash handover, 80 mm kitchen
  tickets, reports;
- every `has()` check, and the access matrix;
- `TestSetupTabsAreSiblings` and `TestOfflineHandbook`;
- every new file listed in `staff-sw.js`.

## 11a. Phase 1: what was built (PR #63)

- **Look:** the green and lime tokens in `app.css` (light and dark, follows
  the device until someone picks), 16 px body text, 44 px controls, one
  visible focus ring, no animation under reduced motion. Older colour names
  now point at the new tokens, so every screen already wears the new look
  before its own phase.
- **Frame:** a grouped menu (Front desk, Rooms & cleaning, Bar & kitchen,
  Store, Money, Reports, Setup) that scrolls, so nothing is cut off; links
  are shown by permission (`has()`), never by role name. Top bar: search
  ("Find a guest, room or booking code": rooms from the room board,
  bookings and guests from the existing search answers), connection status,
  help for the screen, the bell and an account menu. Phones get a bottom
  bar with 4 shortcuts and Menu, which opens as a sheet.
- **Home:** "What do you want to do?" tiles from permissions, with today's
  numbers from `/today` and `/board`; alerts with what to do; a short
  summary for people who can see reports.
- **Start screen:** admins and the front desk start on Home. People with
  one main job start on it, so no job takes an extra tap: cook → Kitchen,
  waiter → Bar & restaurant, housekeeper → My rooms, storekeeper → Stock.
  Home is the first button in their bottom bar. Phases 3 and 4 bring those
  jobs onto Home itself.
- **Shared pieces:** `confirmAsk()` (a dialog, a sheet on phones) replaces
  all 14 browser "OK/Cancel" boxes, each now naming the room and amount;
  toasts can carry Undo; the supervisor PIN step uses the same calm dialog
  (same fields, same retry); `paged()`/`pageInfo()` for lists; `fmtDate`
  ("Sun 13 Dec"), `fmtClock` ("2:57 pm"), `fmtTime` and `naira` in one
  place, in Lagos time; icons in `web/icons.svg`.
- **Fixed on the way:** the Stock screen crashed for people who can only
  ask the store (a missing number). It was a one-line fix, so it went in
  now rather than waiting for Phase 4.

**Checks (`tools/uicheck/uicheck.py`, 360 and 1280 px, light and dark,
all six people):**

| | Before (main) | After Phase 1 |
|---|---:|---:|
| Screens checked | 232 | 256 (Home added) |
| Console errors | 16 screens (Stock crash) | 0 |
| Sideways scrolling | 0 | 0 |
| Overlapping text | 0 | 0 |
| Tap targets under 40 px | 136 screens | 40 screens (calendar bars, folded sections; Phases 2–6) |
| Text under 14 px | 6,030 pieces | 356 pieces (calendar, charts; Phases 2 and 5) |

**Tap counts** (counted by the script on a 360 px phone, from the screen
the person lands on after logging in; a drop-down is 2 taps). These replace
the hand counts in section 10.

| Job | Before | After | Fields typed |
|---|---:|---:|---|
| Walk-in check-in | 5 | **4** | 3 → 3 |
| Take a payment | 5 | **3** | 2 → 2 |
| Check-out (guest owes) | 6 | **4** | 2 → 2 |
| Mark a room clean | 3 | 3 | 0 → 0 (Phase 3) |
| Waiter order to a table | 4 | 4 | 0 → 0 (Phase 4) |
| Close a cash shift | 3 | **2** | 1 → 1 |

**Size:** staff app HTML + JS + CSS + icons went from 350,276 to about
398,000 bytes (+14%). The budget is +20% for the whole redesign, so later
phases must replace old markup rather than add to it.

## 11b. Phase 2: front desk (PR #65)

- **Today's guests:** three small numbers (arriving, leaving, rooms in
  use), then the three lists that are the desk's work. Each row has one
  action: "Check in", "Check out" or "Take payment". The 30-night charts
  moved to Home for people who can see reports.
- **Booking page:**
  - the amount still to pay is the biggest thing on the page, with the
    payment form right under it;
  - the payment form uses tap choices (Payment · Charge · Discount ·
    Refund; Cash · POS / card · Transfer · Other) instead of drop-downs;
  - the button says what will happen ("Take ₦19,500 cash");
  - on the last day of a stay, if the payment clears the bill, the main
    button is "Take ₦19,500 and check out";
  - other actions sit under "More";
  - refunds and discounts ask first, with the amount and room;
  - removing a bill line or cancelling a booking asks for the reason in
    the same calm dialog (no browser prompt).
- **New booking:** three numbered steps on one page. Free rooms are cards
  with their price (one tap instead of a drop-down). ID and address are
  folded unless the hotel needs them to check in now. The main button says
  what it will do ("Book room 105 and check in") and stays at the bottom
  of the screen on phones.
- **Bookings, Guests, Groups, Guest register:** search as you type, filters
  folded, rows that work on a phone, and paging (25 rows on a computer, 20
  on a phone).
- **Calendar:** bigger day labels and booking bars. Phones get a
  day-by-day list of who arrives and leaves instead of the grid.
- **Everywhere:**
  - booking status as word + icon + colour (Booked, In the hotel, Left,
    Waiting for payment, Cancelled, No-show);
  - plain words from `docs/ui-words.md`;
  - small buttons are now 44 px;
  - a "Skip to the page" button for keyboard users;
  - three small reusable pieces (`x-icon`, `x-status`, `x-pager`) that
    keep markup short.
- **Moved:** Rooms and Parking go to Phase 3, and Invoices to Phase 5 (see
  Decisions).

**Checks** (`uicheck.py`, all six roles, 360 · 390 · 768 · 1024 · 1280 ·
1920 px, light and dark):
- no console errors and no sideways scrolling;
- no raw dates, codes or kobo on any front-desk screen;
- every remaining small control or raw value is on a later phase's screen
  (Bar, Reports, Setup, Stock, Activity log, Room power).

| | After Phase 1 | After Phase 2 |
|---|---:|---:|
| Text under 14 px (360 and 1280, both themes) | 356 pieces | 36 |
| Screens with a control under 44 px | 164 of 256 | 28 of 256 |
| Screens with a control under 40 px | 40 | 28 |

**Tap counts** (360 px phone, after logging in):

| Job | Phase 1 | Phase 2 |
|---|---:|---:|
| Walk-in check-in | 4 | **3** |
| Take a payment | 3 | 3 |
| Check-out (guest leaving today who owes) | 4 | **3** |
| Mark a room clean | 3 | 3 (Phase 3) |
| Waiter order to a table | 4 | 4 (Phase 4) |
| Close a cash shift | 2 | 2 (Phase 5) |

**Size:** counting every HTML, JS, CSS and SVG file of the staff app,
Alpine included:

| | Bytes | Compared with main |
|---|---:|---:|
| Main | 396,325 | – |
| After Phase 1 | 444,697 | +12.2% |
| After Phase 2 | 463,368 | +16.9% |

The limit is +20% (475,590 bytes), which leaves about 12 KB for Phases 3–6.
So those phases must remove at least as much old markup as they add; the
shared `x-icon`, `x-status` and `x-pager` pieces are there for that.

## 12. Follow-ups that need new data (not done here; now T57–T59)

Screens only: no Go handler, API answer, permission or database change in
this work. These would make the screens better and need the owner's OK as
separate tasks:

1. **Balance owed per in-house guest** in `/today` or `/in-house`, so "Take
   payment" can say "3 guests owe ₦64,500" and list them. Until then, the
   tile shows guests in house, and the balance appears once a guest is
   chosen.
2. **Plain names for Activity log actions** from the server, or a fixed list
   kept in the screen code. The screen-code list can be done now; a server
   list would stay right when new actions are added.
3. **Paging on the server** for long lists (bookings, guests, expenses,
   invoices, the Activity log, parking, kitchen history, stock moves,
   shifts), so phones download one page at a time and records past today's
   fixed limits can be reached.

The owner agreed to open all three as separate tasks: **T57** (balance owed
per in-house guest), **T58** (plain names in the Activity log) and **T59**
(paging on the server).

## 13. Questions for the owner (answered; see "Decisions" at the top)

1. **Colours.** Move the staff app from purple and black to the allhotel.ng
   green, lime and warm paper, as in the mocks? *Recommended: yes, so staff,
   owners and guests see one product.*
2. **Light or dark first.** Today the staff app opens in dark. *Recommended:
   follow the phone's or PC's own setting the first time (light on most
   devices), and keep the light/dark switch.* Kitchens can stay dark.
3. **Home tiles.** Are the tiles in section 5 the right daily jobs for each
   kind of staff? *Recommended: as listed.*
4. **New data.** May I open the two small follow-ups in section 12 as
   separate tasks? *Recommended: yes, the balance one especially.*

## 14. Redesign review, phases 3–9

The staff, owner, platform and guest screens share the original green, lime,
warm paper and Outfit. The staff stylesheet defines both colour schemes.
The platform serves that same file and the local fonts on hotel subdomains.
Booking steps, prices, APIs, permissions and database records stay unchanged.

| Phase | What to try |
|---|---|
| 3 | Filter rooms by status or guest. Assign and inspect rooms separately. Open the fault and vehicle forms when needed. |
| 4 | Search the menu, switch to the bill, return to the last outlet and turn on kitchen alerts. Switch between store balances and requests. |
| 5 | Count cash and review the difference before closing. Choose a report month and open history as needed. |
| 6 | Choose a setup group, review power tools, page through notifications and search the activity log. On phones each entry wraps under the staff name. |
| 7 | Open the owner overview, compare daily and monthly results and use the bottom tabs on phones. |
| 8 | Compare the directory, guest booking page and admin console in both device themes. |
| 9 | Open Help and check the new desk, kitchen and store examples offline. |

Staff HTML, JS, CSS and SVG total 475,367 bytes including Alpine. The phase 2
budget is 475,590 bytes. Keep shared icons styled by the parent SVG.

| 360 px job | Before redesign | Current taps | Fields typed now |
|---|---:|---:|---:|
| Walk-in | 5 | 3 | 3 |
| Take a payment | 5 | 3 | 2 |
| Check out with a balance | 6 | 3 | 1 |
| Clean a room | 3 | 3 | 0 |
| First table order | 4 | 4 | 0 |
| Close a shift | 3 | 2 | 1 |

Cleaning still includes a review of supplies. The first order includes
selecting the outlet. Returning to the same outlet can skip that choice.
The target of fewer taps on every job remains open. The device pilot
should include kitchen audio, printing, an installed app update and a
phone with a slow connection. T57–T59 cover separate data needs.
