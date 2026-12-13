# Security

## Reporting a problem

If you think you have found a security problem in this hotel management
system, please tell us privately. Don't open a public issue.

- Use GitHub's private reporting: on this repository, open the **Security**
  tab and choose **Report a vulnerability**. Only the maintainers can see the
  report.
- Say what you found, how to reproduce it, and what someone could do with it.
  Leave out real guests' or hotels' data.

We will reply to say we have your report, keep you told how the fix is
going, and credit you when it is released, unless you'd rather we didn't.
Please give us a reasonable time to fix the problem before you talk about it
in public.

Testing is welcome on your own copy (see "Run it locally" in the README).
Please don't test against hotels that are live on the platform. That
includes making bookings, sending messages or trying passwords there.

## What we protect

- **Each hotel's data is its own.** Staff tokens name the hotel they belong
  to, and every staff route refuses any other hotel's token. A test goes
  through every route to prove it. Public pages show only their own hotel.
- **Secrets stay where they belong.** Staff password hashes, smart-switch
  keys, pairing tokens and settings never leave the hotel PC and never
  appear in an API, a log or the copy kept on the VPS. A test checks this
  (`TestPowerDevicesReplicateWithoutKeys`).
- **Passwords:**
  - stored with PBKDF2-SHA256 (600,000 rounds);
  - a username or owner email locks after 5 wrong passwords;
  - an address is slowed down after 30 wrong passwords in 15 minutes.
- **Pages:**
  - a strict content security policy with no inline script;
  - no framing by other sites;
  - HTTPS only on the platform (HSTS);
  - size limits on every request.
- **Payments.** Paystack webhooks are signature-checked, and a payment is
  never trusted from the browser's return alone: the platform asks Paystack.

How to change the platform's session secret (`HMS_SECRET`) is in the README,
under "Security".
