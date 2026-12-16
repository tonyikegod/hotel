# ghms.ng checks · 13 December 2026

The development SQLite driver ran under Go 1.24.12. Run formatting, vet and the full race-enabled test suite as described in AGENTS.md. Run the directory benchmark with `go test -tags devsqlite ./internal/cloud -bench Nearby400 -run '^$'`. The initial 400-hotel search measured approximately 0.23 ms per call, excluding HTTP and JSON.

Playwright drove a local headless Chromium with temporary hotel data, a local mail receiver, development codes and locally substituted tiles. Screenshots at 360, 390 and 1280 CSS pixels covered Explore, For hotels, Saved, search, state and city, sign-up through creation, reset entry, owner and admin controls, a checked-out stay review, a booking page and the offline screen. No document overflow was detected at those widths.

To repeat the offline check, visit Explore, wait for the worker to control the page, open a listing, save it and inspect Cache Storage. The only cached objects should be the offline page, CSS, app script, illustration, icons and fonts. Disconnect the network and navigate to /find. Confirm the offline title and saved name. Fetch /api/nearby, a previously viewed /h/<slug>/, its staff URL, /signup and /owner/. All five rejected offline in Chromium. Failed network requests in this step are expected. The worker has no path for third-party tiles, POSTs or private routes.

No real accounts were contacted. Lighthouse, live tile rendering, mobile hardware installation, Safari, DND delivery and live Paystack settlement remain pilot checks. Deploy the complete stack together after backing up control.db.

# Landing page checks (T72) · 16 December 2026

Headless Chrome, the development SQLite driver, 86 sample hotels with drawn photos, stand-in map tiles and a stand-in routing server. These are lab results; there is no field data yet.

- **Sizes:** 320, 360, 390, 768, 1024 and 1440 px, and a phone on its side (740×360): home, results, city, no results, saved, for hotels, sign-up and nearest hotel. No sideways scrolling, controls under 44 px, text under 14 px or console errors.
- **Lighthouse, throttled mobile, three runs each, uncompressed (Caddy compresses in production):**

| Page | | Performance | Accessibility | LCP | CLS | Blocking time | Download |
|---|---|---:|---:|---:|---:|---:|---:|
| `/` | before (#84) | 100 | 100 | 1.7–1.8 s | 0 | 0–60 ms | 159–172 KB |
| `/` | after | 99 | 100 | 2.0 s | 0.011 | 0–60 ms | 185 KB |
| `/find` | before (#84) | 94–95 | 94 | 3.0–3.1 s | 0.008 | 30–50 ms | 356 KB |
| `/find` | after | 99 | 100 | 2.2 s | 0.001 | 10–30 ms | 235 KB |

- **INP** needs real visitors; blocking time is the lab stand-in.
- **Journeys:** repeat visit (only the page itself is asked for), a hotel pausing bookings between visits, offline, a stalled connection, location denied, paging and Back with the scroll position, sign-up to a created hotel, dates carried to the hotel page and a confirmed booking, and 200% text.
- **Not tested:** real phones, Safari, real SMS, live map tiles, a real routing server and a screen reader.
