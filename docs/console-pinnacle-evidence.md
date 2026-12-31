# The platform console: look, menu and evidence (T230)

Base: main `b954b67`, 31 December 2026. Branch `feature/T230-console`. Only
the console's own page, styles and scripts changed: no address, permission,
database table or server answer. Going back is running the version before.

**No score is claimed.** What was measured is below, and what wasn't is at the
end.

| Before | After |
|---|---|
| ![](design/shots/console-before-1280.png) | ![](design/shots/console-1280.png) |

| Dark | Phone |
|---|---|
| ![](design/shots/console-dark-1280.png) | ![](design/shots/console-390.png) |

## What changed

- **Menu.** 38 screens in one list that needed scrolling are now nine areas.
  One is open at a time. A closed area shows how much waits inside it. An
  account with fewer than 13 screens sees them all. Every address is the same,
  so old links and saved lists work.
- **Search or go to (Ctrl K, or /).** Finds a screen, a hotel, a record, a
  phone or a payment from any screen. It uses the search the server already
  had, so each account finds only what it may open.
- **Overview.** "Needs a person" comes first: server faults, guests waiting,
  money and late follow-ups, then records. What is empty is only named. All
  the older numbers are still there, under "Every number".
- **Look.** The night-blue menu of the staff app, in the console too. Brass
  marks only where you are and what waits. Numbers sit in one panel, tabs are a
  line under the open one, and tables lost their grey bars.
- **Light and dark.** As the device is, until the person chooses.

## A fault found on the way, and put right

Opening a directory record showed its name, address, town and LGA boxes
**empty**. A smaller list inside the page ran the record's own code with the
wrong answer. Someone who typed only the name and state and pressed Save would have
wiped the address, town and map position. It is in main until this is merged. Guarded by
`TestConsolePage` and by the browser check.

## Colours, sizes and parts

All in the first lines of `console.css`; a dark value stands beside each.

| Name | Use |
|---|---|
| `--night`, `--brass` | the menu; where you are and what waits |
| `--btn`, `--blue`, `--soft` | the main button; links; what is chosen |
| `--good`, `--warn`, `--bad` with `-bg` | always beside a word, never colour alone |
| `--bg`, `--card`, `--fill`, `--line` | page, panels, quiet fills, hairlines |

Parts: `.kpis` (numbers), `.tabs`, `.list` with `.th` (a table on a computer,
cards on a phone), `.line` (a row that opens something), `.chip` (a state in
words), `.modal` and `.modal.side` (windows), `.note`, `.empty`, `.skel`.

## Checked

`tools/uicheck/console.py` starts the program with made-up hotels and opens
every screen. In Chromium:

| Check | Result |
|---|---|
| 38 screens at 390 and 1280 px, light and dark, WCAG 2.2 A and AA rules a program can check | no fault |
| The same at 320, 360, 768, 1024, 1440 and 1920 px: no sideways scrolling, every control has a name, no small button on a phone | no fault |
| Five kinds of account: 38, 16, 16, 12 and 22 screens, each opens | no fault, no script error |
| 14 daily jobs by mouse and keyboard: find a hotel, close it and keep the search, Back, reload, colours, offline, the whole menu at 1280 × 700 | all pass |

Opening a screen until its content shows, one run each, same machine, ms:

| Screen | 11,000 before | after | 20,000 before | after |
|---|---|---|---|---|
| Overview | 32 | 24 | 37 | 30 |
| Hotels | 60 | 79 | 61 | 90 |
| Directory | 68 | 67 | 81 | 58 |
| Review | 39 | 34 | 55 | 40 |
| Places | 89 | 107 | 149 | 143 |
| Data quality | 107 | 80 | 151 | 112 |
| Positions | 41 | 35 | 37 | 39 |

One run each, so differences under about 30 ms mean nothing: the server's work
is the same.

First visit, compressed: 118 KB before, 123 KB now (the limit is 150 KB).

```bash
go build -tags devsqlite -o hms ./cmd/hms
HMS_AXE=axe.min.js python3 tools/uicheck/console.py --hms ./hms --themes light,dark --shots shots
```

## Every screen, and who may open it

The server decides on every request; the menu only follows it.

