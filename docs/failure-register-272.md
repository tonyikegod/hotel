# Failures found and put right: room power (T245, pull request 272)

1 January 2027, from the owner's room power brief. Everything here was tried
with **pretend switches on one computer**. No real switch, Wi-Fi, electrician,
hotel or guest was involved, and nothing was sent to a live contact.

**Severity:** A = a guest or equipment is harmed or staff are misled. B =
trouble stays hidden or spreads. C = annoying.

## Seen in a test, by hand or in the code before; passes now

| # | Sev. | What happened | Cause | Now | Test |
|---|---|---|---|---|---|
| 1 | B | The failing GitHub check: a manager given the switching permission reloaded Room power and landed on Home | The app asked "may this person open Room power?" before the hotel server had said that this hotel has room power. Every person who reloaded there was hit, and on Hotel PC too | The app waits for that answer, then opens the screen | `power_governance.py` at 1280, 768, 390, 360 and 320 px |
| 2 | B | A screen already open kept its buttons after the permission was taken away (the server refused, the screen looked wrong), and did not show new ones | Permissions were read only at sign-in | An open screen follows within 15 seconds, or at once after a refusal | the same, with a second tab nobody touches; `TestPowerOverridePermissionRevokedOnExistingSession` |
| 3 | B | A request waiting its turn was still carried out after the permission was taken away or the person suspended | Checked only when the request came in | Checked again just before the command | `TestPermissionTakenAwayWhileWaiting` |
| 4 | A | A fridge, fire alarm or medical device could be switched off by a check-out, a schedule or "all off" | Nothing marked equipment that must stay on | "Must always stay on": no off command is ever sent, from any way in. Ticked by name, also for switches added before | `TestWhatMustStayOnStaysOn`, `TestMustStayOnGetsNoOffCommand` |
| 5 | B | One switch that hangs held up a guest's check-in power, and every other room, for 4 seconds or more each time | One lock for all switches | A lock for each; six at a time; silent ones are asked less often | `TestOneDeadSwitchHoldsUpNobodyElse`, `TestASilentSwitchIsAskedLessOften`, `TestEverythingAtOnceEndsRight` |
| 6 | B | When the Wi-Fi failed, the owner got one alert for each switch | Each told by itself | One message about the whole site, one when it is over, none that names a cause we can't see | `TestManySilentSwitchesAreOneAlert` |
| 7 | C | A switch by hand lasted 30 minutes, no more, no less, and couldn't be ended. A hotel PC clock set back made it last for days | One fixed time, compared only with the clock | 15 minutes to 4 hours, can be ended, and a clock set back ends it | `TestByHandEndsWhenItShould` |
| 8 | B | A wrong reading (900 kW) went into the electricity figures | No limit | Readings over 30 kW are left out; rooms without readings are named, not shown as zero | `TestEnergyReport` |
| 9 | C | The front desk was given each switch's network address and number | The same list for everybody | Only for those who set up switches | `TestRoomPowerShowsEachPersonTheirPart` |
| 10 | B | "Power on for cleaning" was announced before the switch had answered | The request was taken for the result | "Asking the switch", then what it says | `power_governance.py` |

The original assertion of the failing check is kept: a reason is required
before the button works, and the control is there after a reload when given and
gone when taken away. The button is now called "Turn on" and is one tap inside
the room, and the check also covers three more widths, a second tab, direct
requests, a cleaner, and a switch that does not answer.

**The Windows setup check** failed once on this pull request and passed on the
version before, which differed only in two documents. It clicked "Next" once,
1½ seconds after closing a message, before the window had come back. It now
waits up to 30 seconds for the button and the boxes; what it checks is the same.

**One existing test was changed on purpose.** `TestCheckoutSwitchesOffChosenTypes`
expected a fridge socket to go off at check-out. The brief forbids that. It now
expects the fridge to stay on, and to go off only after an admin removes the mark.

## Measured, old program against new

Simulated: a 2-core cloud computer, Go 1.24, one pretend switch for each room,
15 ms for each answer. "Some dead" is 1 in 10 hanging without an answer.
Checking rounds ran all the time meanwhile. 30 samples for each line (8 where
all are dead), so p99 is the slowest one.

