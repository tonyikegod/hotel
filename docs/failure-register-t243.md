# Failures found and put right: setup file, money, search, memory, outages (T243)

1 January 2027, from phases 1 to 6 of the owner's brief. Phases 7 to 10 are
T241 and T242 ([its register](failure-register-t241.md), once merged).
Everything was tried on made-up data. Nothing was run against ghms.ng.

**Severity:** A = a hotel or guest is harmed or misled, or records are at
risk. B = trouble that grows with size or stays hidden. C = annoying.

## Confirmed: failed or was measured before, put right now

| # | Sev. | Where | What happened, and how to see it | Cause | Now | Test |
|---|---|---|---|---|---|---|
| 1 | A | Windows setup file on ghms.ng | When a newer file couldn't be saved (a full disk), it was offered all the same and the good one was deleted: no hotel could download | The result of saving was returned beside the new version and not looked at | On offer only when its signature, version and size are right, it is on the disk, and it was read back the same. The one before is kept | `TestSetupFileSurvivesEveryFailedSave` (9 ways a disk fails), `…ABadSource` (9 ways a source fails), `TestSetupFileAfterAStopWhileSaving`, `TestSetupDownloadsWhileItChanges` |
| 2 | A | Update file for hotels' computers | After a restart of ghms.ng, an older file at the source replaced a newer one | The saved file wasn't looked at first | It is, and a version never goes back | `TestHotelUpdateFileSurvives` |
| 3 | B | Both files | A file deleted from the server stayed "unavailable" until a restart; both were downloaded whole every hour to learn that nothing was new | Only memory was asked | The disk is asked again; the first bytes say which version it is | the same |
| 4 | B | Hotels' changes arriving at ghms.ng | After an outage every hotel sends its backlog at once, each up to 16 MB, all read into memory together | No limit | 32 MB at a time; others wait 10 seconds, then are asked to come back, and keep their changes | `TestEveryHotelComesBackAtOnce` (200 hotels, lost answers), `TestPushQueue` |
| 5 | A | Hotel computer on a slow line | A batch too large to arrive in time was sent again for ever, so the copy on ghms.ng stopped growing | Always 500 changes | Half as many after each failure, down to 20, and more again when it works | `TestPushGetsThroughASlowLine` |
| 6 | B | Stock value | Every report read all movements since the signed count again | No memory of earlier work | Notes of what was worked out. The database deletes a note in the same step that changes anything it came from | `TestStockNotesChangeNothing`, `TestStockNotesGoneBad`, `TestBigBooks` |
| 7 | B | Who is late | 100,000 open bills were each opened and grouped | No index held what the report needs; every bill became its own journal entry for the check beside the books | Two indexes, and the sums made in the database | `agesByHand` in every ageing test, `TestBigBooks` |
| 8 | B | Memory on ghms.ng | 1,884 MB with 1,000 hotels connected and 5,000 registered | Each open hotel kept up to 400 KB of pages that the system keeps too | 100 KB | capacity run below |
| 9 | C | Search | 14 of 67 new questions went wrong: local government areas, UNILAG and the like, "except ones with", "4 friends", "this night", "near the airport" | Not known | Read, with a line that says what was done. "Near the airport" asks which | `TestLaterQuestions`, `TestInsideTable`, `TestVague` |
| 10 | C | Capacity test | It stopped at once on GitHub's machines | It made a folder it couldn't read | Put right | the run itself |

Dates at the turn of a year, a month and a day in Lagos, on 29 February and
from a page left open overnight were **sound**; `TestStayDatesAtTheEdges` keeps
them so. Money work cut off at every single write left nothing behind, in 12
kinds of work (`TestMoneyWorkIsAllOrNothing`); nor could ten people at once pay
one bill, or give one guest's money back, more than once
(`TestMoneyRefusals`).

## Measured

With the driver we ship, on GitHub's machines, unless it says otherwise.

| Report | Before, on our test machine | Now, same machine | Now, shipped driver | Aim |
|---|---|---|---|---|
| Stock value, 1,000,000 movements, 95 of 100 under | 1,535 ms | 13 ms | 22 ms | 1,000 ms: **met** |
| The same, the first time after an update | 1,535 ms | 1,651 ms | 2,508 ms, once | – |
| The same, after an old cost is corrected | 1,535 ms | 870 ms | 887 ms | – |
| Who is late, 100,000 open bills | 323 ms | 103 ms | 206 ms | 100 ms: **not met** |
| Who is late, 100,000 bills each part paid | 986 ms | 300 ms | 625 ms | – |