| Area | Address | Screen | For | Account area |
|---|---|---|---|---|
| Overview | `#/home` | Platform overview | What needs a person today, and how the platform is doing | hotels or guide |
| Hotels | `#/hotels` | Registered hotels | Hotels that signed up to run on ghms.ng | hotels |
| Hotels | `#/signups` | Registrations | Sign-ups that were started and not finished | support |
| Hotels | `#/setup` | Setup progress | What each registered hotel still needs before guests can book | hotels |
| Hotels | `#/tasks` | Follow-ups | What we promised to do for a registered hotel | support |
| Hotels | `#/messages` | Messages sent | SMS, email and WhatsApp sent for hotels | hotels |
| Hotels | `#/notices` | Notices to owners | News on the owners’ dashboard | hotels |
| Directory | `#/directory` | Hotel directory | Search and check the hotel records we imported | guide |
| Directory | `#/review` | Review queue | Check who hotels are, where they are and what we may show | guide |
| Directory | `#/publish` | Publishing | Which records may be public, and why others may not | guide |
| Directory | `#/quality` | Data quality | How complete the records are, and tools to mend many at once | guide |
| Directory | `#/photos` | Photo centre | Publish the hotels’ photos, mend them, and take them back | guide |
| Directory | `#/imports` | Import centre | Start, watch and check imports | guide |
| Directory | `#/places` | Places | States, towns and LGAs: what we list and who has joined | hotels or guide |
| Map | `#/pindesk` | Pin desk | Put hotels on the map, one after the other | guide |
| Map | `#/positions` | Hotel positions | Which hotels can be found by distance, and proposals to check | guide |
| Map | `#/checker` | Hotel checker | Compare records with the web and our own map, and audit the map | guide |
| Guests | `#/guesthelp` | Guest help | Guests who asked ghms.ng to look because their hotel had not answered | support |
| Guests | `#/enquiries` | Enquiries | Messages, demo requests and reports from the site | support |
| Guests | `#/reviews` | Guest reviews | Reviews guests left after a stay | support |
| Money | `#/money` | Subscriptions | What hotels owe and pay ghms.ng | money |
| Money | `#/income` | Income ahead | What subscriptions should bring in, and trials that end soon | money |
| Money | `#/payments` | Guest payments | What guests paid hotels online. This money belongs to the hotels | money |
| Money | `#/featured` | Featured hotels | Hotels shown first in their state | marketing |
| Growth | `#/leads` | Hotel follow-up | Listed hotels on their way to registering | guide |
| Growth | `#/visits` | Visitors | Who visits ghms.ng and what they look for | guide |
| Growth | `#/site` | Google and adverts | Search engines, shared links and tracking | marketing |
| Growth | `#/jobs` | Hotel jobs | Job adverts and people looking for work: take down what breaks the rules | support |
| System | `#/health` | System health | The server, its jobs and its backups | health |
| System | `#/delivery` | Integrations | SMS, email, WhatsApp, Telegram and Paystack | all |
| System | `#/admins` | Admin accounts | Who may sign in here, and what they may do | all |
| System | `#/audit` | Admin activity | Everything admins changed | all |
| System | `#/team` | Team | Who did what | all |
| System | `#/month` | Month report | One month beside the one before it | all |
| System | `#/held` | What we hold | Every table and the space it uses | all |
| My desk | `#/search` | Search everything | Hotels, records, phones, payments, notes and more | anyone signed in |
| My desk | `#/notes` | Notes and labels | What we know and want to remember | anyone signed in |
| My desk | `#/account` | My sign-in | Your authenticator app and where you are signed in | anyone signed in |

## Ten jobs, and the way there

| Job | Now |
|---|---|
| Find a hotel you know | Ctrl K, its name, Enter |
| What must I do today? | Overview, "Needs a person" |
| Why can't guests book this hotel? | Open it: the reason is under its state |
| Late follow-ups | The brass number on Hotels, then Follow-ups |
| Settle a possible double | Overview, Possible doubles |
| Put a hotel on the map | Map, Pin desk |
| Check a guest payment | Money, Guest payments |
| Answer a waiting guest | Guests, Guest help |
| Is the server well? | Overview, "Platform readiness" |
| Who changed this? | System, Admin activity |

## Not done, or not proved

- **Safari, Firefox, a screen reader and real phones:** not available here.
- **Real operators:** nobody timed real work before and after.
- **The insides of the longer forms** (prices, integrations, adverts) got the
  new look but not a new order.
- **New figures** such as age of the hotels' copies: they need answers from the
  server that don't exist yet, so nothing is shown in their place.
- **The pin desk's map** wasn't seen here: there is no map file on this
  machine. Its frame and buttons were.
