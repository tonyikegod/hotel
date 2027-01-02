# Search, screens and first visits: audit and results (T249 to T251)

2 January 2027, from main `f9f9c67`. Made-up hotels only, on a development
machine with the test database driver, not the VPS. Nothing here compares
ghms.ng with another site: no other site was measured.

## What was already right

| Area | Found |
|---|---|
| Staff app, 7 roles | 312 screens in light (320, 390, 768, 1280 px) and 234 in dark: no findings |
| Server | One at a time: home p95 1.9 ms, a town's search 4.3, a search by dates 5.1, a hotel's page 2.1. Twenty at once: p95 32, 61, 59 and 88 ms |
| Earlier search sets | 390 of 390, 59 of 60, 123 of 124, 67 of 67, before and after |

## T249: search

| Set | Right |
|---|---|
| Fifth, 89 questions, written and committed before search was touched | 78 (88%) |
| Sixth, 40 questions, written after the fixes, asked once | 38 (95%) |
| Both, after their faults were put right | 88 of 89 and 40 of 40 |

The sixth set's first score is the fair one. Both sets were written by the
program that works on search; `docs/search-people.md` is how people judge it.

Put right: "50k and above" was read as *at most* 50k; "Benin 25k" lost its
price (the n of Benin was read as a naira sign); amounts in words; "not pass
15000"; "for the weekend"; "3 of us"; "two couples"; "tommorow"; "gymnasium",
"uninterrupted electricity", "wify", "space to park". A filter says "Under
₦30,000" when that was asked, not "Up to ₦29,999".

Still not right: "Lekki or Victoria Island" asks which one, and doesn't show both.

## T250: guest pages and the owner's dashboard

`tools/uicheck/guest_pages.py` opens 25 public pages and the 13 parts of the
owner's dashboard at 320, 360, 375, 390, 414, 768 and 1280 px, in light and dark
settings: 532 screens. The public pages have one look, light.

| | Before | After |
|---|---|---|
| Text under 14 px | 234 | 0 |
| Accessibility rules (links in text, contrast) | 84 | 0 |
| Buttons or links under 44 px | 60 | 0 |
| Layout shift over 0.1 (owner's sign-in) | 26 | 0 |
| Text too pale (gold button, 3.3:1) | 14 | 0 |
| **All** | **418** | **0** |

`guest_trust.py` had failed on main since a button was renamed in #254; nothing
ran it on GitHub. It is put right, and the new check runs there.

## T251: the first page of a visit

Android-size screen, 1.6 Mbit/s, 300 ms, processor slowed six times. Largest
Contentful Paint, median of 5 (before) and 7 (after); target 2,500 ms.

| First visit to | Before | After |
|---|---|---|
| A listed hotel | 1,824 ms | 956 ms |
| The directory | 1,808 ms | 972 ms |
| A town | 2,204 ms | 1,252 ms |
| A search by dates | 1,896 ms | 1,108 ms |
| A search for a town | 1,940 ms | 1,424 ms |
| For hotels | 1,748 ms | 1,632 ms |
| Home | 968 ms | 984 ms |

Later pages: 460 to 560 ms, as before. The staff app's first opening is 1,960 to
2,000 ms, the owner's sign-in 1,340 to 1,630 ms: not improved.

The styles travel inside the page when the browser says the visitor comes from
another site or a link in an app. That page is about 100 KB unpacked, over the
50 KB limit kept for every other page, but packed it is 24 to 28 KB with its
styles, less than page and styles apart. Its own limit is 30 KB packed.

## Not done here

- Measuring on the VPS, on real phones, or Interaction to Next Paint: needs the
  owner's go-ahead or real visitors.
- A dark look for the public pages: a design decision.
- Photos, prices and bookable hotels: no code can add them.

## Going back

No database change and no new dependency. Each part is one pull request;
reverting its merge takes it out.
