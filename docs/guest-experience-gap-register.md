# Guest experience: gap register

30 December 2026. Checked against `main` at `9f702cd` plus the four draft pull
requests T188 (#212), T189 (#213), T190 (#215) and T191 (#216). It answers the brief "Competitive Gap Closure".

- **Verified**: built, and an automated test covers it end to end.
- **Partial**: some of it is built; what is missing is written down.
- **Absent**: not built.
- **Blocked**: needs a person, a device, an account or a server we don't have
  here. Never counted as a pass.

"Verified" means against fakes on a test machine. No real phone, bank, SMS
company or hotel took part.

## A. Booking and guest self-service

| Requirement | State | Where, and the test | Owner / next |
|---|---|---|---|
| One private page for a booking: dates, room, bill, payments, receipt, cancel | Verified | `/r/{token}`, `receipts.go`; `TestBankTransferFromBookingToReceipt`, `TestGuestAsksToCancel` | |
| The page says the true state of the booking and what is owed back | Verified in #212 | `StayState`; `TestBookingPageTellsTheTruthAfterCancelling`. Before: a cancelled booking looked live and money owed back read "Paid in full" | |
| Lost booking code | Verified in #212 | `/d`; `TestLostBookingCode` | Email-only guests still have to call |
| Private links can be cancelled | Verified in T190 | Staff or the owner replace the link; the old one stops at once. `TestFrontDeskAnswersAGuest` | |
| Private links expire by themselves | Absent | They work for as long as the booking exists | Owner: how long should a link work? |
| Price, taxes, party and policy fixed at checkout | Verified | `TestCheckoutPreservesChoice`, `TestPartyAndQuoteAtCheckout` | |
| Several rooms, all or none | Verified | `TestRoomsTogetherAllOrNone`, `TestRoomsTogetherRace` | |
| Paying: repeats, late money, closed tab, hotel offline | Verified | `TestCheckoutReplaysAndSettlement`, `TestPayNowOnlineAndWhileHotelOffline`, `TestHoldExpiryAndLatePayment` | |
| The payment went to this hotel's Paystack account | Partial | Amount, currency and reference are checked; the subaccount in Paystack's answer isn't | Payments agent, with #75 |
| Guest changes dates or asks for something | Partial | A request to the hotel (#212); staff change the stay (`TestChangeStay`) | The guest can't change dates alone, on purpose |
| Room moves on one bill | Partial | #198, not merged | #198 |

## B. Help and disputes

| Requirement | State | Where, and the test | Owner / next |
|---|---|---|---|
| Requests with a number, states, deadline and history | Verified in #212 | `guesthelp.go`; `TestHelpMoves`, `TestGuestHelpFromAskToSolved` | |
| Answer and its message saved together | Verified in #212 | `TestHelpAnswerAndMessageAreOneStep` | |
| Private notes, card numbers removed, limits | Verified in #212 | `TestHelpWordsAreCleaned`, `TestGuestHelpLimits` | |
| Other hotels, guests and roles kept out | Verified in #212 | the e2e tests above, `TestOwnerLoginNeverCrossesHotels`, `TestConsoleRoles` | |
| Platform support, only when the guest asks | Verified in #212 | `TestGuestAsksSupportWhenTheHotelIsLate` | **Blocked** in practice until someone is named to answer |
| Front desk answers from the staff app, with and without a hotel PC | Verified in T190 | `TestFrontDeskAnswersAGuest`, `TestFrontDeskAnswersFromTheHotelPC` | |
| Assigning a request to a person | Absent | | Only useful with several support staff |
| Photos in a request | Absent | On purpose: text first | Owner, if wanted |
| Refund steps (approved, sent, failed) shown to the guest | Partial | The page shows refunds staff recorded and what is still owed. "Failed" and "unknown" don't exist in the hotel's records | Accounting agent |
| Deleting old requests | Absent | | Owner: how long to keep them |

## C. Reviews and trust

| Requirement | State | Where, and the test | Owner / next |
|---|---|---|---|
| One review per finished stay, private one-use link | Verified | `TestReviewAfterCheckout` | |
| An invitation can't be lost in a crash, or by a day offline | Verified in T189 | `TestReviewInvitationAndMessageAreOneStep`; `TestReviewAfterCheckout` runs with every event too old to alert on | |
| Six parts of a stay; not rated is not zero | Verified in T189 | `TestReviewSpread` | |
| How ratings are spread, with counts; none below three | Verified in T189 | `TestReviewSpread`, `TestRatingLine` | |
| Report a review; a person decides; recorded | Verified in T189 | `TestReviewReportsCountUp`, `TestReviewAfterCheckout` | |
| All reviews, page by page, 100,000 rows | Verified in T189 | `/reviews`; `TestReviewsStayQuick` | |
| Search reviews by topic and word | Verified in T189 | Eight topics found by whole words, with counts; says "mentions", never good or bad. `TestReviewTopics` | |
| Written summaries of reviews | Absent | | AI only with the owner's approval |
| Writing back to a guest whose review was removed | Absent | | Owner: is there an appeal? |
| What is known, unknown or old about a hotel | Partial | Setup checklist and location grades exist; no "last checked" date for facilities | Next |

## D. Finding and comparing

Search and result cards are T187, now on main.

| Requirement | State | Where, and the test |
|---|---|---|
| Compare 2 to 4 hotels for the same dates and party | Verified in T191 | `/compare`; `TestCompareHotels`. Same totals as search. What isn't known says so. No JavaScript needed |
| Meals, step-free access | Absent | Hotels aren't asked for them yet, and the page says so for meals |
| Questions and answers per hotel | Absent | Guests with a booking can ask (T188) |

## E. Phones, access and speed

| Requirement | State | Evidence |
|---|---|---|
| Works without JavaScript | Verified for the new guest pages | Sent a request with JavaScript off in Chromium; `/compare` and `/reviews` have none |
| Ten sizes from 320 to 1440 px, two of them lying down, no sideways scrolling | Checked for every new screen | Chromium only |
| Text at twice the size, at 320 px | Checked for the new guest pages | Three faults found and fixed |
| WCAG 2.2 A and AA rules a program can check | No faults on the new screens at 390 and 1280 px | axe-core 4; one fault found and fixed in the staff app |
| Keyboard opens a request and focus follows | Checked in the staff app | |
| Safari, Firefox, screen readers, real phones | Blocked | Not available here |
| WCAG 2.2 AA as a whole | Not claimed | A program finds perhaps a third of faults; a person must do the rest |
| 2 GB server, 500 to 1,000 hotels at once | Not measured here | #200 owns the tools |
| 24-hour run | Blocked | Needs an approved test server |

## F. Search engines, travel sites, releases

Address rules and site maps are verified (`TestSiteMaps`,
`TestRobotsLetSearchEnginesSeeNoindex`); the new reviews page is offered to
search engines only from three reviews. Calendar safety is #210 and signed
releases #203, neither merged. Live links to travel sites: blocked, no partner
agreement.

## The 65 scenarios

| # | Scenario | State | Test or reason |
|---|---|---|---|
| 01 | Wrong or similar city | Verified | `TestSearchForgivesSpelling` |
| 02 | Unclear landmark | Partial | `TestLandmarksOnThePublicPage`; one name in several towns is now asked, not guessed (T187) |
| 03 | Poor GPS | Partial | `TestNearestHotelIsTheClosestAndStaysPrivate`; not tried on a phone |
| 04 | No map pin | Verified | `TestNearWithoutPositions` |
| 05 | Unknown facilities | Verified | `TestHotelPagesSayOnlyWhatWeKnow` |
| 06 | Unknown prices | Verified | `TestHotelPagesSayOnlyWhatWeKnow` |
| 07 | Total for exact dates | Verified | `TestPartyAndQuoteAtCheckout` |
| 08 | Too many people for a room | Verified | `TestPartyAndQuoteAtCheckout` |
| 09 | Several rooms | Verified | `TestSeveralRoomsPaidOnline` |
| 10 | Old price | Verified | `TestPartyAndQuoteAtCheckout` |
| 11 | Race for the last room | Verified | `TestConcurrentHoldsNeverOverbook`, `TestLastRoomAcrossTwoPrograms` |
| 12 | Hotel goes offline | Verified | `TestEdgeHotelOnlineOfflineBooking` |
| 13 | Hotel comes back | Verified | `TestLongOutageThenSyncOnce` |
| 14 | Double tap | Verified | `TestPressedTwiceSavedOnce`, `TestGuestHelpFromAskToSolved` |
| 15 | Payment notice repeated | Verified | `TestCheckoutReplaysAndSettlement` |
| 16 | Paid to another merchant | Partial | The subaccount isn't compared |
| 17 | Wrong currency | Verified | `TestCheckoutReplaysAndSettlement` |
| 18 | Wrong amount | Verified | `TestCheckoutReplaysAndSettlement` |
| 19 | Payment arrives late | Verified | `TestHoldExpiryAndLatePayment`, `TestTransferDeadlinesAndLateMoney` |
| 20 | Lost confirmation | Verified in #212 | `TestLostBookingCode` |
| 21 | Hold ran out | Verified | `TestHoldEndsWhileConfirming` |
| 22 | Cancelling against checking in | Verified in T189 | `TestCancelAgainstCheckIn`, 40 real races |
| 23 | Asking for a change | Verified in #212 | `TestGuestHelpFromAskToSolved` |
| 24 | Part refund shown | Verified in T189 | `TestBookingPageTellsTheTruthAfterCancelling` |
| 25 | Failed refund shown | Absent | No such state in the records |
| 26 | Guest link cancelled | Verified in T190 | `TestFrontDeskAnswersAGuest` |
| 27 | Another hotel's booking | Verified | `TestStaffTokenNeverCrossesHotels` |
| 28 | Another hotel's request | Verified in #212 | `TestGuestHelpFromAskToSolved` |
| 29 | Staff without permission | Verified | `TestRoleAccessMatrix` |
| 30 | Crash in the help queue | Verified in #212 | `TestHelpAnswerAndMessageAreOneStep` |
| 31 | SMS company down | Verified | `TestSMSCompanyDown` |
| 32 | Same message twice | Verified in #212 | `TestGuestHelpFromAskToSolved` |
| 33 | Request opened again | Verified in #212 | `TestGuestHelpFromAskToSolved` |
| 34 | Private note leaking | Verified in #212 | `TestGuestHelpFromAskToSolved` |
| 35 | Unsafe upload | Verified for photos | `TestDecodeRefusesBadAndHugeFiles`; requests take no files |
| 36 | Too many tries | Verified | `TestLoginLimits`, `TestGuestHelpLimits` |
| 37 | Crash while inviting a review | Verified in T189 | `TestReviewInvitationAndMessageAreOneStep` |
| 38 | Second review | Verified | `TestReviewAfterCheckout` |
| 39 | Review without a stay | Verified in T189 | `TestReviewAfterCheckout` |
| 40 | Score unknown | Verified in T189 | `TestReviewSpread` |
| 41 | Moderator decides | Verified in T189 | `TestReviewAfterCheckout` |
| 42 | Hotel replies | Verified | `TestReviewAfterCheckout` |
| 43 | Summary from few reviews | Verified for figures | None below three; there are no written summaries |
| 44 | HTML in a review | Verified in T189 | `TestReviewAfterCheckout` |
| 45 | Old hotel facts | Partial | Free rooms are never shown from an old copy (`TestSearchNeverSaysFreeFromAnOldCopy`); facilities carry no "last checked" date |
| 46 | Correcting a hotel | Verified | `TestReportsWaitForAPerson` |
| 47 | Comparing with missing facts | Verified in T191 | `TestCompareHotels` |
| 48 | Browser back | Partial | `TestGuestBrowser` runs only where Chromium is set up |
| 49 | Slow internet | Partial | Page sizes are tested; no slow phone was |
| 50 | No JavaScript | Verified by hand | Chromium |
| 51 | Narrow phone, large text | Checked by hand | 320 px at twice the text size, new guest pages |
| 52 | Screen reader | Blocked | |
| 53 | Keyboard only | Partial | A request opened by keyboard with focus following; not walked through by a person |
| 54 | No map pictures | Partial | `TestDamagedMapFallsBack` covers a damaged map file, not a page without pictures |
| 55 | Old copy kept by the app | Partial | Private pages say "don't keep"; not tried on a phone |
| 56 | Address rules for search engines | Verified | `TestRobotsLetSearchEnginesSeeNoindex` |
| 57 | Private address in the site map | Verified | `TestEveryPageInTheSiteMapIsReady` |
| 58 | Broken calendar feed | Partial | `TestInvalidCalendar`; the rest is #210 |
| 59 | Old hotel program with a new server | Partial | No test runs a real old release |
| 60 | Update interrupted | Verified | `TestInstallAndRollback` |
| 61 | Restore | Verified | `TestReplaceDeadHotelPC`, `TestCloudBackupAndRestore` |
| 62 | Everything at once | Blocked here | #200's tools |
| 63 | 2 GB server | Blocked here | #200's tools |
| 64 | 24 hours on a test server | Blocked | |
| 65 | A real hotel | Blocked | |

## Score

These are one engineer's opinion of the code, not a measurement, and no
rival was measured.

| Area | Before | With all four | What holds it back |
|---|---|---|---|
| Booking and payment | 8.5 | 9.2 | The merchant check, link expiry, no live payment |
| Help and disputes | 3 | 9 | Refund steps, a named person to answer, how long to keep requests |
| Reviews | 6 | 9.2 | Appeals |
| Finding and comparing | 7 | 8.7 | T187's sealed test on the real directory; meals and step-free access aren't collected |
| Phones and access | 7.5 | 8.7 | Real phones, Safari, screen readers |
| Proof in the real world | 3 | 3 | Everything marked blocked |

**9.8 is not reached and shouldn't be claimed.** Most of what more code can
close is closed. The rest needs decisions and real use: see "What only the
owner can unlock".

## What only the owner can unlock

1. **One real hotel using it for two weeks**, with real bookings (scenario 65).
2. **One Android phone and one iPhone** for a morning, one of them with its
   screen reader on (03, 49, 52, 55).
3. **One small live Paystack payment and refund**, and one real SMS (16, 25).
4. **A test server like the live one** for the load run and 24 hours (62–64).
5. **Four answers**: who answers for ghms.ng; how long requests are kept; how
   long a private link works; whether a guest can appeal a removed review.
