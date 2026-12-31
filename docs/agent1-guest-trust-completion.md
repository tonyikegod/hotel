# Final assignment, Agent 1: guests, trust and integration

30 December 2026. What was asked, what is built, how it was checked, and what
is left. Everything ran on a test machine against fakes: no live hotel, guest,
bank or SMS company took part, and **nothing here is merged or live**.

## The drafts, in the order they go in

| # | Task | What it adds | Database |
|---|---|---|---|
| #212 | T188 | Guest help, true booking status, lost codes | control 0044 |
| #213 | T189 | Reviews that can't be lost, parts of a stay, reports. Its text about when reviews are removed was cut to plain facts, as nobody had agreed to the policy | control 0045 |
| #215 | T190 | The front desk answers; private links can be replaced | |
| #216 | T191 | Compare two to four hotels | |
| #222 | T197 | A replaced link stays dead everywhere; links can end; lost link by email | control 0047 |
| #223 | T193 | Taking requests, urgent ones, did the message go out, long conversations | control 0048 |
| #224 | T194 | Hotels answer what guests ask, dated | control 0049 |
| #225 | T195 | What guests mention most; second looks | control 0050 |
| #226 | T196 | A wrong "same hotel" is taken back; old addresses lead on | guide 0017 |

Merge one at a time, each after main's checks have passed. Merging main updates
the live site. Don't put #215 live without #222: in #215 alone, the page about a
bank transfer still leads to a replaced link.

**Upgrade and rollback.** On a test database with 1,200 lines in 300 requests:
main → all drafts → #216 → main → all drafts. Every page answered, integrity
and foreign keys were clean, and every line was the same at the end. The old
program ignores the new tables. Earlier decisions about double hotels keep their
effect. The VPS installer backs up every database
before an update.

## Found on the way

- **T190 let a replaced link leak.** The guest's bank transfer page showed the
  current link, so whoever had been sent the old messages could follow it to
  the new one. `TestReplacedLinkStaysDead` fails without the fix. Never live.
- **The comparison would have shown Wi-Fi, parking and pool twice** once hotels
  answered them. One row now, with whose word it is.

## Switched off until the owner decides

| Setting | What it does | While it is unset |
|---|---|---|
| `HMS_LINK_DAYS` | New private links stop this many days after check-out (at least 90) | They work for as long as the booking exists |
| `HMS_HELP_KEEP_DAYS` | The words of requests that are over are emptied (at least 90) | They are kept |
| `HMS_REVIEW_APPEALS=1` | A guest may ask once for a second look at a removed review | The guest isn't told; an admin can put it back |

Also to decide: who answers for ghms.ng when a guest asks it to look.

## The 46 checks

"Pass" is an automated test unless it says otherwise.

