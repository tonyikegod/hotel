# Home page and map speed (T76, 16 December 2026)

Seconds from opening the home page, before → after. Middle of five runs each.

| Connection | First words | Nearest hotel | Whole map | KB | Page jump |
|---|---|---|---|---|---|
| Good 4G, first visit | 0.45 → 0.44 | 0.61 → 0.59 | 1.33 → 0.94 | 344 → 264 | 0.44 → 0.40 |
| Good 4G, next visit | 0.17 → 0.17 | 0.27 → 0.28 | 0.53 → 0.42 | 20 → 43 | 0.45 → 0.00 |
| Ordinary 4G, first visit | 0.96 → 0.82 | 1.36 → 1.28 | 3.02 → 2.20 | 344 → 264 | 0.44 → 0.42 |
| Ordinary 4G, next visit | 0.34 → 0.30 | 0.54 → 0.53 | 0.92 → 0.76 | 20 → 43 | 0.45 → 0.00 |
| Slow 3G, first visit | 1.86 → 1.43 | 3.06 → 2.70 | 7.53 → 5.27 | 344 → 264 | 0.44 → 0.44 |
| Slow 3G, next visit | 0.50 → 0.51 | 0.88 → 0.94 | 1.24 → 1.21 | 20 → 43 | 0.45 → 0.00 |

**How it was measured.** Headless Chrome as a 360 px phone that had already allowed its location, scrolled to the map as soon as the hotel showed. The real server sat behind a small stand-in for Caddy (HTTPS, HTTP/2, gzip) and a line with a set delay and speed: Good 4G 80 ms and 10 Mbps (processor slowed 2x), Ordinary 4G 180 ms and 3 Mbps (4x), Slow 3G 350 ms and 0.7 Mbps (4x). These are laboratory figures with sample hotels and a sample map (Florence, moved to Ikeja), not the live site on Nigerian networks. A new connection takes about three delays before the first byte, so the distance from phone to server is now the largest part of a first visit.

**Page jump** on a first visit happens only where the location was already allowed but the `near` cookie isn't there yet; after a tap on "Use my location" the space opens in answer to the tap.
