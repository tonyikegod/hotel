# BACKLOG.md: everything left to build

This is the full list of remaining work. It covers:

- every feature the **old Python/FastAPI system** had that the Go system does
  not have yet (about 300 old endpoints compared),
- what a paid multi-hotel platform needs before launch,
- the roadmap from `AGENTS.md` section 9.

Each task is written so one agent can pick it up and finish it alone. Read
`AGENTS.md` first: its rules (section 5) and definition of done (section 8)
apply to every task here.

---

## How to take a task

1. **Pick a task.** Choose the highest-priority one whose **Depends on**
   tasks are done and that nobody has claimed. A task is claimed when it has
   an open pull request titled with its ID.
2. **Claim it straight away.** Create the branch `task/T07-guest-registration`
   (use the ID and a short name) and open a **draft** pull request titled
   `[T07] Guest registration and police register`, so other agents can see it
   is taken.
3. **Ask the owner first** if the task has a **Needs owner** line. Ask in the
   pull request or the chat, and don't build those parts until they answer.
4. **Number migrations carefully.** Before merging, rebase on `main` and
   rename your new migration files to the next free number. Never renumber a
   migration that is already on `main`.
5. **Mark it done.** When finished, tick the task in the status table below in
   the same pull request, and move the pull request out of draft.

**Avoiding clashes:** tasks that touch the same files are listed under
**Overlaps**. Don't run overlapping tasks at the same time.

**Priority:**
- **P0:** needed before the first paying hotel.
- **P1:** needed to match the old system.
- **P2:** improvements.

**Size:** S is about a day for one agent, M is 2–4 days, L is a week or more.

---

## Status

