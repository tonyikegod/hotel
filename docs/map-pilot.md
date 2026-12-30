# The 200-hotel map pilot (T175): how to run it

The pilot checks the map against real hotels. People check them. The
software only draws the sample and adds up the results, and it never changes
a hotel.

## 1. Draw the sample (the owner or an admin)

On the VPS, with the owner's approval:

```bash
hms locate pilot-sample -data /var/lib/hms -seed 2026 -n 200 -out pilot-2026.csv
```

- **Same seed, same list.** The same seed and the same directory always give
  the same 200 hotels. Write the seed down. Another seed gives another list.
- **Which hotels.** The sample comes only from published directory hotels.
  Registered hotels, drafts and archived ones are never in it.
- **How the places are shared.** Each "stand" gets an equal share:
  - a checked building;
  - a checked street;
  - a checked area;
  - a proposed building;
  - a proposed street;
  - two or more places (conflict);
  - weak (a name and little else);
  - no position at all.

  A stand with fewer hotels passes its unused places to the others.
- **States.** Inside each stand, states take turns, so no single state fills
  the sample.
- **What the file holds.** Each hotel's original address, its stand, how much
  address it has, the position shown or proposed, and the source. It holds no
  phone numbers.

## 2. Give each reviewer a copy

Two reviewers per hotel is best. If possible, a reviewer shouldn't see the
other reviewer's file. Each reviewer fills in these columns, one line per
hotel they check:

| Column | What to write |
|---|---|
| `reviewer` | your name or initials |
| `verdict` | one word from the list below |
| `true_lat`, `true_lng` | where the hotel really is, if you found it and the position was wrong or missing |
| `evidence` | how you know: `visit 30 Dec`, `call to the hotel`, `satellite + street sign`, `hotel's own photo` |
| `minutes` | about how long it took |
| `notes` | anything odd: another branch, a new name, closed |

The verdicts:

| Verdict | When |
|---|---|
| `building` | the position is on the hotel's building or gate |
| `street` | it is on the right street, not the building |
| `area` | the right area of town, not the street |
| `wrong` | somewhere else in the right town |
| `town` | the wrong town or state |
| `none` | no position, and you couldn't find the hotel either |
| `found` | no position, but you found where it is (fill in `true_lat`, `true_lng`) |
| `unsure` | you can't tell; that is a fine answer |

Rules for reviewers:
- **Building or street.** Say `building` only if you saw the building itself.
  If you can only tell the street, say `street`.
- **Pictures.** Don't use Google Maps' or anyone else's pictures as proof you
  copy from. Use them only to look, and write what you saw in `evidence`.
- **Calls.** Don't message or call a hotel unless the owner agreed to it.
- **Privacy.** Keep the file private. It is for checking, not for sharing.

## 3. Add the results up

```bash
hms locate pilot-report -data /var/lib/hms -seed 2026 -n 200 -file ada.csv,tunde.csv -out pilot-report.md
```

- **How each hotel counts.** Each hotel counts once. If reviewers disagree,
  the hotel counts as inconclusive: never as the answer someone preferred.
- **Showing the numbers.** Every percentage is shown with its count, for
  example "38 of 41 (93%)".
- **Typos.** A verdict that isn't in the list stops the report, so a typo is
  never counted as an answer.

The report gives:
- coverage;
- building accuracy (proposed and checked);
- street accuracy;
- the false building-pin rate;
- the wrong town or state rate;
- the conflicting and unlocated shares;
- reviewer agreement;
- the inconclusive share;
- the kinds of error found.

## 4. Act on it

- **Corrections.** Use the console's own review (Map positions, Needs a
  closer look, or the Pin desk). It keeps who decided what, and when.
- **Mistakes the software made.** Turn each one into a test before it is
  fixed (`internal/guide/locate_*_test.go`).
- **Growing the pilot.** Go to bigger batches only after the owner has read
  the report.

## What the pilot can't prove

- **Street is not building.** A right street position says nothing about the
  building.
- **Per stand, not overall.** The sample gives each stand an equal share, so
  its percentages are per stand, not for the whole directory.
- **Tooling, not accuracy.** A pilot run on made-up data
  (`TestPilotSampleAndReport`) proves the tooling works, not that the map is
  right.
