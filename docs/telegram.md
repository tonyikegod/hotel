# Use the hotel desk in Telegram

The platform uses one bot. Set it up in Admin → Integrations → Telegram,
or set `HMS_TELEGRAM_TOKEN` and `HMS_TELEGRAM_BOT` on the cloud server.
Keep the token on the VPS. Use the public HTTPS address of this installation
for `HMS_PUBLIC_URL`. The existing room alert inbox must be the only
consumer of getUpdates. Disable any webhook for this bot before using it.

## Access

- Start a private chat with the bot. The menu opens hotel registration
  and the owner and staff screens. Enter passwords only on the hotel site.
- Hotel staff need their usual permissions. An invitation to open a screen
  gives no access to a hotel. For hotels with a local PC, use the staff app
  on the hotel's network.
- Link reports from a signed-in owner dashboard. A chat ID used for
  booking alerts alone gives no access to reports.
- Keep `/stop` for guest room alerts. Report access is managed separately.

## Start with one hotel

1. Open the bot privately and send `/start`. Confirm the dashboard opens
   at the expected HTTPS domain. Keep a normal browser available for
   clients that cannot launch embedded apps. `/id` shows your private chat
   number for existing booking alerts. The platform operator can save their
   own chat in Integrations and use `/admin` to reach the usual login.
2. Send `/link` yourself. In Owner → Settings → Telegram reports enter the
   12-character code. It expires after ten minutes, works once and replaces
   the previous grant for this hotel. Confirm the displayed number matches
   your own `/id`. Never enter a code sent by a third party. You can disconnect
   reports from the dashboard even if you have lost your Telegram account.
3. Send `/today` and compare the figures with the dashboard. `/daily` covers
   yesterday and `/weekly` covers the last full Monday to Sunday. Add a hotel
   slug for multiple hotels, e.g. `/daily firsthotel`. The PC's last sync is
   used when it is offline. Guest names, notes and transaction references
   stay off the report. Existing booking alerts are separate.
4. Turn on the daily or weekly schedule in Settings, or send
   `/schedule daily`, `/schedule weekly`, `/schedule both` or `/schedule off`.
   Add a slug after the mode if needed. Delivery starts at 07:00 Lagos time
   and catches up with the latest period after downtime. A failed send
   retries on the next reporting cycle. Email settings stay independent.
5. Test `/unlink firsthotel` and confirm `/today firsthotel` stops. Plain
   `/unlink` removes all report links for the current chat and bot.
   Changing the owner's password or replacing the bot token invalidates
   existing grants. Use `/link` again to restore them.

## Set up the team

For firsthotel, send `/staff firsthotel` and sign in as someone allowed to
manage staff. In Add staff, choose the role and enter a name, username and
temporary password. Use `/roles firsthotel` to review permissions. A linked
owner can use `/invite firsthotel` to share the sign-in button. Convey the
temporary password separately. The employee signs in and changes it.
The invitation cannot create an account or grant a role.

Use `/desk firsthotel` for all staff tools. Try `/housekeeping`, `/calendar`,
`/bar`, `/kitchen`, `/stock`, `/bills`, `/close`, `/maintenance`, `/power`,
`/expenses` or `/setup` followed by a slug. Owners can use `/bookings`,
`/rooms`, `/jobs`, `/transfers`, `/payments`, `/shifts`, `/activity`,
`/listing`, `/billing`, `/alerts` and `/settings`. All changes use the
existing authenticated hotel screens and their normal approval rules.

## Register a new hotel

The optional switch is under Admin → Integrations → Sign-up checks. Enable
phone verification and **Allow Telegram for the registration phone code**.
This accepts possession of the Telegram account associated with the number.
Keep it off where direct proof by SMS is required. Keep SMS configured for
password resets and adding a phone number. If SMS is unavailable, those
operations are unavailable while phone verification is required.

1. Open `/register`, choose Telegram and enter the same Nigerian mobile number
   as the Telegram account. Agree to receive the code. Leave the form open.
2. In the private bot chat send `/code` and tap the contact button. The bot
   checks the sender, private chat, own contact and pending registration.
   Forwarded messages and other people's contacts are refused. Enter the
   six digits on the original registration screen. If email is required,
   enter its separate code as well. The normal ten-minute expiry, five wrong
   tries, resend delay and hourly limits still apply.
3. Complete the hotel profile, address, map pin and review. Registration
   never automatically approves a disputed hotel or books a room.

If delivery fails, request another code after the cooldown or restart with
SMS if available. Turning off Telegram in Sign-up checks removes the option
for new requests. Never paste a bot token into an issue, log or group chat.
