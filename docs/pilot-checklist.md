# First hotel pilot

Leave T09 open until the owner dates every result. Use a pilot hotel with written permission, an empty test room and staff test contacts. Use example names. Keep passwords, PINs, keys, bank details and guest information out of these notes. Back up before the drill and keep a separate working copy. Report every failure as its own task with a test before retrying.

## Before the visit

On the hotel PC run `"C:\Program Files\GHMS\hms.exe" doctor -data C:\ProgramData\GHMS\data` as administrator (`C:\HMS\data` on a PC set up before the setup file). On the VPS use `hms doctor -vps` in the service environment. Add `-check` only when ready to make test calls. A configuration check alone cannot prove delivery. The PC reads power status and checks its paired VPS and configured kitchen printer connections. The VPS checks the Paystack and Termii accounts, Telegram bot and SMTP connection. It never charges a card, sends a message, moves a breaker or prints a ticket.

## Tuya breakers and plugs

- [ ] Have the hotel's electrician prepare a safe test load in an empty room. Select one 3.5 breaker and one 3.3 plug. Record the starting state.
- [ ] Check status in Power. Switch each on and off from the staff app, then repeat with hotel internet disconnected and local Wi-Fi still up. Restore the original state.
- [ ] Expect each test load to follow its own control. Check the activity log and reconnect.

| Date | Device version and room | Online and offline result | Checked by |
|---|---|---|---|
| | 3.5 | | |
| | 3.3 | | |

## Paystack payment and refund

- [ ] Confirm the live subaccount with the owner. Agree on a small real charge and any fees first. Use a pilot room and an authorised card.
- [ ] Pay for a booking. Check the webhook, booking reference, guest bill and split in Paystack. Refresh the confirmation and count the payment once.
- [ ] Request an authorised refund through Paystack. Follow it to completion. Reconcile with the bill and refund record under supervisor approval. Do not refund twice.
- [ ] Expect one booking, one payment and one refund, with the correct amounts and no duplicate credit.

| Date | Amount in ₦ | Payment and split | Refund settled | Checked by |
|---|---|---|---|---|
| | | | | |

## Termii delivery

- [ ] Confirm sender and credit with Termii. Use only consenting staff numbers. Allow for message charges.
- [ ] Check a registration SMS and a booking confirmation. Use the approved DND channel with an eligible test phone. Switch on WhatsApp at the pilot hotel with its approved template and repeat a confirmation.
- [ ] Expect the right hotel, dates and code. Record delivery receipts. Restore the original messaging settings.

| Date | Channel | Delivered and cost in ₦ | Checked by |
|---|---|---|---|
| | SMS | | |
| | DND | | |
| | WhatsApp | | |

## Daily email

- [ ] Use a pilot owner inbox. Check the report time in Lagos and enable daily reports.
- [ ] Wait for the scheduled email. Compare the date, revenue, collections and occupancy with Reports.
- [ ] Expect one daily email with matching figures. Check spam if missing.

| Date | Scheduled and received times | Figures match | Checked by |
|---|---|---|---|
| | | | |

## Telegram alerts

- [ ] Start the configured bot in the pilot chat. Save that chat under the owner's Alerts and send a test.
- [ ] Trigger one enabled pilot booking alert. Expect the right hotel and booking in that chat only.

| Date | Test message | Booking alert | Checked by |
|---|---|---|---|
| | | | |

## Windows service

The setup file passes its tests on GitHub's Windows machine (T240). Only a person with a real PC can check these:

- [ ] Repeat on Windows 10 and 11. Download `GHMS-Setup.exe` from the owner dashboard with Edge and with Chrome. Write down what the browser and Windows SmartScreen say, and whether "More info, Run anyway" is there.
- [ ] Open it with the antivirus programs hotels use (Windows Defender, Avast, Kaspersky, Smadav). Nothing should be removed or blocked, then or the day after.
- [ ] Cut the internet in the middle of the download, then go on.
- [ ] On a hotel's own router: open the address on the last page from an Android phone and an iPhone. If they can't connect, open the file again and say the Wi-Fi is the hotel's own.
- [ ] Pull the power plug while the front desk is in use. Start the PC again: the last saved booking is there and the program starts without anyone signing in to Windows.
- [ ] Remove it in Windows Settings, Apps, without ticking the box. Install it again: no code is asked for and the records are there.
- [ ] Look at the setup window on a screen at 100, 125, 150 and 200%: nothing is cut off. The icon on the desktop has the hotel's name and initials.
- [ ] Open the hotel's icon on the desktop, then **Hotel PC**. Compare backup age, free space, network addresses and web booking state with the PC. Try the QR and hms.local on staff Wi-Fi. Check Android and iPhone shortcuts.
- [ ] Reboot. Expect the service to start automatically and the same rooms to appear. Check that the old PC is retired before using another pairing code.

| Date | Version | Shortcut, log in and reboot | Phone and QR | Checked by |
|---|---|---|---|---|
| | Windows 10 | | | |
| | Windows 11 | | | |

## Thermal printer

- [ ] Set the local kitchen printer address for a pilot outlet. Send a test meal with a preparation note.
- [ ] Check the item, count, note and table. Disconnect the test printer and send another item.
- [ ] Expect the second item to save once, with an 80 mm browser print option. Reconnect.

| Date | Outlet | Ticket | Disconnected fallback | Checked by |
|---|---|---|---|---|
| | | | | |

## Power loss and recovery

- [ ] Use an isolated spare PC with test data and an authorised technician. Confirm a backup can be opened. Stop sales in the pilot room.
- [ ] Save a test stay and payment. Have the technician simulate power loss and restart in line with the hotel's equipment procedures.
- [ ] Expect the service to recover, with one saved stay and payment. Confirm booking paused while offline and resumed after the PC caught up.

| Date | Test stay | Recovery and totals | Checked by |
|---|---|---|---|
| | | | |

## VPS restore drill

- [ ] Choose a nightly backup with control database, hotel copies and media. Use a separate machine with outbound messages and payments disabled. Keep the live server running.
- [ ] Run `hms restore -from backups/YYYY-MM-DD -data restored-test` into a new directory. Follow the README media restore instructions. Start the restored cloud on localhost only, using test credentials.
- [ ] Compare hotel totals, photos and recent bookings as of the backup. Expect edge hotels to stay paused without their PCs. Document recovery time and dispose of the test copy under hotel policy.

| Date | Backup date | Restore time and checks | Checked by |
|---|---|---|---|
| | | | |

## Legacy import

- [ ] With permission, export the old system and keep a protected original. Run `hms import -dump copy.sql -data import-test -dry-run`, then repeat without `-dry-run` into a separate empty folder.
- [ ] Compare room counts, open stays, balances and stock. Resolve differences before moving live operations.

| Date | Source period | Expected and imported totals | Checked by |
|---|---|---|---|
| | | | |
