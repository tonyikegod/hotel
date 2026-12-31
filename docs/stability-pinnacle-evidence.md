# Stability: what was found, changed and measured (31 December 2026)

Base: main `b954b67`. Nothing here ran on the VPS, a hotel's PC or a real
Telegram, SMS or Paystack account. Tests use made-up hotels and stand-ins for
those services. No score is claimed.

## What was wrong, worst first

| | Fault | What it did | Now | Test |
|---|---|---|---|---|
| 1 | Owner alerts waited in memory | A restart (every update is one) lost them. Three failed tries, about 9 seconds, dropped them for good, also "refund needed" | Kept in `alert_outbox`, tried for 12 hours | `TestOwnerAlertsSurviveARestart`, `TestStoppingWhileSendingKeepsTheAlert` |
| 2 | Outages were remembered in memory | After a restart the owner was told "offline" again, or never told "back online". A hotel that went away during the restart was never reported | Kept in `hotel_outages`, and the last time seen is used | `TestOutageToldAcrossARestart` |
| 3 | An event was marked as told before its alert was queued | Stopping in between lost up to 100 alerts of one hotel | Queued first, each event once | `TestOwnerAlertsSurviveARestart` (names) |
| 4 | Four fixed lanes for all hotels | A slow chat held up every hotel in its lane | One message at a time for each chat, eight chats at once | `TestOwnerAlertDeliveryIsolation`, `TestOneBusyHotelDoesNotHoldUpOthers` |
| 5 | Telegram's answers were ignored | "Wait 10 minutes" was answered with another call; a blocked bot was tried like a passing fault | The pause is kept; a blocked chat is given up and the owner sees it under Alerts | `TestTelegramRefusals` |
| 6 | Guest messages went in the order they came | 300 messages of one hotel went before another hotel's booking confirmation | Hotels take turns; invitations to review go last | `TestGuestMessagesTakeTurns` |
| 7 | No limit on open questions to one hotel PC | A PC that hangs while still polling let requests pile up | At most 64, then booking there shows as paused | `TestHubKeepsFewQuestionsOpen` |
| 8 | The hotel PC gave up when its answer was lost | The guest saw a time-out though the room was held | One more try after half a second | existing link tests |

## What stays true

- "Sent" means Telegram took the message, not that somebody read it.
- If Telegram takes a message and the VPS stops in that instant, it can arrive
  twice. Telegram offers no way to prevent that.
- Alerts older than 12 hours are not sent; they are counted in System health
  and on the owner's Alerts screen.
- The words of a message are wiped once it is sent or given up. The record
  of it stays a week.

## Not done, and why

| | Why |
|---|---|
| 24 hours of mixed work with 200 hotels on 2 CPUs and 2 GB | Needs a test server that isn't ghms.ng (T173). The scripts are ready |
| Mains failure told apart from a device that doesn't answer | Needs a meter or UPS with its own power. A device that doesn't answer proves nothing about the mains, so nothing says it does |
| Power cut during an update, restore on a real hotel PC | Needs the PC and a person there (T174) |
| Real Telegram limits | Needs the real bot; not touched |

## Going back

Revert the merge. The two new tables stay and the older program ignores them;
alerts still waiting in them would not be sent.
