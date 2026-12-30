# Money, bookings and release: what is proved (30 December 2026)

Written for the owner and for whoever reviews this next. It says what was
built, which test shows it, and what nobody has shown yet. A passing test
uses made-up data. It is not a real hotel, a real bank or an accountant's
opinion, and no score is claimed here.

Run any Go test below with `go test -count=1 -race -run '<name>' ./...`. The
whole set runs on GitHub for every pull request and for main.

## 1. What was built

| Brief | What a hotel gets | Where | Still open |
|---|---|---|---|
| F1 accounts speed | Accounts open faster when months are left open | T199, `books_totals.go` | Not measured on the VPS or with 1 million entries. A month with nothing closed for three years takes 1.1 s; the goal was 1 s |
| F2 bank statements | A statement is matched line by line and the result kept. Nothing is posted | T200, `bank.go`, `bankfile.go`, hotel migration 0044 | Real bank files; the accountant's check; ageing of what companies owe |
| F3 cash shifts | A payment stays in the shift it was taken in; money with no shift open is listed | T198, `shifts.go`, hotel migration 0043 | A manager's approval of a shortage |
| F4 suppliers and stock value | Nothing new. The comparison tools in `internal/financeops` stay switched off | | The accountant's rules |
| F5 equipment and budgets | Nothing new | | The accountant's rules, and what the owner wants to plan |
| F6 changing room | One bill, both rooms named on it, and each room's nights stay in the accounts | T176, hotel migration 0042 | A hotel's own check |
| F7 the right Paystack account | The account is kept with the payment and compared with Paystack's answer | T192, platform migration 0046 | One small real payment |
| F8 refunds | Followed until the hotel's bill or Paystack says they are done. Never more than the guest paid | T192, T201 | Who may approve refunds through ghms.ng's own account; a real refund |
| F9 travel-site calendars | An incomplete calendar no longer frees rooms | T46, `ical.go` | Real calendars from each site; a direct link needs their contract |
| F10 security | Existing tests rerun; new routes are in the access matrix | | An outside reviewer |
| F11 releases and recovery | A signed release is checked before it is published; recovery drills on Windows and Linux; old and new versions tested together | T01, T174, `mixed_version_test.go` | The real signing key; a real PC and a pulled plug |
| F12 speed on the server | The scripts refuse unsafe runs and watch for 24 hours | T167, T173, `docs/operational-proof.md` | A separate test server |

## 2. The 67 checks

