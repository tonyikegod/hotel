# Failures found and put right: alerts, receipts, screens, security, monitoring (T241, T242)

1 January 2027, from phases 7 to 10 of the owner's brief. Phases 1 to 6 (setup
file, finance, discovery, capacity, copying and recovery) belong to other
work and are not judged here. Everything was tried on made-up hotels with
stand-ins for Telegram, the SMS company and the mail server. Nothing was sent
to a real guest and nothing was run against ghms.ng.

**Severity:** A = a guest or hotel is harmed or misled. B = trouble stays
hidden or takes long to notice. C = annoying.

## Confirmed: failed in a test before, passes now

| # | Sev. | Where | What happened | Cause | Now | Test |
|---|---|---|---|---|---|---|
| 1 | A | Guest SMS and email | If the database couldn't note "sent" (a full disk, a stop at that moment), the guest got the same SMS at every look: 5 times within a second in the test | Sent first, noted after; the note's failure was ignored | The message is taken in the database before it is sent, and ends after 9 tries whatever happens | `TestAGuestIsNotTextedAgainAndAgain` |
| 2 | A | Guest SMS and email | Two senders at once (an old and a new program for a moment): 20 messages went out 80 times | No claim on a message | One sender takes it | `TestTwoSendersTakeAMessageOnce` |
| 3 | A | Guest SMS and email | A message with a phone number that can't be texted and no email, or while email was not set up, was shown as "sent" | "No error" was read as "sent" | "Sent" only when a company took it; the hotel is asked at once to check the booking | `TestNothingSentIsNeverCalledSent` |
| 4 | A | Guest SMS and email | While the SMS company was down, each message used up its tries; with 100 waiting, 200 calls were made and 20 messages were given up | Every message found out for itself | After 5 missed answers the company is left alone for a minute at a time; waiting uses no tries. 100 of 100 went when it was back, after at most 9 calls | `TestMessagesWaitOutAnSMSOutage` |
| 5 | B | Owner's Telegram | The hotel was asked to call a guest who had received the SMS, because the email had failed | One bad channel counted as no contact | Only when nothing got through | `TestTheHotelIsNotAskedToCallAGuestWhoGotTheSMS` |
| 6 | B | Guest email | A slow SMS company used up the time, so the email had too little left | One limit for all | Each has its own | `TestASlowSMSCompanyDoesNotStopTheEmail` |
| 7 | B | Hotel computer | Its records could stop reaching ghms.ng while the dashboard said "Hotel system online". No recent backup and a nearly full disk were seen only by somebody at that computer | The computer knew, and told nobody | It says so with the question it asks anyway; the owner sees it, is told once after 10 minutes, and hears when it is over | `TestOwnerHearsWhatIsWrongWithTheHotelComputer`, `TestHotelComputerTroublesAreToldOnceAndEnd`, `TestWhatTheComputerSaysIsWrong` |
| 8 | B | Platform warnings | A warning sent while Telegram was down was lost, and then kept quiet for 24 hours; every restart sent the old ones again; nothing said when it was over; looked once an hour | Sent directly, remembered in memory | In the same lasting queue as owners' alerts, remembered in the database, looked at every 5 minutes, and told when over for 10 minutes | `TestHealthWarningsLastAndEnd` |
| 9 | C | Claims, sign-ups | A page that tells the platform something waited for Telegram, up to 15 seconds | Sent while the visitor waited | Queued | `TestTellingThePlatformNeverWaits` |
| 10 | B | Staff bell | "Mark all as read" also marked one that had come in since, which nobody had seen | No limit to "all" | Up to the newest on the screen | `TestMarkAllLeavesWhatCameLater`, `test_staff_notification_ux.js` |
| 11 | C | Staff bell | A phone in a pocket went on asking every 15 seconds; coming back, the list could be 15 seconds old. Long texts could be cut inside a letter or ₦ | | Asks only while on the screen, and at once on coming back | same |
| 12 | B | Limits on tries and sign-in | Three weaknesses in how tries are limited and in what a wrong sign-in gives away. Details are in the tests, not here | | Put right | `internal/cloud/limits_test.go`, `internal/auth/network_test.go` |
| 13 | C | Staff app, Today | On a 320 px phone a label was wider than the screen | It could not break | It breaks; 320 px is now always checked | `tools/uicheck/uicheck.py` |
| 14 | A | Receipts (#238, not yet live) | A genuine receipt looked changed after another payment, showed only today's amounts, and was "not available" once the private link had ended | Compared with today's bill | What it said is kept and shown beside today's. In pull request #269, into #238 | `TestAGenuineReceiptStaysGenuine` |

## Measured

A small Linux machine, not the live server. Before and after on the same one.

| What | Before | After |
|---|---|---|
| Same SMS to one guest when "sent" can't be noted | 5 in under a second, without end | 1, at most 9 in about 10 hours |
| Calls to an SMS company that is down, 100 messages, 10 looks | 200 | at most 9 |
| One limit check with 30,000 recent visitors | 0.63 ms, one at a time | 0.0005 ms (with 100,000) |
| Looking at the platform's health, 200 hotels, 100,000 messages | – | 14 ms, every 5 minutes |
| What a hotel computer's question costs more | – | under 0.0001 ms while nothing changes |
| Booking stops after the hotel computer goes off | – | 0.43 s with a 0.4 s limit in the test. Real limit: 30 s |
| Owner told that it is off | – | the 10 minutes' wait, and up to 30 s |
| Owner's dashboard shows a stopped copy | never | at the next question: up to 20 s |

Staff screens: 780 looked at (7 jobs, 320 to 1920 px, light and dark), 4
findings, all number 13. Owner's dashboard with every warning showing: 320 to
1920 px, light and dark, no sideways scrolling and nothing found by axe.

## Looked at and found sound

Hotels kept apart (every staff and owner route is tried with another hotel's
sign-in), roles, sessions ended by a new password, single-use reset links,
app codes, payment notices' signatures and repeats, spreadsheet cells that
would run, scripts in pages, database questions built from text, secrets in
logs. The tests are listed in [security.md](security.md).

## Risks that are not proven either way

- **Delivery.** Telegram, SMS and email companies only say they took a
  message. We don't ask whether it reached the phone, so the app says "passed
  to the SMS or email company". Termii can report delivery; that needs a web
  address at Termii and the owner's yes.
- **A stop at the exact moment** after a company took a message and before it
  is noted can still send that one twice. The other choice is to lose it.
- **The platform's own server going down** can't be told by itself. An
  outside watcher of `https://ghms.ng/healthz` is needed (the owner chooses).
- **Telegram down** is when Telegram can't say so: see System health.
- **Recovering a password** says whether a phone or email has an account.
  Hiding it would confuse honest people; tries are limited. Owner's choice.
- **Sign-in work under a flood.** Checking a password is slow on purpose. A
  flood from very many networks would keep a 1-core server busy.
- **Firefox with the app kept for offline use.** The test tool missed the end
  of loading once in every visit, though the page was complete and nothing was
  waiting. The screens are therefore checked there without that part. One
  person should open the staff app in a real Firefox.
- **Real thermal printers, iPhones and Android phones** were not touched.

## Where each part of the brief stands

| Part | State |
|---|---|
| 19 Alerts: queue, retry, pauses, no repeats, tries shown, order, sleeping tabs | Done and tested here; waits for the checks with the real database driver |
| 19 "Delivered" and "acknowledged" as states of their own | Not built: no company tells us yet |
| 20 Seeing trouble: offline, stopped copy, no backup, disk, messages, payments, companies | Done and tested here; waits for the checks |
| 20 "A release that can't be undone" | Not built: belongs to the update work of phases 1 to 6 |
| 21 Receipts: layouts, PDF, QR, sharing | In #238 (another agent) |
| 22 Receipts: genuine or not | #269, waits for the checks and for #238 |
| 22 Real printers | Waits for a person with a 58 mm and an 80 mm printer |
| 23 Staff screens | Checked in Chrome. Firefox and Safari's engine run on GitHub for this change |
| 24 Security | Read and tested on our own machines. No outsider has tried |
| 25 Watching the platform | Done in System health; no new program |
| 26 Tests | Every row above has one |

## Going live and going back

The change is one program and migration 0054 (two new tables, nothing else
touched). Going back to the program before leaves the tables unused and loses
no message: what waits goes on waiting. A hotel computer of any version works
with it; only an updated one can report its troubles.

## Only people can check

1. Pull the network cable of a real hotel computer: the owner's Telegram says
   so after about 10 minutes, and again when it is back.
2. Empty the SMS wallet on purpose for an hour: System health says so, and the
   waiting messages go out after topping up.
3. Print a 58 mm and an 80 mm receipt, scan both with two phones.
4. The staff app on an iPhone with Safari, on a slow line, for one shift.
