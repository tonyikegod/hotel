# allhotel.ng checks · 13 December 2026

The development SQLite driver ran under Go 1.24.12. Run formatting, vet and the full race-enabled test suite as described in AGENTS.md. Run the directory benchmark with `go test -tags devsqlite ./internal/cloud -bench Nearby400 -run '^$'`. The initial 400-hotel search measured approximately 0.23 ms per call, excluding HTTP and JSON.

Playwright drove a local headless Chromium with temporary hotel data, a local mail receiver, development codes and locally substituted tiles. Screenshots at 360, 390 and 1280 CSS pixels covered Explore, For hotels, Saved, search, state and city, sign-up through creation, reset entry, owner and admin controls, a checked-out stay review, a booking page and the offline screen. No document overflow was detected at those widths.

To repeat the offline check, visit Explore, wait for the worker to control the page, open a listing, save it and inspect Cache Storage. The only cached objects should be the offline page, CSS, app script, illustration, icons and fonts. Disconnect the network and navigate to /find. Confirm the offline title and saved name. Fetch /api/nearby, a previously viewed /h/<slug>/, its staff URL, /signup and /owner/. All five rejected offline in Chromium. Failed network requests in this step are expected. The worker has no path for third-party tiles, POSTs or private routes.

No real accounts were contacted. Lighthouse, live tile rendering, mobile hardware installation, Safari, DND delivery and live Paystack settlement remain pilot checks. Deploy the complete stack together after backing up control.db.