| | What | Result | Test or evidence | Limits |
|---|---|---|---|---|
| F01 | Full checks on main | Proved per merge | GitHub `CI` on each main commit, listed in the register | Go 1.27, real driver, race checker; synthetic data |
| F02 | Stale and stacked merges | Proved | Each candidate had the latest main merged in and was checked on that exact commit | Register below |
| F03 | Migration numbers | Proved | No two open pull requests share a number (list below); applied by `TestReplicaMatchesSource` and every test | Hotel 0042–0044, platform 0046 |
| F04 | Old database, new program | Proved | `TestUpgradeFromBeforeBookingIndexes`, `TestBillRequestMigrationKeepsBills`, `TestPosExtrasMigration` | Databases with data in them. The older program on the newer database: `TestMixedVersions` |
| F05 | Debits equal credits | Proved | `TestBooksAgreeWithEveryBill`, `TestStatementsWhateverHappens`, `TestJournalRules` | Random synthetic months |
| F06 | Overflow | Proved | `TestNumberedRejectsOverflow`, `TestJournalRules` | Limits of a 64-bit kobo |
| F07 | The same request twice | Proved | `TestPressedTwiceSavedOnce`, `TestRefundsStayWithinPayments`, `TestPaymentRequestRecordedOnce` |  |
| F08 | The same request, other details | Proved for bills (new) | `TestRefundsStayWithinPayments` | Was silently accepted before T201 |
| F09 | Entries from another hotel | Proved for logins; no posting route takes a hotel ID | `TestStaffTokenNeverCrossesHotels`, `TestAccountingV1Settlement` | One database per hotel |
| F10 | Closing and reversing | Proved | `TestClosedMonthStaysAsItWas`, `TestJournalRules` |  |
| F11 | One revision for all statements | Proved | `TestMonthWorkedOutByHand`, `TestStatementsWhateverHappens` | All read in one transaction |
| F12 | Ledger speed, 100,000 and 1 million | 100,000 measured; 1 million not run | `TestLedgerSpeed` | Shared GitHub machine, not the VPS |
| F13 | Statement added twice | Proved (new) | `TestBankStatementAgainstTheBooks` |  |
| F14 | Statement balances that don't add up | Proved (new) | `TestBankStatementAgainstTheBooks` |  |
| F15 | Unreadable statement files | Proved (new) | `TestReadBankFile` | Made-up files only |
| F16 | Two entries that fit | Proved (new) | `TestBankStatementAgainstTheBooks`, `TestSameReference`, `TestBankMatchRace` | Left to a person |
| F17 | Part of a payment | Proved (new) | `TestBankStatementAgainstTheBooks` |  |
| F18 | Bank charges | Proved (new) | `TestBankStatementAgainstTheBooks` | Written as a journal, never by matching |
| F19 | What is owed, against its control account | Guests: proved. Companies and suppliers: not built | `TestOpenBillsMatchTheBills`, `TestBooksAgreeWithEveryBill` | Needs the accountant's mapping |
| F20 | Payment in the second a shift closes | Proved (new) | `TestPaymentsRaceTheClose`, `TestPaymentsStayInTheirShift` |  |
| F21 | A closed shift's payments never change | Proved (new) | `TestPaymentsStayInTheirShift`, `TestShiftDetailAfterClose` | Older shifts still go by time, and say so |
| F22 | Supplier bill for part of a delivery | Shadow only | `TestReview`, `TestPurchaseAgainstHotel` | Compares, never posts |
| F23 | One bill across two orders | Shadow only | `TestOrderHistory` | Same |
| F24 | Goods sent back, credit notes | Shadow only | `TestOrderHistory`, `TestReview` | Same |
| F25 | Approved opening stock value | BLOCKED: accountant |  | Nothing switched on |
| F26 | Stock of unknown value | Shadow only | `TestWeightedAverage` |  |
| F27 | Stock neither made nor lost | Proved for quantities; value in shadow | `TestConservation`, `TestDepartmentBalances` |  |
| F28 | Hotel offline, then sent | Proved | `TestLongOutageThenSyncOnce`, `TestCompactionReplayAndRestore` |  |
| F29 | Depreciation twice | Not built |  | Written by hand as a journal today; the closing screen warns when a month has none |
| F30 | Changed budgets | Not built |  | Waits for the owner and accountant |
| F31 | Missing figures in reports | Shadow only | `TestProjectedCash`, `TestAnalyticalControls`, `TestIncompleteGroup` |  |
| F32 | Several hotels in one report | Scope proved in shadow | `TestSameScope`, `TestOwnerLoginNeverCrossesHotels` |  |
| F33 | Both rooms on bills after a move | Proved (new) | `TestMoveKeepsEachRoomsIncome`, `tools/uicheck/room_move.py` | Bill and invoice, in a browser |
| F34 | Moving against an online hold | Proved | `TestRoomMoveRaces`, `TestMovesAtRandom` | 10,400 random steps |
| F35 | Cancelling against checking in | Proved (new) | `TestMoveRaces` | 15 rounds, race checker |
| F36 | Two programs, one last room | Proved | `TestLastRoomAcrossTwoPrograms` | Two copies of the program on one database, in one test process |
| F37 | Payment to another Paystack account | Proved (new) against a fake | `TestPaymentToAnotherAccountIsNotConfirmed` | BLOCKED for a real payment |
| F38 | Provider silent or unclear | Proved (new) against a fake | `TestPaystackSilentAboutTheAccount`, `TestUnpaidCheckoutIsLeftAfterAFewQuestions` |  |
| F39 | Payment notice twice | Proved against a fake | `TestCheckoutReplaysAndSettlement` |  |
| F40 | Late payment | Proved | `TestHoldExpiryAndLatePayment`, `TestScenarioLatePaymentForASoldRoomIsFlagged`, `TestPaymentNobodyToldUsAboutIsFound` |  |
| F41 | Hotel offline | Proved | `TestEdgeHotelOnlineOfflineBooking` |  |
| F42 | Expired hold | Proved | `TestHoldEndsWhileConfirming`, `TestHoldExpiryAndLatePayment` |  |
| F43 | Part of a refund | Proved (new) | `TestRefundsStayWithinPayments`, `TestRefundOnTheBillClosesTheMatter` | Recorded by the hotel; ghms.ng sends none |
| F44 | Two refunds at once, over the limit | Proved (new) | `TestRefundsStayWithinPayments` | Eight desks at once; exactly three may go |
| F45 | Refund not confirmed | Proved (new) against a fake | `TestPaystackRefundNotices` |  |
| F46 | The same refund twice | Proved (new) | `TestRefundsStayWithinPayments`, `TestPaystackRefundNotices` |  |
| F47 | Calendar with only some bookings | Proved | `TestCalendarRejectsIncompleteOrAmbiguousSnapshots` |  |
| F48 | A calendar that is really empty | Proved | `TestCalendarCompleteSnapshotCompatibility` |  |
| F49 | Calendar delay | Known limit |  | A travel site can sell a room before its next calendar is read. No promise of zero double sales there |
| F50 | Calendar links to private addresses | Existing guard, no new test |  | `internal/cloud/ical.go`; belongs in the security review |
| F51 | Tampered release | Proved with a throwaway key | `cmd/sign-release` tests, `Release rehearsal` on GitHub | BLOCKED: the real signing key |
| F52 | New platform, older hotel PC | Proved for one step | `TestMixedVersions` with programs built from main before this work (9f702cd) and after it | Older PC, newer platform; the other way; update in place; put back after an update. Development database driver |
| F53 | Damaged backup | Proved | `Drill` on GitHub, `TestRestoreRejectsNonHMSFile` |  |
| F54 | Recovery on Windows | Proved on a GitHub machine | `Drill` (windows-latest) | A stopped program, not a power cut |
| F55 | Recovery on Linux | Proved on a GitHub machine | `Drill` (ubuntu-latest) | Same |
| F56 | Figures after a restore | Proved | `TestBackupRestoresIdenticalData`, `TestReplicaMatchesSource`, `TestBankStatementAgainstTheBooks` |  |
| F57 | Hotels kept apart | Proved | `TestStaffTokenNeverCrossesHotels`, `TestPublicPagesShowOnlyTheirHotel`, `TestPoolOpensOnceAndKeepsHotelsApart` |  |
| F58 | Staff giving themselves more rights | Proved | `TestRoleAccessMatrix`, `TestManagerCannotEscalateThroughAPI` |  |
| F59 | Private data in pages and copies | Proved for the listed cases | `TestPowerDevicesReplicateWithoutKeys`, `TestNothingPrivateIsPublic` | Not an outside review |
| F60 | One busy hotel slowing others | Partly | `TestPoolUnderLoadLosesNothing` | Not run on the real server size |
| F61 | 2 GB limit | Earlier synthetic runs only | `docs/capacity-driver-2026-12-20.md` | BLOCKED: a separate test server |
| F62 | Mixed work on that server | BLOCKED | `tools/loadtest`, `docs/operational-proof.md` | Scripts ready |
| F63 | 24 hours without stopping | BLOCKED | `tools/loadtest/monitor.py` | Script ready |
| F64 | Real hotel PC, printer, power cut | BLOCKED |  |  |
| F65 | Two weeks at a real hotel | BLOCKED |  |  |
| F66 | Independent accountant | BLOCKED |  |  |
| F67 | Independent security review | BLOCKED |  |  |