| Switches | State | One round, old | One round, new | Switching by hand p50 / p95 / p99, old | New |
|---:|---|---:|---:|---|---|
| 100 | all well | 4.8 s | 0.8 s | 141 / 142 / 188 ms | 50 / 126 / 147 ms |
| 100 | some dead | 44.4 s | 8.8 s | 141 ms / 4.1 s / 4.1 s | 49 / 51 / 147 ms |
| 100 | all dead | over 3 min | 68 s | 16 s, not confirmed | 8 to 12 s, not confirmed |
| 300 | all well | 14.4 s | 2.5 s | 141 / 188 / 189 ms | 50 / 51 / 51 ms |
| 300 | some dead | 133 s | 23.1 s | 143 ms / 4.1 s / 4.1 s | 50 / 51 / 51 ms |
| 300 | all dead | over 3 min | **over 3 min** | 16 s, not confirmed | 8 to 12 s, not confirmed |
| 500 | all well | 24.0 s | 4.1 s | 141 / 188 / 190 ms | 50 / 51 / 54 ms |
| 500 | some dead | over 3 min | 39.2 s | 143 ms / 4.1 s / 4.1 s | 50 / 51 / 52 ms |
| 500 | all dead | over 3 min | **over 3 min** | 16 s, not confirmed | 8 to 12 s, not confirmed |

| With 500 switches | Old | New |
|---|---|---|
| Check-in p95 / payment p95, some dead | 2.2 / 1.9 ms | 2.2 / 1.7 ms |
| All known again after the trouble | 24 s | 4 s |
| Processor time, whole run, pretend switches included | 1.6 s | 1.2 s |
| Memory of the whole test | 29 MB | 34 MB |
| Records grew by | 380 KB | 376 KB |

**Not reached:** with 300 or more switches that *all* hang, the first round still
takes more than 3 minutes. The rounds after that skip those known to be
silent. Check-in, payments and the switches that work are not slowed.

Again: `HMS_POWER_LOAD=100,300,500 go test -count=1 -run TestPowerLoad -v -timeout 60m ./internal/edge`

**Half an hour of trouble**, with the real program and 100 pretend switches:
1,604 check-ins, 1,552 check-outs, 1,010 switches by hand that confirmed and 164
requests that were not confirmed (asked of dead switches, or refused), 274
cleanings, switches dying and coming back 83 times, and the hotel program killed
without warning 11 times. Four minutes after the last change all 100 rooms were
as their guest said, and no incident was left open. Check-in and check-out
took 11 ms (p50), 13 ms (p95) and 61 ms (p99). Memory stayed between 46 and 53 MB.
This is not a run of days: that still has to be done.

## Not proven, and not claimed

- **Real switches, real Wi-Fi, real electricity.** Needs a controlled trial in
  one empty room, with a qualified electrician.
- **Whether the mains or the generator is on.** The program has a place for an
  independent meter (`internal/edge/mains.go`). None is supported or switched on,
  and a silent switch is never called a power cut.
- **Electricity figures** are estimates from the switches' own meters. They
  haven't been compared with a real one, never go on a bill, and no saving is claimed.
- **Owner's Telegram message.** Tested with a stand-in only.
- A switch that got the command but whose answer was lost is shown as "did not
  confirm". It may have changed; the next check shows it.

## What the owner should know before it goes live

- **The front desk can no longer switch power by hand** unless an admin gives
  them the permission. Cleaning power still works for them and for housekeeping.
- Switches with fridge, freezer, fire alarm, smoke, emergency, medical or oxygen
  in the name become "always stays on", and their daily times are paused. Look
  through *Set up* once after the update.

## Going back

Migrations 0050 and 0051 only add columns with safe values; nothing is removed
or renamed. Tried on one set of records: main's program, this one, main's
again, this one again. All four started and kept every switch, and the freezer
stayed off automatic control. Going back brings back everything in the first
table. A fridge *added* while on the earlier program is not marked afterwards:
tick it by hand.
