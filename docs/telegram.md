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