## 3. Defects found on the way

1. A lost Paystack notice and a closed page meant a paid booking was dropped
   after a day, with nobody told (T192).
2. A refund of any size could be recorded, and two at once could both go
   through (T201).
3. After a change of room, income of nights already past moved to the new
   room's type, even in a closed month (T176).
4. A payment in the second a shift closed counted in the closed shift; money
   taken with no shift open was in nobody's handover (T198).
5. The first version of the calendar check would have refused ordinary Google
   Calendar exports, so new blocks would have stopped arriving (T46).
6. A repeated request with another amount was taken for the same one (T201).

## 4. Pull request #75, compared

#75 (14 December) lets each hotel be paid straight into its own account at one
of five payment companies, and ends ghms.ng's part in guest payments. It can't
be merged as it is: it is 16 days behind, changes 52 files, many since
rewritten, and its platform migration number, 0018, is taken in main.

| In #75 | Now |
|---|---|
| Check amount, currency and reference with the provider | In main since; the receiving account is added by T192 |
| Ask again when the notice is lost | T192, for Paystack |
| Each hotel's own keys, kept encrypted | Not in main. Worth rebuilding if the owner chooses this |
| Flutterwave, Kora, OPay, Moniepoint | Not in main. Each needs a contract and a real test |
| No guest money through ghms.ng; paid placements stopped | A business decision, not taken here |
| New theme | Replaced by the later design |