The brief's 4,500 and 485 ms were from a slower machine. Nobody measured the
old code with the shipped driver. What is left of "who is late" is mostly the
check beside the books, which reads every month not closed yet; closing months
shortens it. It was kept, because it is what shows a wrong balance.

Ten minutes on 2 cores, held to 2 GB without swap, 30 rooms each:

| Hotels | Memory before | Now | Booking, 95 in 100 | Page, 95 in 100 | Processor, of one core | Open files |
|---|---|---|---|---|---|---|
| 100 | 153 MB | **138 MB** | 18 ms | 4 ms | 12% | 533 |
| 500 | 605 MB | **449 MB** | 18 ms | 2 ms | 19% | 2,580 |
| 1,000, three runs | 1,161 to 1,176 MB | **833 to 837 MB** | 30 to 49 ms | 6 to 13 ms | 41 to 70% | 5,281 |
| 1,000 connected, 5,000 registered | 1,884 MB | **1,483 MB** | 37 ms | 18 ms | 59% | 6,341 |

No failed request in the table, no "database is locked", nothing stopped for
memory. The price is more reading from files: the processor did more (59%
against 34% in the last row, though on another kind of machine). 1,483 MB
leaves little beside the system and the web server on 2 GB: **plan 4 GB for
1,000 connected hotels, as before; 2 GB is comfortable to about 500.**
10,000 registered hotels were not measured again. 100,000 directory records
are in [map-speed-t232.md](map-speed-t232.md).

A short run with the troubles of `faults.sh` (60 hotels, three outages of 40
seconds, live copies, slow readers): every booking and payment agreed on both
sides afterwards, none twice, no room twice.

## Each kind of failure in the brief, and what shows it

| Failure | Shown by |
|---|---|
| Program killed, VPS or hotel PC restarted | `tools/drill/drill.py` on Linux and Windows, `TestMigrationCrashRecovery`, `TestSetupFileAfterAStopWhileSaving` |
| Internet away, answers lost or sent twice, copying cut off | `TestLongOutageThenSyncOnce`, `TestEveryHotelComesBackAtOnce`, `TestRunningPushRecoversAfterCloudRollback`, `TestReplicaMatchesSource` |
| Full disk, database locked | `TestMoneyWorkIsAllOrNothing`, `TestReadThenWriteWaitsForOtherWriters` |
| An older copy put back | `TestPushCursorRejectsUnsafeCheckpoint`, `TestRestoredOldBackupDoesNotOverwriteCloud`: it stops and says what to do |
| A damaged backup, a restore cut off | the restore checks the file first and refuses it; `TestRestoreRejectsNonHMSFile`, `TestRestoreGoesOnAfterACut`: an empty hotel is never opened in its place |
| A code that has ended, another computer with the same hotel | `TestConnectingSaysWhatWentWrong`, `TestPairingNewMachineRevokesOld` |
| Windows: new, over an old one, from `C:\HMS`, repair, remove without losing records | `windows-setup.yml` on a real Windows machine (T240); last run passed on 1 January 2027 |

## Search and the map

- The fourth question set ([fourth.txt](../internal/guide/made/fourth.txt))
  comes from the brief. **First score, before any change: 53 of 67, 79%.** Now
  67. The 390 frozen questions stay at 390. All were written by the program
  that works on search, so none of this is the 99% the brief asks for.
- We have no borders of local government areas. Where one town is plainly the
  seat we show that town; else the whole state, and the page says so.
- **99% for the map is not verified.** The tools are there and were not
  changed: the 200-hotel pilot ([map-pilot.md](map-pilot.md)), the audit of 299
  exact positions that two people check blind, and the form for people's own
  questions ([search-people.md](search-people.md)). They need people. Accuracy
  and coverage are kept apart, and no position was made up.

## Needs the owner, or the real world

- **Accountant:** posting stock into the books stays off.
- **Owner:** one report for several hotels needs each owner's written yes and
  the rules in [finance-final-gap-closure.md](finance-final-gap-closure.md).
- **Not built, and only described:** files attached to bills (who may see
  them, how long they are kept, and how large they may be have to be decided
  first), moving assets between places, writing their value down, and paying
  salaries out.
- **24 hours on a test server**, with the load from a second machine: not done,
  there is no such server. The steps are in
  [stability-final-proof.md](stability-final-proof.md) under T173; run
  `tools/loadtest/faults.sh <work folder>` beside it.
- **Real Windows computers:** SmartScreen, virus checkers, a power cut.
