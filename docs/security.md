# Security check, 18 December 2026 (T84)

What was looked at, how, and what is still open. Automated tests and reading the code only: nobody outside the project has tried to break in. Run the tests with `go test -race ./...`.

| Question | Answer | Proof |
|---|---|---|
| Can one hotel's staff reach another hotel? | No. Every staff request is tried with another hotel's login | `TestStaffTokenNeverCrossesHotels` |
| Can one owner see or change another hotel? | No. Every `/owner/api/` request in the source is tried with another owner's login, and the other hotel is compared before and after | `TestOwnerLoginNeverCrossesHotels` |
| Does each role see only its part? | Yes, recorded request by request | `TestRoleAccessMatrix`, `TestReviewerSeesOnlyTheGuide` |
| Do public pages give away private data? | No | `TestPublicPagesShowOnlyTheirHotel`, `TestNothingPrivateIsPublic`, `TestSuggestionsShowOnlyPublicHotels` |
| Can passwords and codes be guessed? | Slowed and locked out; SMS codes expire and allow five tries | `TestLoginLimits`, `TestLoginLockout`, `TestClaimRules` |
| Can a payment be faked or counted twice? | No. Paystack's signature is checked, the amount is asked for again, and a reference counts once | `TestPayNowOnlineAndWhileHotelOffline`, `TestTransferDeadlinesAndLateMoney`, `TestHotelSubscriptions` |
| Can a room be sold twice? | Not between the booking page and the desk. Linked calendars (Booking.com, Airbnb) are slow, so they can clash; the owner is told | `TestConcurrentHoldsNeverOverbook`, `TestDoubleSaleAlertsOwner` |
| Can somebody take a hotel that isn't theirs? | The code goes only to the number on file, then a person decides with a fresh app code | `TestClaimRules`, `TestTwoClaimsAtOnce`, `TestClaimFromPhoneToOwner` |
| Can a manager who manages staff give themselves more? | No (T93, 20 Dec 2026). Someone given "Manage staff" can only hand out permissions they hold, can't change their own role or permissions, and can't change a login that can do more than they can, so they can't make themselves admin or reset the owner's password. Before this, all of these worked | `TestManagerCannotGiveMoreThanTheyHave`, `TestManagerCannotEscalateThroughAPI` |
| Can a manager sign out, unlock or delete the role of someone more senior? | No (T94). Sign-out, unlock, clearing a PIN and deleting a role follow the same rule as T93. Each staff change is checked against the changer's permissions as they are in the database at that moment, one change at a time, so access taken away a moment earlier can't be used. Every refusal is written to the activity log | `TestManageChecksFreshAndOneAtATime`, `TestManagerCannotInterfereWithSeniorLogins`, `TestManagerCannotInterfereThroughAPI` |
| Does the front desk see the hotel's takings? | No (T94). `/today` sends money received today and bar sales only to people who may see reports; guests' own balances go to those who take payments | `TestManagerCannotInterfereThroughAPI`, `TestTodayShowsWhatGuestsOwe` |
| Can a script be put into a page? | Pages allow no inline script, and text is escaped | `TestSecurityHeadersAndBodyLimits`, `TestTrackersStayWhereTheyBelong` |
| Do secrets stay put? | Room-power keys, password hashes and card codes are never sent or shown | `TestPowerDevicesReplicateWithoutKeys`, `TestPINsStaySecret` |
| Does it come back after a loss? | Backups are opened and checked as they are made, and restored in a test | `TestVPSNightlyBackupIncludesClosedHotels`, `TestReplaceDeadHotelPC`, `TestGuestMessagesSurviveARestart` |

## Open

1. **The admin app code is optional.** Set it up for every admin: Hotel guide, Security.
2. **Off-site backups** are only as real as their setup. System health says if they are off.
3. **No outside test** has been done. Have one before large sums of guest money go through.
4. **One phone, one hotel.** An owner with two hotels needs a number for each.
5. Errors shown in System health are kept in memory and start again with the program; the server's own log keeps more.