| # | Check | Result | Evidence or reason |
|---|---|---|---|
| G01 | Latest combined tests | Pass here | `go vet`, `go test -race ./...` with the development driver; GitHub runs the shipped one on each draft |
| G02 | Exact difference after each merge | Waiting | Nothing merged yet. Each draft contains the one below it whole |
| G03 | Old link at every private address | Pass | `TestReplacedLinkStaysDead`: eight addresses, and two pages that could lead on |
| G04 | Ending and getting back in | Pass | `TestPrivateLinksEnd`, `TestLostBookingCode`, `TestLostBookingCodeByEmail` |
| G05 | Another hotel's booking | Pass | `TestFrontDeskAnswersAGuest` |
| G06 | Replaced by several at once | Pass | Four at once: one link works, three a day at most |
| G07 | Not kept, passed on or listed | Pass | Headers checked at every address, found or not |
| G08 | Taking a request, other hotels | Pass | `TestWorkingOnRequestsTogether` |
| G09 | Two at once; opened again | Pass | Same, and `TestGuestHelpFromAskToSolved` |
| G10 | The SMS company took it, its answer was lost | Partial | It is tried again, so a guest can get two. We don't promise exactly one |
| G11 | Hotel PC without internet | Pass | `TestFrontDeskAnswersFromTheHotelPC` |
| G12 | Refund not known | Partial | Shows what the hotel recorded and still owes. "Failed" doesn't exist in the records (accounting) |
| G13 | Seven days for an invitation | Pass | `TestInvitationWindow`: the last second, the boundary, a fast clock |
| G14 | A removed review looked at again | Pass, off | `TestReviewAfterCheckout` |
| G15 | Few reviews | Pass | `TestWhatGuestsSay`, `TestReviewSpread` |
| G16 | HTML in reviews, answers and requests | Pass | `TestReviewAfterCheckout`, `TestHotelFacts`, `TestGuestHelpFromAskToSolved` |
| G17 | 100,000 reviews | Pass | The page of a hotel with 50,000 of them took 39 ms here, 18 KB before compression, with the development driver; on GitHub, with the slower shipped driver and the race checker, 3 seconds. The test kept in the project uses 10,000 and checks what the database reads. Not measured on a server like the live one |
| G18 | A part not rated | Pass | `TestReviewSpread` |
| G19 | An old answer | Pass | Shows its month; the owner is asked again after six months |
| G20 | The hotel says two things | Pass | Guests are told to ask until both agree |
| G21 | Unanswered question | Pass | Listed as "Not known yet" |
| G22 | Private details in public answers | Pass | Card numbers are removed; staff names, notes and marks never reach the guest |
| G23 | The same total everywhere | Pass | `TestCompareHotels`, `TestCompareSeveralRooms` against the results page |
| G24 | Unknown in a comparison | Pass | Never a zero or a no |
| G25 | Several rooms | Pass | `TestCompareSeveralRooms` |
| G26 | Phone, no JavaScript | Pass | `TestGuestTrustBrowser` |
| G27 | One name in several states | Pass | T187 on main |
| G28 | 300 questions written by people, real directory | **Blocked** | Needs two people, and the check run on the live copy |
| G29 | How sure a landmark is | Pass | T187 (#209) and the location contract (#202), on main |
| G30 | A second person checks a pin | Pass | #208 on main; no people have done it yet |
| G31 | Poor GPS | Partial | Not tried on a phone |
| G32 | 299 pins checked | **Blocked** | The tools and `docs/map-pilot.md` are ready; needs people on site |
| G33 | A double taken back | Pass | `TestTakingBackADouble`, `TestDoubleLeadsToTheOneKept` |
| G34 | No map | Partial | A damaged map file is covered |
| G35 | Private pages out of search engines | Pass | G07, `TestRobotsLetSearchEnginesSeeNoindex`, `TestEveryPageInTheSiteMapIsReady` |
| G36 | Search engine data matches the page | Pass | `TestHotelFacts` |
| G37 | Search Console sample | **Blocked** | Needs the owner's export; steps in `docs/search-console.md` |
| G38 | 200% zoom | Pass | The new guest pages at 320 px with text at twice the size |
| G39 | Keyboard | Pass for the staff screen | Guest pages are plain links and forms |
| G40 | Safari and Firefox | **Blocked** | Can't be installed here |
| G41 | Screen reader | **Blocked** | Needs a person. axe-core's WCAG 2.2 A and AA rules find nothing on the new screens, which is not conformance |
| G42 | Slow internet | Partial | Page sizes are tested; no phone, so no loading times are claimed |
| G43 | Search follows a change | Pass | A review or an answer marks the hotel to be read again; tested for the page itself, by trigger for search |
| G44 | 10,000 requests | Pass | `TestHelpListsStayQuick` |
| G45 | Everything at once in 2 GB | **Blocked** | Agent 2's tools (#200) and a test server |
| G46 | A real hotel | **Blocked** | |

Run the browser check with
`CHROMIUM=/path/to/chrome go test -tags uicheck -run TestGuestTrustBrowser ./internal/e2e`;
`HMS_AXE` adds the accessibility rules and `HMS_SHOTS` a folder for pictures.

## Not done, and why

- **Reasons beside each search result.** Search says what it understood, not
  why one hotel comes before another.
- **Public questions sent in by anyone.** They would need somebody to check
  them. Guests ask by WhatsApp or phone, and the hotel can publish the answer.
- **A map credits page.** Its wording waits for the owner; maps already carry
  the credit line.
- **Separate pins for the entrance.** The owner has to agree to collecting them.
- **Hashing private links in the database.** The same link goes into later
  messages, so the server must be able to read it. Links have about 59 bits.

9.8 is not claimed. See `guest-experience-gap-register.md` for the count.
