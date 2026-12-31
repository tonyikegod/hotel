# Guest experience: gap register

30 December 2026. Checked against `main` at `9f702cd` plus the drafts T188 (#212),
T189 (#213), T190 (#215), T191 (#216) and, stacked on them, T193 to T197 (#222 to #226). None of
these is merged. It answers the brief "Competitive Gap Closure"; the 46 checks of
the final brief are in `agent1-guest-trust-completion.md`.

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
| Lost booking code, by phone or email | Verified in T197 | `/d`; `TestLostBookingCode`, `TestLostBookingCodeByEmail` | |
| Private links can be cancelled | Verified in T197 | T190 left a way round: the page about the bank transfer still led to the new link. `TestReplacedLinkStaysDead` tries every private address, four replacements at once | |
| Private links expire by themselves | Built, off | `HMS_LINK_DAYS`; only links made after it is set. `TestPrivateLinksEnd` | Owner: how long should a link work? |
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
| Taking, handing back and marking a request urgent; whether the message went out | Verified in T193 | `TestWorkingOnRequestsTogether` | |
| Long conversations read back in full | Verified in T193 | `TestLongAndOldRequests` | |
| Photos in a request | Absent | On purpose: text first | Owner, if wanted |
| Refund steps (approved, sent, failed) shown to the guest | Partial | The page shows refunds staff recorded and what is still owed. "Failed" and "unknown" don't exist in the hotel's records | Accounting agent |
| Emptying old requests | Built, off | `HMS_HELP_KEEP_DAYS`; never an open one. `TestLongAndOldRequests` | Owner: how long to keep them |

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
| What guests mention most, in their own words | Verified in T195 | From three reviews on a topic, both sides shown, nothing written by us. `TestWhatGuestsSay` | |
| Written summaries of reviews | Absent | On purpose | AI only with the owner's approval |
| Putting a removed review back | Verified in T195 | `TestReviewAfterCheckout` | |
| The guest asks for a second look | Built, off | `HMS_REVIEW_APPEALS`, once for each review | Owner: is there an appeal? |
| What is known, unknown or old about a hotel | Verified in T194 | Fourteen dated answers; unknown is listed as unknown. `TestHotelFacts` | Hotels have to answer |
| A wrong "same hotel" is taken back; the old address leads on | Verified in T196 | `TestTakingBackADouble`, `TestDoubleLeadsToTheOneKept` | |

## D. Finding and comparing

Search and result cards are T187, now on main.

| Requirement | State | Where, and the test |
|---|---|---|
| Compare 2 to 4 hotels for the same dates and party | Verified in T191 | `/compare`; `TestCompareHotels`. Same totals as search. What isn't known says so. No JavaScript needed |
| Meals, step-free access | Verified in T194 | In the comparison as the hotel's own dated answer; `TestHotelFacts` |
| Questions and answers per hotel | Verified in T194 | `/questions`; the hotel's words only. A question sent by the public isn't published: guests ask by WhatsApp or phone |
| Why a hotel was suggested | Verified in T210 | A short reason on each result, worked out from its record; `TestReasonsAreTrue` |
| Dates, people and a budget in a sentence | Verified in T210 | `TestQuestions`, `TestTripSaysWhatIsMissing`; never a made-up date |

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
| 02 | Unclear landmark | Partial | `TestLandmarksOnThePublicPage`; one name in several towns is asked, not guessed (T187). A landmark no address names is said to be unknown, with the hotels of its town (T210); distance from it waits for checked places |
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
| 25 | Failed refund shown | Absent | No such state in the records; accounting agent |
| 26 | Guest link cancelled | Verified in T197 | `TestReplacedLinkStaysDead` |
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
| 43 | Summary from few reviews | Verified in T195 | `TestWhatGuestsSay`: nothing below three |
| 44 | HTML in a review | Verified in T189 | `TestReviewAfterCheckout` |
| 45 | Old hotel facts | Verified in T194 | `TestHotelFacts`, `TestSearchNeverSaysFreeFromAnOldCopy` |
| 46 | Correcting a hotel | Verified | `TestReportsWaitForAPerson` |
| 47 | Comparing with missing facts | Verified in T191 | `TestCompareHotels` |
| 48 | Browser back | Partial | `TestGuestBrowser` runs only where Chromium is set up |
| 49 | Slow internet | Partial | Page sizes are tested; no slow phone was |
| 50 | No JavaScript | Verified | `TestGuestTrustBrowser` (Chromium) |
| 51 | Narrow phone, large text | Verified | `TestGuestTrustBrowser`: eleven sizes, 320 px at twice the text size |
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

## Count of the 65

49 verified, 10 partial, 5 blocked, 1 absent. Before T193 to T197: 47 verified, 11 partial, 1 absent, 1 checked by hand, 5 blocked.

## Score

One engineer's opinion of the code, not a measurement; no rival was measured.

| Area | Before | With every draft | What holds it back |
|---|---|---|---|
| Booking and payment | 8.5 | 9.2 | The merchant check, no live payment |
| Help and disputes | 3 | 9.2 | Refund steps, a named person to answer |
| Reviews | 6 | 9.4 | No real reviews yet |
| Finding and comparing | 7 | 9 | The sealed test on the real directory; hotels have to answer the questions |
| Phones and access | 7.5 | 8.9 | Real phones, Safari, Firefox, screen readers |
| Proof in the real world | 3 | 3 | Everything marked blocked |

**9.8 is not reached and shouldn't be claimed.** What is left is mostly
decisions and real use.

## What only the owner can unlock

1. **One real hotel using it for two weeks**, with real bookings (scenario 65).
2. **One Android phone and one iPhone** for a morning, one of them with its
   screen reader on (03, 49, 52, 55).
3. **One small live Paystack payment and refund**, and one real SMS (16, 25).
4. **A test server like the live one** for the load run and 24 hours (62–64).
5. **Four answers**: who answers for ghms.ng; how long requests are kept; how
   long a private link works; whether a guest can appeal a removed review.