It is left open and unchanged, for the owner to decide.

## 5. For the owner to decide or arrange

1. **Accountant:** confirm the rules in `docs/accounting-engine-roadmap.md`,
   section 7, before any stock value, equipment or supplier posting.
2. **Paystack:** one small real payment and refund, and switch on refund
   notices for the webhook address already in use.
3. **Refunds through ghms.ng's own Paystack account:** who may approve one, and
   who carries the loss if a hotel has been paid out already.
4. **#75:** should hotels be paid directly, and through which companies?
5. **A test server** of 2 CPUs and 2 GB, with a second machine to send the load.
6. **Signing key** for releases, kept offline.
7. **One willing hotel** for two weeks: a real PC, printer and power cut.
8. **An outside security reviewer.**
9. **Goodwill money** above what a guest paid now has to be recorded as an
   expense, not a refund. Say if that is wrong for your hotels.

## 6. Going back

Every merge can be undone by reverting its merge commit; the server then
installs that version by itself once its checks pass. New columns and tables
stay in the databases and the older program ignores them, which
`TestMixedVersions` shows for the hotel program. Two things to know:

- **planned room moves:** the older program knows only the room a guest is in,
  so it would sell the room they are due to move to. Before going back past
  #198, drop the moves still to come (Home and the room board list today's);
- a payment confirmed by T192 stays confirmed.

## 7. Merge register, 30 December 2026

Every commit below was checked on GitHub before it was merged, and main's own
run passed before the next one.

| Pull request | Commit in main | Note |
|---|---|---|
| #200 recovery and capacity tools | `36ec72f6` | tools and documents only |
| #203 release checks | `c8b1bab4` | |
| #198 changing room | `58e96b15` | hotel 0042 |
| #212 guest help (Agent 1) | `99b31ff4` | main's first run hit the 30 minute limit on a slow machine; the second passed |
| #232, holding #210, #228, #221, #229, #230 and #219 | `ec31ac53` | hotel 0043 and 0044, platform 0046 |
| #233 slowest tests on their own machines | this document's own merge | a run now takes about 15 minutes, not 22 to 45 |

Not merged, and why:

- **#213, #215, #216, #222 to #226:** Agent 1's guest work, for Agent 1 to land.
- **#217, #218, #220, #227:** small repairs from another agent, outside this
  brief.
- **#75:** section 4.

The server installs a commit by itself after its checks pass. Whether it did
can be read on the server with `cat /etc/hms/deployed-commit`; it couldn't be
seen from where this was written.