| ID | Task | Pri | Size | Depends on | Done |
|---|---|---|---|---|---|
| T01 | Lock the SQLite dependency, add CI and release builds | P0 | S | – | [ ] |
| T02 | Load test: 200 hotels on one small VPS | P0 | M | T01 | [x] |
| T03 | Platform admin console (super-admin) | P0 | M | – | [x] |
| T04 | Hotel subscriptions (platform billing) | P0 | M | T03 | [x] |
| T05 | Backups: VPS nightly + hotel PC local | P0 | M | – | [x] |
| T06 | Staff passwords: change, force change, lockout, sign out everywhere | P0 | S | – | [x] |
| T07 | Guest registration details + police/immigration register | P0 | M | – | [x] |
| T08 | Security hardening and tenant-isolation tests | P0 | M | – | [x] |
| T09 | Real-world pilot checks (hardware and live accounts) | P0 | M | T01 | [ ] |
| T10 | Stay changes: extend, shorten, move room, late check-out, overstay | P1 | M | – | [x] |
| T11 | Group and multi-room bookings | P1 | M | T10 | [x] |
| T12 | Booking calendar (rooms × dates) | P1 | M | – | [x] |
| T13 | Guest profiles and stay history | P1 | S | T07 | [x] |
| T14 | Invoices and receipts (printable, numbered) | P1 | M | – | [x] |
| T15 | Roles and permissions matrix + supervisor approvals | P1 | L | T06 | [x] |
| T16 | Staff shifts and cashier close-out | P1 | M | T15 | [x] |
| T17 | Night audit / end of day | P1 | M | T10 | [x] |
| T18 | Housekeeping tasks, inspection and supplies | P1 | M | – | [x] |
| T19 | Maintenance requests | P1 | S | – | [x] |
| T20 | Expenses and profit view | P1 | S | – | [x] |
| T21 | Main store, departments and stock issues | P1 | L | – | [x] |
| T22 | POS extras: tables, split bills, discounts, held orders, shop sales | P1 | M | T14 | [x] |
| T23 | Kitchen tickets, room service and the service board | P1 | M | T22 | [x] |
| T24 | Reports: charts, CSV export, tax report | P1 | M | – | [x] |
| T25 | Hotel settings and profile | P1 | S | – | [x] |
| T26 | Public page: photos, description, amenities, policies | P1 | M | T25 | [x] |
| T27 | In-app notifications for staff | P1 | S | – | [x] |
| T28 | Hotel events to the VPS (for alerts sent from the hotel) | P1 | M | – | [x] |
| T29 | All Telegram alerts + per-alert switches | P1 | S | T28 | [x] |
| T30 | Daily email report and weekly digest | P1 | S | T28 | [x] |
| T31 | Power: cleaning allowance, tamper incidents, device health | P1 | M | T28 | [x] |
| T32 | Power: room all-off, bulk switching, schedules, device types | P1 | S | – | [x] |
| T33 | Power: find devices on the network automatically | P1 | M | – | [x] |
| T34 | Phone-friendly staff app (installable) | P1 | M | – | [x] |
| T35 | Hotel PC desktop shortcut and status | P1 | S | T01 | [x] |
| T36 | Booking verification code / QR | P2 | S | – | [x] |
| T37 | Do-not-disturb, room notes and parking register | P2 | S | – | [x] |
| T38 | Change-log compaction | P2 | S | – | [x] |
| T39 | `hms.local` discovery on the hotel network | P2 | S | – | [x] |
| T40 | Auto-update with signed releases | P2 | M | T01 | [x] |
| T41 | Tuya protocol 3.4 and energy use | P2 | M | – | [x] |
| T42 | Tuya cloud discovery (optional setup helper) | P2 | S | – | [x] |
| T43 | WhatsApp confirmations | P2 | M | – | [x] |
| T44 | Hotel data export (CSV/zip) | P2 | S | – | [x] |
| T45 | Owner and staff user guide | P2 | S | most P1 | [x] |
| T46 | Channel manager / OTA sync | P2 | L | T11, T12 | [x] |
| T47 | ghms.ng public shell, live pricing, PWA and platform policy | P1 | M | T04 | [x] |
| T48 | SMS registration, location, owner recovery and unfinished leads | P1 | L | T47 | [x] |
| T49 | Directory, map, saved hotels, search, SEO and setup checklist | P1 | L | T48, T26 | [x] |
| T50 | Paid and complimentary featured placement | P1 | M | T49, T04 | [x] |
| T51 | Moderation, analytics, referrals and demo requests | P1 | L | T50 | [x] |
| T52 | Reviews from completed stays | P1 | M | T51, T28 | [x] |
| T53 | UI redesign: staff app, owner dashboard, public polish (phases 0–2 done; phases 3–9 taken over by T62) (phases 0–2 in #67; the rest done by T62, T87 and T128) | P1 | L | T21–T46 merged | [x] |
| T57 | Balance owed per in-house guest for the front desk | P2 | S | – | [x] |
| T58 | Plain names for Activity log actions (done in T62 part 1) | P2 | S | – | [x] |
| T59 | Paging on the server for long lists (done by T95 and since: 16 long lists page on the server) | P2 | M | – | [x] |
| T60 | Responsive platform operations, provider setup, message counts and hotel follow-ups (merged as "[T53]" in #64, renumbered because T53 is the UI redesign) | P1 | L | T52 | [x] |
| T62 | UI quality pass: fix failures, world-standard screens (includes T58 and T53 phases 3–9) (part 1 in #71; the remaining screens rebuilt by T87 and T128) | P1 | L | – | [x] |
| T63 | Room details and house rules on the booking page; hotel admin can manage photos and rules (Part A done in #72. Left: Part B, the hotel admin manages photos and house rules from the staff app; today only the owner dashboard can) Part B done (#192, #196): Setup → Booking page in the staff app, permission content.manage; real phones not yet tried. | P1 | M | – | [x] |
| T64 | Booking rules: early check-in, overstays, cancellation rule, guest self-cancel, receipt codes and email/SMS, continue in another room (Parts 1–3 done: #74, asking to cancel in T84, receipts in T73. Left: Part 4, moving to another room from a date on one bill) **30 Dec:** Part 4 built as T176. | P0 | L | – | [~] |
| T65 | ghms.ng, each hotel's own address with its logins, name and logo | P0 | M | – | [x] |
| T66 | Hotel announcements; ghms.ng shows featured hotels and rooms, each linking to its hotel's own page | P0 | S | T65 | [x] |
| T67 | Sliding room pictures with a bigger view on tap (hotel page and ghms.ng); photos compressed as far as they look the same | P0 | S | T66 | [x] |
| T68 | Premium dark luxury look for guest pages and ghms.ng, with a full-width banner | P0 | S | T67 | [x] |
| T69 | One-command VPS install and update, with on-demand certificates for hotel addresses | P0 | S | – | [x] |
| T70 | Sign-up in small steps with Back; test mode and free hotels; Contact page; owner dashboard look; city pages; map tiles fixed | P0 | M | T69 | [x] |
| T71 | Clean white and deep blue everywhere, full width, footer on computers and ☰ menu on phones, Privacy and Terms, new logo | P0 | M | T70 | [x] |
| T72 | ghms.ng landing page: find or list a hotel, nearest hotel with directions, paged results, fast repeat visits and offline pages, sign-up that resumes at every step | P0 | M | T71 | [x] |
| T73 | Bank transfers to the hotel's own account with WhatsApp proof, receipts with PDF, and a guest message queue that survives restarts (covers part of T64 part 3) | P0 | M | T72 | [x] |
| T74 | Shorter home, List your hotel and owner overview pages; how it works moves to /demo | P0 | S | T73 | [x] |
| T75 | Our own map of Nigeria on the VPS, refreshed monthly; the outside map stays as backup | P1 | M | T74 | [x] |
| T76 | Faster home page and map, measured; the new GHMS logo on the platform's pages and app icons | P1 | M | T75 | [x] |
| T77 | Hotel guide: imported hotels, checking, nearby, ownership claims, invitations (all switched off at first) | P1 | L | T75 | [x] |
| T78 | Being found on Google: titles, previews, town pages, site maps, telling Bing of changes | P1 | M | T77 | [x] |
| T79 | Read the real V7 hotel file, and phones and positions from OpenStreetMap | P1 | S | T77 | [x] |
| T80 | Search words, site codes, trackers and share picture set in the admin console; instant return to the home page | P1 | M | T78 | [x] |
| T82 | A clearer "List your hotel" page, and 35 short questions and answers | P1 | S | T74 | [x] |
| T83 | Finding a hotel: search first, popular places, numbered pages, facility filters, better cards; first year free; photos approved together, undo an import | P1 | M | T82 | [x] |
| T84 | Search that forgives spelling and suggests, reports on listings, asking to cancel, system health, early word before a free year ends, one picture for one hotel | P1 | M | T83 | [x] |
| T85 | Put the collected hotels on the site with one safe command: backup, rehearsal, real counts, undo. Publication rules, reasons and a bulk Publishing screen | P0 | M | T84 | [x] |
| T86 | New look for the public site: one set of design tokens, home page, lists with filters beside them, hotel page, owner page, phone tab bar, own drawings | P1 | L | T85 | [x] |
| T87 | Dashboards for owner, front desk, cashier and housekeeper in the public site's look; numbered pages on every list; guest bills and receipts; a payment sent twice is recorded once; compressed, versioned app files | P1 | L | T86 | [x] |
| T88 | The platform console rebuilt: one design; server pages for every list; photo, import and review centres; follow-up of listed hotels; roles, sessions, fresh confirmation, one-time password links; server measurements; updates wait for a running import | P1 | L | T87 | [x] |
| T89 | Photo centre: permission written down once for many photos, bulk approval with the exact reason for each photo left out, a job that goes on after a restart, and galleries, covers, alt text and picture site map that follow | P1 | L | T88 | [x] |
| T90 | Seventeen more tools in the platform console; the hotel checker: an AI service with web search and our own map propose phones, emails, addresses, positions and landmarks in metres, and a person approves each | P1 | L | T89 | [x] |
| T91 | A request cut off in the middle (a hotel's internet drops) could leave a database connection on which every later write failed, so a paid booking was not written down until a restart. The driver no longer cuts queries off | P0 | S | – | [x] |
| T92 | Dashboards never show a failed request as a figure: a cashier was told "No shift open" when the shift couldn't be checked, and "Rooms ready 0" appeared when room status didn't load; the owner saw the login form when ghms.ng couldn't be reached. Audit report in docs/audit-2026-12-20.md | P0 | S | – | [x] |
| T93 | Someone given "Manage staff" (for example a manager) could make their own login an admin, add any permission to themselves, create admins, or reset the owner's password. Now they can only give out what they hold, never to themselves | P0 | S | – | [x] |
| T94 | Finish staff security: a manager can't sign out, unlock, clear the PIN of, or delete the role of someone more senior; each staff change is checked against the changer's permissions at that moment, one change at a time; refusals go in the activity log; hotel takings on /today only for report.view | P0 | S | T93 | [x] |
| T95 | Indexes from #70 that never reached main (migration 0036, plus check-in/out times): the front desk Today 86 ms → 0.3 ms on a 120,000-stay hotel. The whole activity log and every booking in a month reachable a page at a time with totals (staff app and owner); "500 of 612" said when Today's list is cut | P1 | M | – | [x] |
| T96 | Owner overview: earned and received today and this month, the same days of last month to compare, occupancy, average rate, RevPAR, what guests owe (in the hotel and left owing), expenses recorded and a profit estimate only when expenses exist, cash shortages, money by staff and by method, room types, repairs. Test-only owner demo for browser checks | P1 | M | – | [x] |
| T97 | The staff app and owner dashboard started twice (Alpine calls init() by itself, and x-init called it again): every screen asked for its data twice and status timers ran double. Recovered from #69, which never merged | P1 | S | – | [x] |
| T98 | Busy reception day and cashier money scenarios end to end; the desk could check a new guest into a room not cleaned since the last guest left, with no word (now it says so and asks); blocked check-out says what to do | P1 | S | – | [x] |
| T99 | Long internet outage end to end: the desk works offline, the hotel PC restarts while offline, the line flaps while changes are sent, and the owner then sees exactly the hotel PC's bookings and money, nothing doubled | P1 | S | – | [x] |
| T100 | The load tool works again (its sign-up predated T70); a repeatable staging-only capacity test; 1,000 hotels on one core: 17% CPU, booking p95 19 ms, 912 MB. Memory per hotel is the limit. Phase 2 report | P1 | S | – | [x] |
| T101 | (called T92 in its code) Publish every eligible photo at once; unpublish and undo with a record of each photo; more kinds of photo, better covers, copies and damaged files found; photos moved to the right hotel; a gallery for guests | P1 | L | T89 | [x] |
| T102 | No guest into a room that isn't clean: the desk picks another room, records the guest as here and waiting, or a manager allows it with a PIN and a reason kept in the activity log. Walk-ins, bookings, groups and room moves; the bell rings when the room is ready | P0 | M | T98 | [x] |
| T103 | False "power on with no guest" alarms: a check of the devices during the two minutes before a room's power goes off after check-out, or as cleaning power ends, told the owner someone had switched it on | P0 | S | – | [x] |
| T104 | The VPS closes a hotel's database when nobody is using it (20 seconds after it was only read, 5 minutes after it was written to; how many may be open follows the memory, HMS_OPEN_HOTELS) and shows it in the console; loops that opened every hotel each minute no longer do; a capacity test with the real driver on GitHub's machines | P0 | M | T100 | [x] |
| T105 | Every long list reaches its oldest row, one page at a time from the server: guests and their stays, groups, invoices, expenses (the accountant's download stopped at 2,000), shifts, stock movements and requests, repairs, closed orders by day, closed days, cars, power incidents | P1 | M | T95 | [x] |
| T106 | Every change in the staff app is saved once: goods received, expenses, repairs and cleaning supplies were doubled by a second press, or by trying again after weak Wi-Fi lost the answer; a whole working day, every department, run in a browser with every figure checked (`tools/uicheck/workday.py`) | P0 | M | – | [x] |
| T107 | Ready for Google Search Console: schema.org data on every public page in the site map (FAQPage for questions, ContactPage, breadcrumbs), www.ghms.ng redirects to ghms.ng, and a test that every site-map address opens, may be indexed and names itself as canonical. docs/search-console.md | P1 | S | – | [x] |
| T108 | The work list on the owner's and front desk's home screens keeps dates and states on one line on a computer | P2 | S | T87 | [x] |
| T109 | Hotels near me: location that works on weak phones and says what is wrong when it can’t, every hotel in true order of distance whether or not it takes bookings, the road to directory hotels, hotels without a checked position listed by address and never with a distance, and a console screen for how many hotels have a position, with name-and-street proposals from our own map. **Left for the owner:** read the map and approve positions on the live console (none was approved on 20 Dec), and try it on a real iPhone and Android phone | P1 | L | T90 | [x] |
| T110 | Share to WhatsApp: any hotel with its map link, and the visitor's own location, in one tap | P2 | S | T109 | [x] |
| T111 | Hotel positions from our own copy of OpenStreetMap: a searchable index made once from the Nigeria extract, a resumable run with workers, classes from high-confidence match to conflict, applied as candidate pins only (copy first, trial, take back), review in batches in the hotel checker, Pilot of 200 hotels still to be run and checked by hand. docs/locate.md | P1 | L | T90 | [~] |
| T112 | The home page's big picture slides through the hotels near the visitor, with distance only where the position is approved; never a hotel from elsewhere | P2 | S | T109 | [x] |
| T113 | A clean home page on phones: search and the location button at the top, the hotels near the visitor right below; the position made exact to about 20 m by the satellites | P1 | S | T112 | [x] |
| T114 | A calm, clear wait while the phone finds the visitor: the pin gently bounces, the picture shimmers with “Finding hotels near you…”, and the slides stay in view when they come | P2 | S | T113 | [x] |
| T115 | A tidier home page at every width: 56 px between sections on a computer and 40 on a phone (no empty band above the footer), search across the whole picture on a tablet, four destinations a row from 600 px with equal heights, hotel features on one line, a quieter “Directory listing”, a shorter picture on phones, three footer columns on a tablet. Speed unchanged | P2 | S | T113 | [x] |
| T116 | Sign-up checks chosen by the platform admin (SMS, email or both); codes by email; password reset by email when SMS is off; a cover photo during sign-up; a map pin made exact by the phone's satellites. **Left for the owner:** set up email in Integrations before choosing email, and send yourself a real sign-up email | P0 | M | T70 | [x] |
| T117 | Emails that arrive and read well: every email has a text part and a clean HTML part (big sign-up code, a button for links, a table for booking facts, the QR inside), the mail server is greeted by our domain instead of "localhost", and a failure says which step the mail server refused (address, password, sender, recipient) in the log and in the admin's email test. | P0 | S | T116 | [x] |
| T118 | Choose how the platform sends email in Integrations: Gmail account, Google Workspace, Microsoft 365, Zoho, a sending service (Brevo, SendGrid, Mailgun, Postmark) or any mail server of your own (custom SMTP). Each way checks what it needs: a Gmail account must send from its own address (Gmail blocks anything else, 550 5.7.30), Workspace and the others from their own domain; a custom server must be a public one. "Check what Gmail checks" looks up SPF, DKIM and DMARC for the From domain. | P0 | S | T117 | [x] |
| T119 | Shorter web addresses to pick at sign-up: under the address box, up to six free ones made from the hotel's name (without "hotel", the first name shortened, first and last words, with a hyphen, initials, with the town). Only free, allowed addresses are shown; a tap fills the box. | P1 | S | T65 | [x] |
| T120 | Pin a hotel from its address at sign-up: the address step now comes first, and the pin step finds the hotel from it (our own map index first, then OpenStreetMap's address search, one search a second, only for proved sign-ups) and places the pin to start, saying how exact it is (the place, the street, or only the area to look at). Any Google Maps link works: short maps.app.goo.gl links, place links, the 6°27'35.4"N form and plain numbers. | P1 | S | T119 | [x] |
| T121 | Several photos at sign-up and in the dashboard, made smaller on the phone first. Fixes "the request is too large" on the sign-up photo step (the site-wide 1 MB limit stopped phone photos). Up to 6 photos at sign-up (the first is the cover, the rest become photos of the hotel); a new "Photos of the hotel" section in the dashboard (up to 12) that opens the gallery on the hotel's page. Every upload is shrunk in the browser to a 1600 px JPEG before it is sent. WebP waits for the owner's decision on a new dependency. | P1 | S | T116 | [x] |
| T122 | A cleaner sign-up. It is now a page of its own: a quiet header ("Already have a hotel? Log in") and footer, with no site menu or phone tab bar (the tab bar hid the Next button on a phone). On a computer, the steps are listed beside the form with ticks, plus a small preview of the hotel page as it fills in. On a phone, the Back and Next buttons stay at the bottom of the screen. Also: one Back button instead of two, large spaced code boxes, plainer step names, and a review page grouped into Hotel, Owner, Location and Photos. The password reset page uses the same look. | P1 | S | T121 | [x] |
| T123 | The same picture only once per hotel. Each photo gets a fingerprint of what it shows (not its file), so a copy that was resized, saved again or sent as PNG is still recognised. The dashboard refuses it and says where the photo already is (the cover, Photos of the hotel or a room); the sign-up adds it once and says so, also when it is chosen twice in one go. Older photos get their fingerprint from their small file the next time the hotel adds one. Different hotels may use the same picture. | P1 | S | T121 | [x] |
| T124 | A professional hotel page: a fuller banner (area, town and state; the review average once there are three reviews; buttons to see rooms, WhatsApp and call), the dates in a card under it, a photo mosaic (one big, four small, "See all N photos") in place of the moving strip, amenities with ticks, room cards with the photo beside the details and the price, a contact card beside them on a computer, "Book directly" points only when online booking is open, and "Rooms and prices are coming soon" with a phone link in place of "No rooms are listed yet". The address falls back to the sign-up address. No script; the page stays under 50 KB. | P1 | S | T67 | [x] |
| T125 | News and notices from each hotel. The owner's announcements become posts with a kind (News, Offer, Notice), an optional photo and "Show at the top of the page". The hotel's page shows them as cards under "News from the hotel" (up to 6, newest first); an urgent one, such as "We are closed on 25 December", also shows in a band over the banner. | P1 | S | T66, T124 | [x] |
| T126 | Fully booked dates. When a room type is sold out for the chosen dates, its card says when it is free again, with a link to those dates; when every room is sold out, a box says so and offers the first free night. A guest can tap "Tell me on Telegram": the platform's bot records the wait (from its start code, so the page stores nothing) and messages them once, with the booking link, when a room is free for those dates. Nothing is held for them. /stop ends their waits; waits end when the dates pass. | P1 | M | T124 | [x] |
| T127 | Photo labels. The owner says what each photo of the hotel shows (Frontage, Reception, Lobby, Room, Pool, Restaurant and so on). Guests see it as the caption, and the hotel's page shows the frontage first, then the others in that order. | P2 | S | T121 | [x] |
| T128 | A premium look across the product ("Night desk"): a deep navy sidebar, cool white pages and brass for what needs a second look. The sales page for hotels is rebuilt (a night hero with the app on two phones and the "Internet off" light, a tour of real screens, everything included, the plan, questions). The owner dashboard becomes an app like the staff app: the sidebar on a computer, an app bar and a floating tab bar on a phone, and today's figures in one navy panel. The staff app, sign-in screens and hotel pages pick up the same look; hotel pages get a floating Call, WhatsApp and Book bar on phones. | P1 | L | T124 | [x] |
| T129 | Speed pass. The owner dashboard is served like the staff app: every script and style asked for by its fingerprint and kept for a year, sent compressed, and the page answers "not changed" (304) on a repeat visit, so a return visit downloads almost nothing; its scripts are deferred so the page draws first. Fonts are kept for a year. The home page fetches the shared stylesheet in the background, so the sign-up, the sales page and search open faster after it. | P1 | S | T128 | [x] |
| T130 | Passwords. "Reset password" at a hotel's own address (e.g. dannywhite.ghms.ng/signup/reset) showed "Page not found": the reset is the platform's, so a hotel's address now sends /signup and /signup/… there. The owner changes their own password in the dashboard (Settings), which signs out every other session. For a hotel with no hotel computer, the owner sets a temporary password for any staff login, the admin's too, confirmed with their own password; the person must choose their own at next sign-in, and it goes in the activity log. A hotel computer keeps staff passwords at the hotel, so there an admin does it there. The staff login says what to do when a password is forgotten. | P0 | S | T65 | [x] |
| T131 | The daily register for the Police and the DSS as a clean PDF. Guest register → "Daily register for the Police and DSS": pick a night and download a PDF of every guest lodged that night. Page 1 has the hotel's name, logo, address and phone, a summary (rooms occupied, guests, arrivals, non-Nigerians, details missing) and a table (room, name, nationality, ID, phone, address, from and to, purpose, vehicle, dates). Appendix A has each guest's full details, Appendix B the required details still missing, and the last page a place for the manager's name, signature, date and the hotel stamp. Arrivals between two dates download the same way. Made by the hotel's own server with a small PDF writer (internal/pdfdoc, standard library only), so it works offline; recorded in the activity log. | P1 | M | T41 | [x] |
| T132 | Registers that show they are genuine. Every register PDF gets a code (10 letters and digits) and a fingerprint of what it lists, recorded at the hotel (register_prints, replicated). At the foot of every page: a QR code to the hotel's address on ghms.ng (/v/<code>), the code and fingerprint in words, an engraved wave pattern and borders of micro-text (2.4 pt, with the hotel, the night and the code) that break up on a photocopy. The check page says whether the register is genuine and shows the hotel, the night, when and by whom it was made, the number of guests and the fingerprint, and no guest's details. A register printed offline at a hotel computer can be checked once the internet is back. | P1 | S | T131 | [x] |
| T133 | Accounts: a double-entry journal worked out from bills, bar orders, expenses and shifts; trial balance checked against the reports; account names; export to QuickBooks Online (CSV) and Desktop (IIF) with no day sent twice, and corrections for what changes later. **Left for the owner:** import one real export into a QuickBooks test company with the accountant. Not built: stock on hand and cost of sales, supplier bills, opening balances, the owner dashboard | P1 | L | T20 | [x] |
| T134 | Build with a Go version that still gets security fixes: 1.24 stopped getting them in February 2026, and the server was on 1.24.7, without later fixes such as one where a crafted form can use up memory. Now 1.27.5 on the server and the latest 1.27 in GitHub's checks and releases | P0 | S | — | [x] |
| T135 | Leftovers from the closed speed pull request #70, if wanted: a cap on the kitchen board, one idle connection per VPS copy, and its speedcheck and bighotel tools **30 Dec:** the boards look up only what they show (34 to 119 ms before, 0.03 ms now with 100,000 old orders); no cap, so no forgotten ticket is hidden. [Evidence](docs/agent2-core-reliability-completion.md) | P2 | S | – | [ ] |
| T136 | Every hotel in the guide offered to Google, also those known only by name and town (a super admin can keep those back in Google and adverts); robots.txt no longer blocks the claim and stop pages, which say noindex, so they stop showing as "Blocked by robots.txt"; claim links are nofollow; each hotel's own address answers robots.txt with the site map; a newly registered hotel's own address is in the site map from sign-up and sent to IndexNow; docs/seo.md explains each Search Console reason | P1 | S | – | [x] |
| T137 | Hospitality jobs on ghms.ng/jobs (owner's request, 25 Dec): registered hotels post jobs from the owner dashboard (Jobs tab) with town, pay and a number to call; anyone applies with a short form (no CVs) or calls; the hotel sees applications, with a Telegram alert; people looking for work post the job they want, state and town after an SMS code; the public sees their first name only, registered hotels see the phone (Find staff); a super admin can take a post down (Hotel jobs); jobs band on the home page, Jobs in the menu, JobPosting data for Google's job search, privacy page updated; posts deleted after 60 days, applications after six months | P1 | M | – | [x] |
| T138 | A new ghms.ng logo (owner's request, 25 Dec): a G with a lit doorway inside it, chosen by the owner, in the navy and brass of the product, readable at 16 px. On every platform page, the staff app, owner dashboard, console, phone icons and browser tabs; drawn by `cmd/icons` | P2 | S | T76 | [x] |
| T139 | Mistakes the first real position pilot showed (25 Dec): hotels in Abuja placed in Suleja, whose old name is Abuja; streets of the same name in another part of the city; a second street in the address taken for the hotel's own; streets missed because of "Address:", "Link Road", block numbers, Hwy or an old name. **Left for the owner:** run the 200-hotel pilot again and check its sample on the map | P1 | S | T111 | [~] |
| T140 | From the free pinning study (25 Dec): `hms locate compare` puts Overture Places, a free second list of places, beside a finished run and changes nothing; no directions, shared point or search-engine position for a pin that is right only to the street. **Left for the owner:** run it on the pilot's 200 hotels, check the file, and decide whether to use the source (licences in docs/locate.md). Not built: state boundaries, Geoapify | P2 | S | T139 | [~] |
| T141 | Overture Places as a second source of proposed positions (`hms locate overture`): a run of its own, tried, applied and taken back like the others; only fits by name and street or phone; the person approving says whether they saw the building or only the street. **Left for the owner:** check the pilot's 17 on the satellite view, then all hotels; the licences (docs/locate.md) | P1 | M | T140 | [~] |
| T142 | Every public directory hotel on the map (owner's request, 25 Dec): far out a number on each state with all its hotels, closer in a number on each town or part of town with those that have no checked position, each opening its list. Never a pin for a place nobody checked; hotels whose town our map doesn't have are counted on their state and said so. The review screen no longer says "Approved" when a position was refused | P1 | S | T141 | [~] |
| T143 | "Needs a closer look": hotels Overture Places has only by name, or at several places, as proposals in a list of their own, checked one by one (25 Dec: 1,185 and 214 of 10,935) | P1 | S | T141 | [~] |
| T144 | A link a listed hotel opens at its gate to send its exact place: made in the record, sent by a person (WhatsApp or copied), works once for 14 days, and waits for approval as "Sent by the hotel" #195: the page says how the pin was placed (phone fix and accuracy, by hand, typed, search) as evidence; used up conditionally in the same transaction. | P1 | S | T143 | [~] |
| T145 | Pin desk: one hotel at a time beside our own map, big towns first, never the same one for two people; the person taps the spot, says how they know, and it is on the map; what can't be placed is put aside for two months | P1 | M | T144 | [~] |
| T146 | The Map positions screen seemed to load for ever once 3,000 positions waited: one query looked them all up again for each of 10,935 hotels (11 s here, more on the VPS). Now 0.04 s. The same for the records list's "waiting" filters. A console screen without an answer says so after 45 seconds Measured 30 Dec at 11,000 and 20,000 hotels (#195, TestMapConsoleSpeed): p95 under 200 ms with the test driver; run once on the VPS. | P0 | S | T111 | [~] |
| T147 | The home page keeps the hotels it found near the visitor, in that browser tab only: a refresh shows them at once and looks again only when the device has moved more than half a kilometre (and more than its position can be wrong). After 10 minutes prices are fetched again without a sign of it | P1 | S | T109 | [x] |
| T148 | One outcome for every hotel on its way to the map: approved to the building or street, waiting for a person, no street address, nothing proposed, or needing an audit. The numbers add up for the country and each state (hotels without a state have a row), each opens its list, and the way left to 4,000 buildings is shown. The Map positions screen had counted a hotel once for each class it waited in, and approved hotels still waited in their state | P1 | S | T145 | [x] |
| T149 | Safe review of positions: every check and the change in one step, so two people can't both decide; a decision from an old screen is refused; one position for a hotel at a time; the reviewer says for each hotel whether they saw the building or the street; an approved position changes only as a correction with a reason, and the history keeps what was there; what the source said is kept beside the reviewer's note | P1 | S | T148 | [x] |
| T150 | A cleaner, stronger home page: the hotel at night with the search as the one bright thing, the real size of the directory under it, destinations as pictures, states as a quiet list, and the owners' panel before the jobs. Same family as the sales and jobs pages | P1 | S | T72, T128 | [x] |
| T151 | Ready for a promotion before SMS is: job seekers confirm an email while SMS isn't set up (their number is marked as not checked, and nobody can change another person's post), sign-up no longer locks out people who share a phone network's address, and the pages say email when sign-up uses email | P0 | S | T116, T137 | [x] |
| T153 | Directory pages that answer more searches: lists by one facility ("Hotels with a swimming pool in Lagos") offered from 6 hotels, linked from state and town pages; answers from our own numbers; a short description of each listed hotel; tidy names and facilities; neighbours from the right town. Only what we hold (docs/seo.md) | P1 | S | T78, T136 | [x] |
| T154 | Every job told to search engines at once: Google's Indexing API (service account key pasted in Admin → Integrations → Google job search, kept sealed) gets each new or changed job as updated and each closed or ended one as deleted, within a minute, under Google's 200 a day; IndexNow (Bing and others) gets them too; a closed job's page answers 410 Gone; the admin sees how many were told today and any refusal; and from a crawl simulation of 3,000 hotels: the directory turned Googlebot away after 90 pages a minute (97% of pages answered 429), so a search engine confirmed by looking its address up both ways (googlebot.com, google.com, search.msn.com) may read 1,200 a minute, others keep 90; hotel titles keep within what Google shows | P1 | S | T137 | [x] |
| T155 | The console's lists and searches stay quick at 11,000 hotels: SQLite is told once a day how many rows share a value, positions to check start from the positions, every list says how many rows it has, takes 10, 25 or 50 rows, opens at any page and fetches the next page ahead | P1 | S | T88, T146 | [x] |
| T156 | Private Telegram hotel desk, staff and sign-up screens, optional phone codes, owner summaries and schedules | P1 | M | T30, T116, T126 | [x] |
| T157 | Fixes from the crawl simulation (27 Dec): facilities written several ways show once by one name ("Bar" and "Bar/lounge", "Restaurant" and "Restaurants", "24 Hours Electricity" and "Power backup"; a pool table stays a pool table); two published hotels of one name in one town get their street in the title; long titles drop the state before the town; with Cloudflare's proxy on, each visitor keeps their own address (CF-Connecting-IP, believed only from Cloudflare's published addresses) | P1 | S | – | [x] |
| T158 | Help centre at `/help`: six short guides for guests, hotels and people looking for hotel work, a picture of the real screen with a ring at every step, print or save as PDF, linked from the foot of every page. `tools/uicheck/handbook.py` takes the pictures again | P1 | M | T137, T116 | [x] |
| T159 | [Guest checkout, party size, search choices and reliable owner figures](docs/ghms-engineering-2026-12-27.md) — cashier concurrency fixed, pilot pending **30 Dec:** races between two programs on one database tested. [Evidence](docs/agent2-core-reliability-completion.md) | P0 | M | T09 for live checks | [ ] |
| T160 | [Several rooms in one online booking](docs/ghms-phase2-sprint1.md): 2 to 5 rooms of any kinds, guests set for each, one total, one code (`GR-…`) and one payment; the hotel's own system holds all the rooms or none. An older hotel PC refuses in plain words until it is updated. Bank transfer is not offered for several rooms yet | P0 | L | T64, T159 | [x] |
| T162 | [Search by the guest's dates](docs/ghms-phase2-sprint2.md): results say who has a room free for the dates, guests and number of rooms, put them first and sold out hotels last with their next free day, and leave out hotels whose rooms can't sleep the party. Kept in memory; a search opens no hotel database, and the hotel still confirms | P0 | L | T160 | [x] |
| T163 | Drop-down lists in the site's own design on every public page (Chrome, Edge and Opera on a computer; phones keep their own list), and a jobs page that starts people off by kind of work while no job is open, in place of a row of noughts | P2 | S | T150 | [x] |
| T164 | [The full ledger](docs/accounting-engine-roadmap.md), phases 0 to 3 of the accounting brief: over 125 ready-made accounts and the hotel's own, opening balances (typed or from a CSV), journals in plain words with a second person to approve, each account's page with a running balance, profit and loss, balance sheet, cash flow, owner's money and trial balance (screen, CSV, PDF), and closing months. Next: bank statements (phase 4), credit customers, suppliers, stock value | P1 | L | T133 | [x] |
| T178 | The financial statements PDF as a designed document: a front page with the main figures, a page for each statement, notes and signatures. Its own fonts, so ₦ and names like Ọláyẹmí print right | P2 | S | T164 | [x] |
| T161 | Real landmark photos on the "Popular destinations" tiles in place of drawings: ten states so far (Lagos, FCT, Rivers, Oyo, Delta, Ogun, Kano, Enugu, Cross River, Niger), photographers credited under Terms; places with a photo are shown first. The other states keep a drawing until they have a photo | P2 | S | T150 | [x] |
| T165 | Search suggestions float right under the box on the home page and every search, above the dates and guests, never taller than the screen left above a phone's keyboard; on a phone the box moves near the top when tapped so the suggestions show; a state and a town of one name read differently ("Enugu State · Whole state", "Town in Enugu State") | P0 | S | – | [x] |
| T172 | [Non-accounting roadmap](docs/non-accounting-final-roadmap.md): one place for the lanes of the 27 Dec brief, what is proved, what waits on the owner, merge order; backlog statuses checked against main and the duplicate T163 renumbered (search suggestions are T165) | P0 | S | – | [x] |
| T166 | Search says "No hotel here takes online bookings right now" (or has no room on the dates) instead of blaming the spelling, with the same search for hotels to call; a hotel that changed or failed to read is not said free until read again; FAQ answers for date search and several rooms | P0 | S | T162 | [~] |
| T167 | Capacity runs held to 2 cores and 2 GB with no swap in their own cgroup (`capacity/2gb-*` branches), date searches in the load mix, and the load tool's sign-up fixed (it had stopped at the address step, so every capacity run failed) | P0 | S | T104 | [~] |
| T173 | Real 2 GB VPS and 24-hour soak: `tools/loadtest/capacity.sh` on a staging VPS of the size to buy, load from a second machine, 24 h with reconnects and a backup; record p50/p95/p99, memory, files, disk | P0 | M | T167, owner: staging VPS | [ ] |
| T174 | Release sign-off on real machines: staged upgrade and rollback of a signed build on a staging VPS and a Windows 10/11 PC, power cut during update, restore drill with timings (docs/pilot-checklist.md) **30 Dec:** `tools/drill/drill.py` passes on GitHub's Windows and Linux machines; the real machines are left. [Evidence](docs/agent2-core-reliability-completion.md) | P0 | M | T01, owner: machines | [ ] |
| T175 | Map pilot with people: 200 hotels across states and address qualities, reviewed by trusted people; building and street accuracy, wrong pins, unlocated share. T111 and T139–T145 stay [~] until then Tooling ready (#195): hms locate pilot-sample / pilot-report and docs/map-pilot.md; waits for the owner's reviewers. | P1 | M | T145, owner: reviewers | [~] |
| T185 | [Room billing](docs/room-billing.md) from the console: a lower price after so many rooms, a year at once, longer free time for the first hotels, one hotel's own price, the most rooms of the month counted, trying prices before saving, bills paid by transfer; lost payments found again, never a second charge while one is unknown, reminders that can't hold up bills; 14 months with 1,000 hotels and 30,000 rooms checked to the kobo. **Needs owner:** the prices to save | P0 | M | T04 | [~] |
| T196 | A wrong "same hotel" in the directory can be taken back; the address of the one put away leads to the one kept | P2 | S | T175 | [~] |
| T195 | What guests mention most, in their words; a removed review can come back; the guest may ask once for a second look (`HMS_REVIEW_APPEALS`, off) | P1 | S | T189 | [~] |
| T194 | Hotels answer what guests ask before booking, dated, on their page, when comparing and in search; unknown is never a no | P1 | M | T191 | [~] |
| T193 | Guests' requests: who has it, urgent ones first, whether the message went out, long conversations, how long words are kept (`HMS_HELP_KEEP_DAYS`, off) | P1 | S | T190 | [~] |
| T197 | A replaced private link stays dead on every page; links can end some days after check-out (`HMS_LINK_DAYS`, off); a lost link by email | P0 | S | T190 | [~] |
| T191 | Compare two to four hotels side by side for the same dates and party, from the search results, without JavaScript; what isn't known says so | P1 | M | T162 | [~] |
| T190 | The front desk answers guests' requests in the staff app, on hotels with and without a hotel PC; a booking's private link can be replaced when it went to the wrong person | P0 | M | T188 | [~] |
| T189 | Reviews: invitations that can't be lost, six parts of a stay, how ratings are spread, a page with all of them, and reporting one to a person. State of every guest-facing gap: [gap register](docs/guest-experience-gap-register.md). | P1 | M | T188 | [~] |
| T188 | Guests help themselves: help requests on the private booking page, answered from the owner dashboard, passed to ghms.ng support only when the guest asks because the hotel is late; the booking page tells the true status and what is owed back; lost booking codes texted to the number on the booking. **Needs owner:** who answers for ghms.ng, and how long requests are kept | P0 | M |  | [~] |
| T198 | Cash shifts: each payment is given its shift when it is taken, never worked out from the time; payments voided after the count stay on the handover, marked; a list of money taken with no shift open | P0 | S | T16 | [~] |
| T200 | Bank statements checked against the books and kept: read a CSV, match lines with payments, orders, expenses and journals, finish only when the balances are explained; never posts. Left: real files from Nigerian banks, an accountant's check, ageing of what companies owe | P0 | M | T164 | [~] |
| T199 | Accounts open faster when months are left open: past orders are added up by the database, held to the same kobo as reading each one. Real driver: closing screen 2.0 s to 1.3 s, a month with three open years 1.9 s to 1.1 s. Left: the VPS itself | P1 | S | T164 | [~] |
| T230 | The platform console looks and moves like the rest of the product: nine areas instead of a list of 38 screens, Ctrl K to go to any screen, hotel or payment, what needs a person first, light and dark; an open record's form is no longer empty; [evidence](docs/console-pinnacle-evidence.md). Left: Safari, Firefox, a screen reader, real phones, watching real operators | P1 | L | T88 | [~] |
| T220 | Map audit (Agent 4): "at least 99% of exact positions are right" can be said only from a finished audit in the console, drawn by chance, looked at by two or three independent people, and it ends by itself; a position stops being exact when its hotel's address changes; second checks are blind and start again after a new approval; a list of positions to look at again; every hotel with its grade and source as a file; one hotel's location record no longer reads the whole directory. **Left for the owner:** three independent people, the pilot, then the first audit. No real position has been audited | P0 | M | T149, T175 | [~] |
| T222 | Companies that pay later and suppliers who are paid later, in the same books: a guest's bill charged to a company up to its limit, payments with withholding tax put against bills, credit notes, write-offs, disputes, how late each account is, statements, and every total checked against the books. **Left:** the accountant's word on the entries (docs/finance-pinnacle-decisions.md), a hotel's own use | P0 | L | T164 | [~] |
| T223 | Orders to suppliers matched to deliveries and bills, an equipment list whose depreciation is worked out each month, budgets beside the actual figures, and a manager's decision on cash over or short. **Left:** the accountant sets how long equipment lasts | P1 | L | T222 | [~] |
| T225 | What the store holds in money, for comparison only: a signed count, each delivery at its own cost, the average as goods leave, items that can't be valued named and left out, and what profit would be beside today's books; goods that came without a bill at any day; [evidence](docs/finance-final-gap-closure.md). **Left:** a real count at a hotel, the accountant's answers; posting in the books isn't built until both are there | P1 | L | T223 | [~] |
| T226 | Profit by department that always adds up to the books: approved rules from a month on, shared costs by income or apart, what no rule covers on its own line, planned beside actual. **Left:** the hotel's own sharing rules, approved; several hotels in one report needs an owner's design first | P1 | M | T164 | [~] |
| T227 | A month's salaries by department as one journal, typed or from a file of totals, no names and no rates; company and supplier statements as PDF. **Left:** the accountant checks the accounts used | P1 | S | T164 | [~] |
| T235 | Accounts easier to use: six groups instead of fifteen tabs, a list of what waits for each person, an address for every page so Back works, three set-up steps for stock value, bars beside each department's profit, and cards instead of wide tables on a phone. **Left:** watching a manager and an accountant use it on their own phones | P1 | M | T226 | [~] |
| T236 | The weakest staff screens put right: Stock opens on the goods with what departments ask for on top; Room power opens on the rooms, with its technical set-up apart; Setup is one list on a phone and its forms open when asked for; lists become cards on a phone (`x-cards`) in Stock, Room power, Setup, Cleaning, Expenses, Cash shift, Guest register and Invoices; an expense needs four fields; rows open from the keyboard. **Left:** staff using them on their own phones | P1 | M | T53 | [~] |
| T237 | Reports never hold up the front desk: everything that only reads opens to read (`h.reading`), at most three reports at once for a hotel, sales found by day with new indexes (0048), one page of tax bills and six search answers instead of all; plain words for void, outlet, occupancy and CSV; a failure says what to do next. **Left:** speed on a real hotel PC with years of records | P0 | M | T199 | [~] |
| T238 | Reports and the guest's bill are cards on a phone, down to 320 px: no table is pushed sideways on any staff screen; the bill's last line says what is left to pay or give back; `screens.py` really checks sideways lists and access faults (a comment hid both). **Left:** staff using them on their own phones | P1 | S | T236 | [~] |
| T221 | Owner alerts wait in the database, not in memory: a restart or hours without Telegram loses none, one hotel's flood or slow chat never holds up another's, and an outage is told once and ended once even if the VPS restarted in between. Hotels take turns in the guest message queue too. **Left:** a real Telegram bot under load; whether a person read it can't be known | P0 | S | T29 | [~] |
| T201 | A refund is never more than the guest paid, however many desks try at once; a payment can't be voided under a refund; a repeated request with another amount is refused | P0 | S | – | [~] |
| T192 | Guests' online payments: ask Paystack about a checkout nobody told us of, confirm a room only when the hotel's own account got the exact amount, and follow a refund until the bill or Paystack shows it. Nothing moves money. **Needs owner:** one small real payment and refund; who may send refunds from ghms.ng's Paystack account | P0 | M | T04 | [~] |
| T210 | Search reads a whole sentence (dates, people, rooms, budget, facilities, Pidgin, a town in the wrong state), never makes up a date, and says why each hotel is shown; `hms search coverage` and `doubts` show what the directory lacks; [evidence](docs/agent3-discovery-completion.md). Left: 300 searches by people, the real directory's numbers, landmarks by distance (Agent 4), Safari, Firefox, screen reader, real phones | P0 | L | T187 | [~] |
| T232 | The hotel map and the map screens of the console answer faster: positions and totals kept in memory until the directory changes, one question for a view, marks that stay aren't drawn again; street-only pins look different, a scale, and the hotels closest to a landmark; [evidence](docs/map-speed-t232.md). Left: real phones and networks, Safari, Firefox, pin desk and second check with 100,000 hotels | P1 | M | T142 | [~] |
| T233 | What the directory really knows, by state, town and LGA, with lists of what to put right; a rounded, shared or area-centre position is never called the building; street names written many ways; "for 10,000 naira" is money; search judged by people's own questions; [evidence](docs/discovery-map-final-evidence.md). **Needs people:** the 200-hotel pilot, the audit of 299 positions, 300 questions, real phones | P0 | L | T220, T232 | [~] |
| T234 | After looking at the live map: the place finder understands other spellings, leaves out places called just "Market", and lists hotels by address where none has a checked position; a list of work for hotels that share one address. **Needs people:** the first checked positions (pin desk) | P0 | S | T233 | [~] |
| T238 | Guest pages, after an audit against the owner's 20-phase brief: `/hotels/lagos`, `/hotels/port-harcourt` and `/hotels/near/abuja-airport` were 404 and now lead on; the results page no longer jumps as it loads (0.3 to 0.6 before, 0.01 or less now); Home, Explore, Map, Saved, Account on a phone; less data and clearing what a phone keeps; dates in the site map's index; size limits held by a test; [evidence and the audit](docs/guest-doors-t238.md). **Left:** the live site after the update, Safari, Firefox, real phones; what the audit lists for the owner | P1 | M | T224 | [~] |
| T239 | A hotel's social links: the owner fills in up to ten (Facebook to Telegram) under Settings, and guests see them under "Follow us" on the hotel's own page. The owner's Settings are grouped rows that open on a click and show their state. **Left:** whether each page really is the hotel's is not checked: the owner has a link to look | P2 | S | T26 | [~] |
| T240 | A Windows setup file for hotels, downloaded from ghms.ng: `GHMS-Setup.exe` installs, connects with one code, updates, repairs and removes, with a message and a way to try again for each failure; made from the same `hms.exe` that is signed; twelve tests and the window itself on a real Windows machine; the download, steps and guide on the owner's pages; the logo on hotels' own addresses. **Left, for the owner:** the signing key, the first release, the server setting, a Windows certificate, and the checks on a real hotel PC (docs/pilot-checklist.md) | P0 | L | T09 | [~] |
| T243 | Phases 1 to 6 of the owner's January brief: a setup or update file that can't be saved never replaces the good one; stock value on a million movements in 22 ms; less memory for each open hotel; the VPS takes in returning hotels' backlogs in turn; slow lines get smaller batches; search reads local government areas, universities and "except"; money work tried with a cut at every write. [What was found](docs/failure-register-t243.md). **Left:** "who is late" on 100,000 open bills is 206 ms against an aim of 100; the 24-hour run on a test server; people checking the map and asking their own questions; files on bills, moving and writing down assets, and paying salaries out are not built; one report for several hotels waits for the owners' yes, posting stock for an accountant | P0 | L | T174, T225 | [~] |
| T241 | Alerts that can be trusted: a guest is never texted again and again or told "sent" when nobody took the message; messages wait out an SMS or email outage; the hotel computer tells the owner when its records don't reach ghms.ng, it has no backup or its disk is nearly full, and when that is over; platform warnings every 5 minutes that survive a restart; stronger limits on tries; the staff app in Firefox and Safari's engine; [failure register](docs/failure-register-t241.md). **Left:** real outages on a real hotel computer, delivery reports from Termii (owner), an outside watcher of ghms.ng (owner), real phones | P0 | M | T221 | [~] |
| T242 | A genuine receipt stays genuine after another payment, a refund, a new logo or the end of the private link: the check page shows what it said then beside what the records say now. Built on the receipts of #238, in #269. **Left:** #238 itself, real 58 and 80 mm printers | P1 | S | T73 | [~] |
| T244 | A listed hotel that can't be booked online is no dead end: dates once, a ready message by WhatsApp or SMS from the guest's own phone, and hotels close by with a room that can be booked now; how often guests ask is counted. **Left:** real guests and real hotels; whether ghms.ng should pass requests on itself (owner: cost, staff, consent) | P1 | S | T162 | [~] |
| T245 | Room power anybody can use (#272): each room in words with the reason, one tap to switch it, a reason and a time, "Done" only when the switch confirmed; cleaning power with more time and finished; equipment that must always stay on; one dead switch holds up nobody; one message when the whole site is dark; electricity by day, week and month with its cost; permissions reach open screens; [failure register and measurements](docs/failure-register-272.md). **Left:** real switches in one empty room with an electrician, an independent mains meter, figures compared with a real meter | P1 | M | T31, T32 | [~] |
| T246 | The Contact page fits one screen on a computer: topics to tap and a question box on the left, WhatsApp, phone, email and the message form on the right. On a phone WhatsApp and Message come first, then the topics. Hotel searches keep everything they could do | P2 | S | T70 | [x] |
| T248 | A directory hotel's page on a phone: its two buttons take the tab bar's place in one slim row, the top bar scrolls away, a round Back button stays and returns to the same place in the list, and "Look for its number" is "Contact the hotel" (it opens the hotel on Google Maps) | P2 | S | T224 | [x] |
| T249 | Search reads more of how people talk: "50k and above" is at least, not at most; "Benin 25k", amounts in words, "not pass 15k", "for the weekend", "3 of us", "two couples", common slips; a filter says "Under ₦30,000" as asked. [Results](docs/experience-audit-t249.md) | P1 | S | T243 | [x] |
| T250 | Every public page and every part of the owner's dashboard at seven sizes: no text under 14 px, every button at least 44 px, readable colours, nothing jumps; checked on GitHub by `tools/uicheck/guest_pages.py` | P1 | S | T249 | [x] |
| T251 | The first page of a visit from Google or WhatsApp carries its styles, so it shows about 0.1 to 0.95 s sooner on a slow phone | P2 | S | T250 | [x] |
| T253 | The Windows setup file looks and behaves like a product: a system check in plain words before anything changes, three steps, real progress, a phone code on the last page, and an icon on the desktop with the hotel's own name and initials. The sign-in comes alive once and then rests. [Results](docs/windows-setup-t253.md) | P1 | M | T240 | [x] |
| T252 | Places across Nigeria in hotel search (#278): a town, village, neighbourhood, junction or airport the map knows is recognised even where we list no hotel, with its state and the closest towns that have hotels; a real place is never swapped for another that is spelt nearly the same; the pool and the price asked for stay when the guest taps Near me; a position too rough or too old ranks no hotel. [Measurements and limits](docs/geographic-discovery-278.md). Live since 2 January 2027. **Left:** real phones, hotels with a checked position in more towns | P1 | M | T187, T224 | [~] |
| T224 | Easier for a first-time guest: "Did you mean Ikeja?", hotels near an airport or mall by checked distance, a map on search results, Lagos and Abuja first, the first hotel higher on a phone, plain words, and a next step on every hotel page. Left: most hotels have no checked position or phone number yet, so distance and calling reach few of them; photos nobody has labelled can still put a bathroom first; the same searches tried by people on real phones | P0 | M | T210 | [~] |
| T187 | Hotel search that reads the question: places ("hotels in Aba" is Aba, not Aba Road), facilities in words, slips, one name in several towns (asked, not guessed), the exact name first; free rooms never shown from an old copy; [standard](docs/discovery-quality-standard.md), [evidence](docs/agentC-discovery-completion.md). Left: the sealed test on the real directory and on people's own words, real phones, 24 hours | P0 | L | T166 | [~] |
| T186 | Staff app without detours: one box that finds and does ("out 204", "pay ada"), rooms that act where you tap them, floors and money owed on the room board, a "Next" card on Home; the room panel no longer opens behind the top bar | P1 | M | T53, T87 | [~] |
| T182 | Home search on one line (place, Near me, Search) with a small "Add dates and guests" button that opens the rest, also when the place is tapped; open again when the browser brings back typed dates; all of it without JavaScript. The choose-your-area box had white words on its light panel | P0 | S | T181 | [~] |
| T181 | Home page: "Finding hotels near you" pill readable (it was white on white); nearby hotels found by themselves (asked once per tab as the page opens, at once after an earlier yes, a plain line on turning location on after a no); hotels rise into place | P0 | S | T109, T147 | [~] |
| T177 | How many hotel databases the VPS keeps open follows a container's or systemd service's memory limit, not the whole machine's (found by the 2 GB runs of T167) | P1 | S | T104 | [~] |
| T176 | Change room during a stay (T64 rest): [design](docs/change-room-design.md) written; scenario tests come with the code; the bill side waits for the accounting work and the owner **Built 30 Dec:** move from a date, one bill, the desk chooses the price of the nights after it; rules, calendar, search, board, Home, replication and tests. Printed bills and invoices name both rooms, and Accounts credit each room type with its own nights. Left: a hotel's own check (T09). | P2 | M | T64, accounting | [~] |

**Overlaps.** These groups touch the same files, so don't run tasks in the
same group at the same time:

- **Bookings:** T10, T11, T17. All of them change `bookings.go`.
- **Point of sale:** T22 and T23. Both change `pos.go` and the POS screens.
- **Staff permissions:** T15 and T16. Both change roles and `staffapi.with`.
- **Power:** T31, T32 and T33. All of them change `edge/power.go`.
- **Messages from the hotel:** T28, T29 and T30. Both T29 and T30 build on T28.

**Owner decisions.** Six product choices are settled in
[docs/decisions.md](docs/decisions.md). Keep them when you build on the same
code:

- **T16 (cashier close-out) and T22/T23 (bar extras, room service):** a bill
  line from a closed day can't be voided; correct it today. Bar and
  restaurant items on a room bill must keep the order's `ORD-` reference, or
  a tax marked "already included in bar prices" will be added to them again.
- **T21 (main store) and anything that adds a new kind of sale:** decide
  whether it counts as a bar and restaurant sale for that tax, and add a test.
- **T44 (data export):** booking-page photos are in the VPS backup under
  `media/`; an export can take them from the data folder.

---

## P0: before the first paying hotel

### T01: Lock the SQLite dependency, add CI and release builds
- **Outstanding.** Obtain owner approval for the tag and run deploy/check-release.py on each target.
- **Why.** `go.sum` is missing because the driver couldn't be downloaded
  where the code was written. Nothing currently checks pull requests
  automatically.
- **Build.**
  1. Run `go get modernc.org/sqlite && go mod tidy` and commit `go.mod` and
     `go.sum`.
  2. Add `.github/workflows/ci.yml` that runs `gofmt -l`, `go vet` and
     `go test -race ./...` on every pull request, using Go 1.24 and the
     modernc driver (no `-tags devsqlite`).
  3. Add `release.yml`: when a `v*` tag is pushed, build `hms` for
     linux/amd64 and linux/arm64, and `hms.exe` for windows/amd64, and attach
     them to a GitHub release with SHA-256 checksums.
- **Done when.** CI is green on `main`, a test tag produces three binaries,
  and the Windows binary starts `hms edge` on a clean Windows 10 PC.
- **Watch.** Rule 12: no cgo in release builds.

### T02: Load test: 200 hotels on one small VPS
- **Why.** The whole business depends on one cheap VPS carrying about 200
  hotels, and that has never been measured.
- **Build.**
  - Write a tool, `cmd/hmsload` or a test with a build tag, that simulates N
    hotel servers against a real `hms cloud`. Each simulated hotel keeps its
    long poll open, pushes a small batch of changes every minute, and answers
    hold and confirm calls.
  - The same tool also fires public page views and booking attempts.
  - Run it with N = 200 and N = 400, with CPU limited to 1 vCPU and memory to
    2 GB (for example with `docker --cpus 1 -m 2g`).
- **Done when.** A short report goes into `docs/load-test.md` with CPU, RAM,
  open files and slowest response times. Any bottleneck found gets fixed, for
  example idle hotel databases not closing, or goroutines or a mutex growing
  per hotel.
- **Watch.** Rule 13. Set file limits (`ulimit -n`) in `deploy/linux/hms.service`.
- **Done (13 Dec 2026).** See `docs/load-test.md`. Measured with the cgo
  development driver; run `cmd/hmsload` again with `modernc.org/sqlite` once
  T01 is done.

### T03: Platform admin console (super-admin)
- **Why.** You, the platform operator, have no screen to see or manage all
  hotels. The old system's license admin did part of this job.
- **Build.**
  - Add `/admin/`, protected by a separate admin account created with
    `hms cloud -create-admin`, with its password stored hashed in
    `control.db`.
  - **Hotel list:** name, slug, mode, online or offline, last seen, rooms,
    bookings this month and Paystack status.
  - **Actions:** suspend or unsuspend a hotel, reset the owner's login, issue
    a new pairing code, and see the hotel's audit log.
  - **Platform totals:** hotels, bookings, online payments this month, and
    hotels offline for more than 24 hours.
- **Done when.** There are e2e tests for admin login, the list, and
  suspending a hotel. A suspended hotel's public page says booking is
  unavailable, and its hotel server keeps working.
- **Watch.** Rules 2, 11 and 13. Every admin action is written to a new
  `admin_audit` table in `control.db`.
- **Needs owner.** What exactly should "suspend" stop?

### T04: Hotel subscriptions (platform billing)
- **Why.** The old system sold licenses for each machine. On the platform,
  hotels should pay a monthly subscription instead.
- **Build.**
  - Plans are stored in `control.db`. Hotels pay through a Paystack plan,
    either a subscription or a monthly payment link.
  - Each hotel has a state: trial, active, past due or suspended.
  - There is a grace period, with reminders by email, SMS and Telegram to
    the owner.
  - The owner dashboard shows the plan, next payment date and a "pay now"
    button.
  - The admin console (T03) shows every hotel's subscription state.
- **Done when.** E2E tests against the fake Paystack cover the trial running
  out, a payment arriving, a payment failing, the grace period, suspension
  and reactivation.
- **Watch.**
  - Rule 9: subscription webhooks can arrive twice.
  - Rule 1: a hotel that hasn't paid must **never** lose access to its own
    data or its daily operations at the hotel. Only online booking and cloud
    features stop.
- **Needs owner.** Prices, trial length, grace period, and whether to charge
  per room or a flat fee.

### T05: Backups: VPS nightly + hotel PC local
- **Why.** The old system had a "backup now" button, and the Go system has no
  backups at all.
- **Build.**
  - **VPS:** every night, copy `control.db` and every hotel database with
    SQLite `VACUUM INTO` into `backups/YYYY-MM-DD/`. Keep 7 daily and 4
    weekly copies, and optionally upload them to S3-compatible storage
    (`HMS_BACKUP_S3_*`). The upload code must be written with the standard
    library: no AWS SDK, so sign requests with SigV4 by hand.
  - **Hotel PC:** every night, back up to a local folder, plus a "Back up
    now" button in Setup that also lets staff choose a USB drive.
  - Add a restore command, `hms restore -from FILE -data DIR`, that refuses
    to overwrite a folder that already has data.
- **Done when.** Tests show a backup can be restored and its data matches,
  and that old backups are deleted as planned. The README documents restore.
- **Watch.** Backups contain secrets (staff password hashes, device keys),
  so set file permissions to 0600 and document that.

### T06: Staff passwords: change, force change, lockout, sign out everywhere
- **What exists.** An admin can already set a new password when editing a
  staff member.
- **What's missing** (the old system had all of these):
  - staff changing their own password,
  - "must change password at next login" (used after an admin reset and
    after an import),
  - locking an account for 15 minutes after 5 wrong passwords,
  - "sign out everywhere": add a `token_version` column to staff and check it
    on every request, so a password change or a disabled account ends old
    sessions.
- **Done when.** Unit and API tests cover each item, and the UI has a
  "Change password" option under the user's name.
- **Watch.**
  - Rule 5: `token_version` is never added to `replicated`.
  - Rule 11: lockouts are written to the audit log.

### T07: Guest registration details + police/immigration register
- **Why.** Nigerian hotels must record guest identity and show a register
  when the police or immigration ask. The old system had a Guest Registration
  Card and daily, weekly and monthly check-in reports.
- **Build.**
  - Add guest fields:
    - ID type (NIN, passport, driver's licence, voter's card or other),
    - ID number,
    - nationality,
    - address,
    - company.
  - Add booking fields:
    - purpose of visit,
    - arriving from and going to,
    - vehicle plate,
    - number of adults and children.
  - At check-in, the desk is asked to fill in the required fields. The hotel
    chooses which fields are required in Setup.
  - Add a printable **Guest Registration Card** for each booking, and a
    printable **check-in register** for a date range. Make them as HTML
    pages with print CSS, so the browser's "Save as PDF" works. Use no PDF
    library.
  - Map the old system's fields in `internal/importer`.
- **Done when.** There are tests for required fields, the register filtered
  by date, and the import mapping. Printing to A4 fits on the page.
- **Watch.**
  - Rule 4: add the new columns to `replicated`.
  - ID numbers are personal data. Show them only to the desk and admin roles,
    and never put them in SMS, email or Telegram messages.

### T08: Security hardening and tenant-isolation tests
- **Build.**
  - Limit wrong staff logins per IP and per username, on both the hotel
    server and the VPS.
  - Add security headers: CSP with no inline script (move any remaining
    inline JS into files), `X-Frame-Options`, `Referrer-Policy`, and HSTS on
    the VPS.
  - Set size limits on every JSON body.
  - Write an e2e test proving that a staff token from hotel A can't read or
    write anything at hotel B, through any route. Loop over every registered
    route.
  - Write an e2e test proving that the public pages of a hotel never show
    another hotel's data.
  - Prove that pairing codes expire and work only once.
  - Document how to rotate `HMS_SECRET`.
- **Done when.** All of the above is tested, and a short `SECURITY.md`
  explains how to report problems.

### T09: Real-world pilot checks (needs hardware and live accounts)
- **Prepared.** Run `hms doctor` and use [the checklist](docs/pilot-checklist.md). Leave this open until the owner records all results.
- **Why.** Several parts have only been tested against fakes.
- **Checks.** Each check below is short; finish all of them.
  - **Tuya:** switch one real Tuya 3.5 breaker and one 3.3 plug.
  - **Termii:** send a live SMS through a DND-approved sender.
  - **Email:** send a live email through the real SMTP provider.
  - **Paystack:** make one real payment through a test subaccount, including
    the webhook.
  - **Windows:** run `install.ps1` on a real Windows 10/11 PC; it must
    survive a reboot and a power cut.
  - **Import:** import a real dump from the old system.
- **Done when.** Each check is written up in `docs/pilot-checklist.md` with
  its date and result, and every bug found becomes a new task with a test.
- **Needs owner.** Hardware, accounts and a pilot hotel.

---

## P1: matching the old system

### T10: Stay changes: extend, shorten, move room, late check-out, overstay
- **Done** (see the pull request for T10). How it was built, for anyone
  extending it:
  - `ChangeStay` updates the booking's dates, room and room charge in one
    `h.write`. It checks the new room is free (rule 3) and, for a guest
    already in, that no other guest is still checked in there.
  - Every change is kept in the replicated, append-only `stay_changes` table
    and shown on the bill under "Changes to the stay".
  - The room charge itself changes, instead of a separate bill line, so
    occupancy, revenue and room-only taxes stay right.
  - Pricing: `keep`, `list` or `rate`, with a preview mode.
  - Late check-out fee (fixed or a percentage of a night, once per stay)
    and the check-out time are kept in `meta`.
  - Overstays are flagged on Today.

### T11: Group and multi-room bookings
- **Old system:** `multi-room` and `group/{ref}/check-out`.
- **Build.**
  - Add a `booking_groups` table (name, contact, company). Each booking
    gains a `group_id`.
  - Book several rooms in one step, and all of them fail if any one is
    unavailable.
  - The group has one bill that adds up all its rooms. Staff can pay the
    whole group or each room.
  - Check the whole group out in one step.
- **Done when.** There are tests for booking all-or-nothing, the group
  balance, and group check-out with a balance owing.
- **Watch.** Rules 3, 4 and 8.

### T12: Booking calendar (rooms × dates)
- **Old system:** the calendar page and `calendar/availability`.
- **Build.**
  - Show a grid with rooms down the side and 14 or 30 days across. Each
    booking is drawn as a bar coloured by status, and clicking it opens the
    booking.
  - Clicking an empty cell starts a new booking for that room and date.
  - The API returns the bookings for a date range in one call.
  - It must stay fast with 100 rooms × 30 days.
- **Done when.** The page renders in under 300 ms with 100 rooms of test
  data, works on a phone (scrolls sideways), and has an API test.

### T13: Guest profiles and stay history
- **Old system:** the guests page and the guests API.
- **Build.**
  - Guest list and search by name, phone or ID number.
  - Each guest's profile shows past stays, total spent and notes.
  - When a booking is entered, the desk is told the guest has stayed before
    (matched by phone number).
  - An admin can merge two duplicate guests.
- **Done when.** There are tests for search, history and merge. A merge
  moves the bookings and leaves an audit entry.
- **Watch.** Rule 4: merging updates bookings, so each changed booking must
  be logged.

### T14: Invoices and receipts (printable, numbered)
- **Old system:** invoices (`from-booking`, `print`, `status`) and POS
  receipts.
- **Build.**
  - Invoice numbers run in order for each hotel (`INV-2026-00001`). Numbers
    are never reused.
  - A printable A4 invoice shows the hotel's details (from T25), the bill
    lines, taxes and payments.
  - A company invoice can be marked unpaid or paid.
  - Bar and restaurant receipts print on 58 mm and 80 mm thermal printers
    (CSS for narrow paper).
  - Staff can print the bill again at check-out.
- **Done when.** Tests show numbers have no gaps when two invoices are made
  at the same time, and both print layouts are checked in a browser.
- **Watch.** Rule 8: an invoice is a snapshot. Changes after it was made need
  a credit note or a new invoice.

### T15: Roles and permissions matrix + supervisor approvals
- **Old system:** roles (create, clone, delete), a permissions matrix, and
  permission overrides for each staff member.
- **Build.**
  - Replace the fixed role groups with permissions such as
    `booking.create`, `folio.void`, `discount.give`, `report.view` and
    `power.switch`.
  - Roles become sets of permissions, with the current 6 roles as defaults.
    Staff can also have their own additions or removals.
  - Add a supervisor approval: voids and discounts over a limit set by the
    hotel need a supervisor to type their PIN on the same screen.
- **Done when.** A test runs every route against every default role and
  confirms that access works as before. There are tests for overrides and
  for the approval flow.
- **Watch.** Rule 11: permissions are still read from the database on each
  request, never trusted from the token.

### T16: Staff shifts and cashier close-out
- **Old system:** `staff/shifts` and the POS `cashier-summary`.
- **Build.**
  - Staff open a shift with a starting cash float and close it with the cash
    they counted.
  - The system works out expected cash from payments taken during the shift,
    split by method: cash, POS terminal and transfer.
  - The handover report shows any difference and is printable, and both the
    owner and the audit log can see it.
- **Done when.** Tests cover the expected-cash sums, closing a shift with a
  difference, and the case where a shift is already open.

### T17: Night audit / end of day
- **Old system:** `night-audit`, plus overstay and daily report jobs.
- **Build.**
  - Add a once-a-day "Close the day" action, with an automatic option at a
    time the hotel sets.
  - It marks unarrived confirmed bookings from yesterday as no-shows, after
    the desk confirms the list.
  - It flags overstays.
  - It freezes the day's totals in a `day_closes` table, which is replicated.
  - It sends the daily summary to the owner.
  - Once a day is closed, new bill lines can't be dated on that day.
- **Done when.** Tests show the day closes once only, the no-show and
  overstay lists are correct, and the frozen totals match `Report`.
- **Watch.** Rules 7 and 8.

### T18: Housekeeping tasks, inspection and supplies
- **Old system:** housekeeping tasks, a verify step, supplies, amenity
  standards, a supply report, and housekeeping reminders.
- **Build.**
  - Assign rooms to housekeepers each day.
  - Each housekeeper sees "my rooms" on a phone.
  - Room states: to clean, cleaning, done, then **inspected** by a
    supervisor.
  - Each room type has a standard set of amenities, and housekeepers record
    the supplies they actually used, which are taken out of stock.
  - The supply report can be viewed by room and by housekeeper.
- **Done when.** There are tests for assignment, the state changes,
  inspection and stock coming off.
- **Watch.** Rule 4. Use the existing `hk_status` field and add to it, so the
  room board keeps working.

### T19: Maintenance requests
- **Old system:** the maintenance page and the maintenance report.
- **Build.**
  - Anyone can report a fault for a room or area, with a priority.
  - A request moves through: assigned, in progress, done, with an optional
    cost.
  - Linking a request to a room can mark the room out of order until the
    request is done.
  - Add a maintenance report.
- **Done when.** Tests cover a request's full life and the link to out-of-order.

### T20: Expenses and profit view
- **Old system:** the expenses report.
- **Build.**
  - Record expenses by category (diesel, salaries, repairs, supplies), with
    the amount, date, who paid and a receipt reference.
  - Add an expense report.
  - Add a simple profit view for each month: revenue minus expenses.
- **Done when.** Tests check the totals and that only admins can view the
  profit view.

### T21: Main store, departments and stock issues
- **Old system:** departments, stock issues (request, approve, dispatch,
  cancel), returns, waste, department balances, consumption report, and
  stock categories.
- **Build.**
  - Add stock categories and departments (bar, kitchen, housekeeping and
    so on).
  - A department requests stock, the store approves the request, then
    dispatches it. Each department keeps its own stock balance.
  - Departments can return stock or record it as waste.
  - The consumption report shows use by department and period.
- **Done when.** Tests show balances always add up: the main store plus all
  departments equals all stock received, minus everything used or wasted.
- **Watch.** Rule 4. Never use floats for money (rule 6); quantities can
  stay as floats with 3 decimal places, as now.

### T22: POS extras: tables, split bills, discounts, held orders, shop sales
- **Old system:** POS tables, held carts, retail sales from inventory,
  categories, and the cashier summary.
- **Build.**
  - Restaurant tables: open an order for each table.
  - Hold an order and come back to it later.
  - Split a bill by item or by amount.
  - Give a discount, which needs permission (T15: "pos.discount", with supervisor approval over the limit).
  - Shop and minibar sales: sell stock items directly.
  - Organise menu categories.
- **Done when.** Tests cover a split bill paid by two methods, a held order
  being resumed, and shop sales taking stock off.
- **Watch.** Rules 4, 6 and 8.

### T23: Kitchen tickets, room service and the service board
- **Old system:** printed kitchen order tickets, kitchen bump, recall and
  undo, dispatch and deliver, and kitchen reports.
- **Build.**
  - Print a kitchen order ticket on a thermal printer when an order is sent
    to the kitchen.
  - On the kitchen screen: bump an order off the screen, bring it back, and
    undo "served".
  - Room service: an order for a room moves through ready, dispatched (who
    took it) and delivered.
  - Add a service board for waiters.
  - Kitchen report: preparation times and item counts.
- **Done when.** Tests cover the room-service steps and the kitchen
  timings.

### T24: Reports: charts, CSV export, tax report
- **Old system:** revenue, occupancy, guests, POS, housekeeping, payments,
  inventory and maintenance reports; dashboard charts; CSV export.
- **Build.**
  - **Today page charts:** revenue and occupancy over the last 30 days, and
    where bookings came from. Draw them with simple SVG, not a chart
    library.
  - **Reports:** ADR and RevPAR; payments by method; bar and restaurant
    sales by item, outlet and staff; stock value.
  - **Tax report:** VAT and service charge collected per period, using the
    tax lines exactly as charged.
  - **CSV:** every report can be downloaded as CSV.
- **Done when.** Each report has a test with exact naira totals, and the CSV
  files open correctly in Excel (UTF-8 with BOM).

### T25: Hotel settings and profile
- **Old system:** settings definitions and categories, export and import
  of settings, test-email, test-sms and test-telegram.
- **Build.** Add a Setup → Hotel profile screen with:
  - address, phone, email and logo,
  - check-in and check-out times,
  - invoice footer and receipt header,
  - the late check-out fee (for T10),
  - which registration fields are required (for T07).

  Then:
  - Copy these settings to the VPS so the public page and messages can use
    them.
  - Add "Send a test message" buttons to the owner dashboard.
  - Move the settings that are now kept only on the hotel PC (in `meta`) into
    the shared profile, so a restored PC keeps them:
    - check-in rules (T07);
    - check-out time and late fee (T10);
    - invoice header, footer and receipt width (T14).
- **Done when.** Tests show settings save and appear on the VPS copy.
- **Watch.**
  - Rule 4: settings that guests can see go into a new replicated
    `hotel_profile` table.
  - Rule 5: never put secrets there.

### T26: Public page: photos, description, amenities, policies
- **Why.** Each hotel's page currently shows only room types and prices. To
  win bookings it needs photos and details.
- **Build.**
  - Photos: a logo, a cover photo, and up to 6 photos for each room type.
    Shrink them on upload to 1600 px and 400 px using the standard library
    `image` package. Save them under `data/media/<tenant>/`, with limits per
    hotel.
  - Also show: description, amenities, policies, location map link, and a
    WhatsApp button.
  - Add SEO tags and an Open Graph preview image, so shared links look good.
  - The page must stay fast: lazy-loaded images, under 50 KB before images.
- **Done when.** There are tests for upload limits and cleaning up uploads,
  and the page scores 90 or more on mobile Lighthouse.
- **Watch.**
  - Rule 13: watch disk use, and check the limits in T03.
  - Photos are uploaded through the owner dashboard, which talks to the VPS,
    so this works for both modes.

### T27: In-app notifications for staff
- **Old system:** notifications with an unread count, mark as read, and
  delete.
- **Build.**
  - Add a bell with an unread count.
  - Notifications cover: a new online booking, low stock, kitchen order
    ready, room cleaned, and a guest due to check out but still in.
  - Each notification goes to the roles that need it.
  - The staff app checks for new ones every 15 seconds; no websockets
    needed.
- **Done when.** Tests show each role receives only its own notifications.

### T28: Hotel events to the VPS (for alerts sent from the hotel)
- **Why.** Rule 1 says the hotel server never calls Telegram or SMS itself,
  yet many alerts start at the hotel: check-in, low stock, power tamper.
- **Build.**
  - Add an `events` table at the hotel. It is replicated and append-only,
    with kind, subject and details.
  - The VPS reads new events from the change log it already receives, and
    sends the alerts.
  - Events created while the hotel was offline are sent when it comes back,
    marked as delayed. Old events are dropped after a limit (for example 6
    hours), so a reconnecting hotel doesn't flood the owner with messages.
- **Done when.** E2E tests show an event made at the hotel leads to one
  Telegram message, an event made offline arrives later, and repeated
  pushes never send a message twice (rule 9).

### T29: All Telegram alerts + per-alert switches
- **Old system** alerts: new booking, payment received, check-in,
  check-out, late check-out, overstay, low stock, housekeeping, staff login,
  power tamper, device unreachable, and daily sales.
- **Build.**
  - Add each of these alerts, using T28 for the ones that start at the
    hotel.
  - The owner switches each kind of alert on or off.
  - Add quiet hours for alerts that aren't urgent.
- **Done when.** Each alert has a test against the fake Telegram, and turned-off
  alerts are never sent.
- **Also here:** the owner dashboard's "Send a test message" buttons (email,
  SMS, Telegram), moved from T25 because they belong with the alerts.

### T30: Daily email report and weekly digest
- **Old system:** the admin daily report and the consultant's weekly
  digest.
- **Build.**
  - A daily email to the owner at a time they choose, covering occupancy,
    revenue, arrivals and departures, money still owed, low stock and power
    incidents.
  - A weekly digest that compares the week with the week before.
  - Send them through the existing mailer, using simple HTML that works in
    Gmail.
- **Done when.** Tests use the fake SMTP server and show the email is sent
  once per day.

### T31: Power: cleaning allowance, tamper incidents, device health
- **Old system:** the 30-minute cleaning allowance, tamper alerts once per
  incident, and device health and unreachable alerts.
- **Build.**
  - **Cleaning allowance:** housekeeping can switch on power in an empty room
    for 30 minutes, after which it switches off automatically. If someone
    switches it on again, that is a tamper incident.
  - **Tamper incidents:** each incident is opened, its alert is sent once,
    and the incident is resolved when the power goes off or a guest checks
    in.
  - **Device health:** a device that fails 3 checks in a row is marked
    unreachable and an alert is sent.
  - Incidents can be listed and resolved in the Power page.
- **Done when.** Tests with `tuya.StartFake` cover the allowance, a tamper
  incident being opened and resolved, and an unreachable device.
- **Watch.** Rule 13 at the hotel: check devices one at a time, never all at
  once.

### T32: Power: room all-off, bulk switching, schedules, device types
- **Old system:** room all-off, bulk toggle, power schedules and device
  types.
- **Build.**
  - Room all-off.
  - Select several devices and switch them together.
  - Daily schedules, for example corridor lights from 18:00 to 06:00.
  - Device types: AC, lights or socket. Use them to choose what switches off
    at check-out.
- **Done when.** There are tests for all-off and for a schedule firing at
  the right hotel-local time.

### T33: Power: find devices on the network automatically
- **Why.** When the router hands out new addresses, devices stop answering.
  The old system had network scan and rediscover.
- **Build.**
  - Listen for Tuya UDP broadcasts on ports 6666, 6667 and 7000:
    - 6666 is unencrypted;
    - 6667 is encrypted with the well-known broadcast key;
    - 7000 carries protocol 3.5 GCM messages.
  - Match each broadcast's device ID to a known device and update the stored
    IP address.
  - Add a "Scan network" button that lists devices heard but not yet added.
- **Done when.** Tests send broadcast frames with real formats (generated
  with tinytuya) and the IP updates. It still works with no internet.

### T34: Phone-friendly staff app (installable)
- **Old system:** a separate housekeeping app for phones (`mobile/index.html`).
- **Build.**
  - Make every staff screen usable on a 360 px-wide phone.
  - Add a web app manifest and a small service worker that keeps the app
    shell cached, so it can be added to the home screen.
  - Give housekeeping and kitchen staff a simpler home screen.
- **Done when.** Each page is checked at 360 px, the app can be installed on
  Android Chrome, and the browser console shows no errors.
- **Watch.** Rule 1: the service worker must only cache the app's own
  files, never API data.

### T35: Hotel PC shortcut and status
- Owner chose the Windows desktop shortcut and Hotel PC screen. Verify on Windows 10 and 11 during the pilot.

---

## P2: improvements

### T36: Booking verification code / QR
- **Old system:** `verify/{code}`.
- **Build.** The confirmation page and messages show a short code and a QR
  code, drawn as SVG by our own code with no library. The desk types or
  scans it to find the booking.

### T37: Do-not-disturb, room notes and parking register
- **Old system:** `do-not-disturb`, the parking registry and `find-owner`.
- **Build.** Add a do-not-disturb flag on the room board, which housekeeping
  skips. Add a parking register: plate number → room and guest, plus a
  "who owns this car?" search.

### T38: Change-log compaction
- **Why.** The hotel's `changes` table grows forever.
- **Build.** Delete changes the VPS has confirmed that are older than 30
  days, keeping the newest entry for each record. The restore and resend
  logic must keep working.
- **Done when.** A test shows restore and replication still match after
  compaction.

### T39: `hms.local` discovery on the hotel network
- **Build.** Answer mDNS requests for `hms.local`, written with the standard
  library only. Staff phones then open `http://hms.local` and never need the
  PC's IP address.
- **Done when.** It is tested on Android, iOS and Windows. Document that a
  fixed IP address is the fallback when mDNS doesn't work.

### T40: Auto-update with signed releases
- The hotel PC checks only its paired VPS. A signed build checks at its own time between 02:00 and 04:59 Lagos time by default and waits if a cash shift is open. Only an authorised Update now request can interrupt a shift.
- Next, the owner chooses custody of the signing key, approves a tag and runs the pilot checks.

### T41: Tuya protocol 3.4 and energy use
- **Build.**
  - Support protocol 3.4: 0x55AA frames with HMAC-SHA256 and session key
    negotiation.
  - Read energy data where devices report it (current, power and kWh data
    points) and add energy use per room to the reports.
- **Done when.** Interop tests pass against tinytuya, in the same way as 3.3
  and 3.5 do now.

### T42: Tuya cloud discovery (optional setup helper)
- **Build.** An optional "Get keys from Tuya cloud" step in Setup that uses a
  Tuya IoT account. It replaces running the tinytuya wizard by hand.
- **Needs owner.** Storing the Tuya cloud login. It must stay optional, and
  the day-to-day switching still never needs the internet.

### T43: WhatsApp confirmations
- **Build.** Send booking confirmations through the WhatsApp Business API
  using approved templates, with a fallback to SMS.
- **Needs owner.** Which WhatsApp provider to use, and its cost.

### T44: Hotel data export (CSV/zip)
- **Build.** The owner can download all of their data (bookings, guests,
  bills, stock and reports) as a zip of CSV files. This is also required
  before a hotel can be deleted in T03.

### T45: Owner and staff user guide
- **Build.** A short guide for each role, with screenshots, in
  `docs/guide/`. Use plain English and naira examples.

### T46: Channel manager / OTA sync
- **Build.** Sync availability with Booking.com and others, through a
  channel manager's API.
- **Watch.** Rule 2: outside bookings must go through the hotel server's
  hold and confirm, exactly like online bookings. While the hotel is offline,
  close its availability on those channels.
- **Needs owner.** Which channel manager to use and its contract.

### T53: UI redesign (staff app, owner dashboard, public polish)
- **Build.** Redesign the screens so staff with no computer training can do
  their daily jobs in a few taps, on any screen from a cheap Android phone to
  an office monitor: one design system (tokens in CSS variables, light and
  dark), home task tiles from permissions, grouped navigation with a phone
  bottom bar, one search box, guided steps for the common jobs, a plain word
  list, and a "?" help link on each screen. Then the owner dashboard, then
  polish of the public and platform pages so all three look like one
  product. The plan, screen review and design direction are in
  `docs/design.md`.
- **Phases, one PR each.** 0 review and plan; 1 design system and app shell;
  2 front desk; 3 rooms, housekeeping, maintenance, parking; 4 bar, kitchen,
  stock; 5 money and reports; 6 setup, roles, power, Hotel PC,
  notifications, audit, help; 7 owner dashboard; 8 public and platform
  polish; 9 handbook screenshots, guide and README.
- **Watch.** Screens only: no change to Go handlers, API answers,
  permissions or the database (needs go in the PR as follow-ups). Keep every
  `has()` check, the supervisor PIN, cash shifts, the cloud status, Add to
  Home Screen, light and dark, and print views. CSP: no inline script. Every
  new file goes in `staff-sw.js`. Staff app at most about 20% bigger than
  416 KB. No guest-facing wording, price or booking-step change without the
  owner's OK. Code starts only after the "Merge lanes 1–4 (T21–T46) with
  fixes" PR is on main.
- **Taken over.** Phases 0–2 are merged (#67). Phases 3–9 continue as part
  of **T62** (Mon 14 Dec 2026), because the T53 branches had no commits for
  over 6 hours.
- **Done when.** Every phase's PR is merged with `tools/uicheck/uicheck.py`
  passing for every role at 360–1920 px in light and dark, fewer taps for the
  six counted jobs, and CI green.

### T62: UI quality pass: fix failures, world-standard screens
- **Build.** Fix every screen failure that `tools/uicheck` or people found,
  then raise every screen to the standard in the brief: WCAG 2.2 AA
  contrast in light and dark, 44 px tap targets, nothing hidden behind
  sticky bars, plain words (no codes, raw dates, kobo or "(s)"), designed
  empty states, no layout shift, and the "Can't reach the hotel computer"
  screen. Includes **T58** (plain Activity log names) and, because the T53
  branches had no commits for over 6 hours on Mon 14 Dec, **T53 phases
  3–9** (rooms; bar, kitchen and stock; money and reports; setup and
  system screens; owner dashboard and admin console; public pages, with the
  owner's OK first; handbook screenshots).
- **Parts, one PR each.** 1 known failures and the checks that keep them
  fixed; then one PR per T53 phase, 3 to 9.
- **Watch.** Screens only, apart from the plain Activity log words (T58). No
  change to business rules, money, permissions or the database. Staff app
  HTML+JS+CSS at most 10% over main at the start (463,368 bytes). Keep the
  supervisor PIN, cash shifts, close the day, "Not connected to cloud", Add
  to Home Screen, light and dark, and every print view. Don't redo or undo
  #70 (speed part 1).
- **Done when.** `uicheck` shows zero findings for all six roles at 360–1920
  px in light and dark, plus the owner dashboard, admin console and public
  page; tap counts for the six daily jobs are no higher; CI is green.
### T63: Room details and house rules on the booking page
- **Asked by the owner** (Mon 14 Dec 2026): hotels add room photos and
  short descriptions, and say what is allowed and not, on their booking
  page; the hotel's admin (not only the owner) can do it.
- **Part A.** Room types get a bed size and features, and a description of
  up to 300 characters (staff app Setup → Room types; owner dashboard for
  hotels with no hotel PC). The owner sets house rules (Allowed / Not
  allowed) with a note. The booking page shows both.
- **Part B.** The hotel's admin uploads photos and sets house rules from the
  staff app. For a hotel with its own PC this goes through the hotel PC to
  the VPS and needs the internet at that moment; new permission
  `page.manage`, new routes in the access matrix.
- **Watch.** Guest-facing: the owner sees screenshots before merging. Rule 4
  (new room_types columns replicated), rule 13 (page under 50 KB).
### T64: Booking rules the owner asked about
- **Part 1 (done in #74).** Scenario tests of the booking rules. Fixed: no
  check-in before the arrival date; a guest overstaying blocks the room for
  online sales. Each hotel's cancellation rule (hours of free cancellation,
  then keep everything paid or one night), fixed on the booking when it is
  cancelled or marked no-show.
- **Part 2.** Guests cancel an online booking themselves from a link in the
  confirmation; the page says what they get back; Paystack payments due back
  are flagged for refund. Owner dashboard shows and (no hotel PC) sets the
  rule.
- **Part 3.** Receipts: a verification code on every receipt, checkable at
  allhotel.ng; email and SMS link to the guest after a payment and at
  check-out (queued when offline).
- **Part 4.** Continue in another room from a date, on one bill and booking
  code: the stay is split into parts, each room checked free for its nights.
- **Watch.** Money rules agreed by the owner on Mon 14 Dec 2026: each hotel
  sets its own cancellation rule (default 24 hours, keep everything paid).

### T57: Balance owed per in-house guest for the front desk
- **Build.** Add each in-house guest's bill balance (kobo) to `/today` or
  `/in-house`, so the home tile "Take payment" can say "3 guests owe
  ₦64,500" and list them without opening every bill. Agreed by the owner
  during T53 Phase 0 (`docs/design.md`, section 12).
- **Watch.** Rule 13: one query, not one bill calculation per guest per
  request if it can be avoided; limit the list. Access matrix unchanged.
- **Done when.** The balance is in the answer, tested with exact kobo, and
  the T53 home tile uses it.

### T58: Plain names for Activity log actions
- **Build.** Show actions in the Activity log in plain words ("Signed in",
  "Gave a discount of ₦850 on table 1") instead of internal names
  ("login", "pos_discount"). Either the server sends a label with each entry
  or the screen keeps a fixed list; prefer the server, so new actions are
  covered.
- **Done when.** Every action recorded today has a plain label, with a test
  that fails when a new action has none.

### T59: Paging on the server for long lists
- **Build.** Page long lists on the server (bookings, guests, expenses,
  invoices, the Activity log, parking, kitchen history, stock moves,
  shifts): a page size and a cursor or page number, and the total. Today
  the server sends a capped list (some at 50 or 100 rows) and the screens
  page it themselves (T53).
- **Watch.** Rule 13 (limit and paginate lists). Keep the current answers
  working for older screens, or change screen and server together; access
  matrix unchanged.
- **Done when.** Each list can reach its oldest record a page at a time, with
  tests for the first, middle and last page.

---

## Old-system features deliberately not carried over

- **Machine licensing** (`license_api`, machine identity, license cache):
  replaced by platform subscriptions (T04) and pairing.
- **MySQL cloud sync** (`sync.py`: push, pull, drain backlog): replaced by
  the change log and the VPS copy.
- **Schema repair endpoints** (`fix-future-status`, `repair-status`,
  `migrate-v4`): not needed, because Go migrations are append-only and tested.
- **IP change alerts**: not needed, because the hotel server connects out to
  the VPS. A fixed local IP address or `hms.local` (T39) covers staff devices.
