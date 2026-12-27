# Being found on Google

## What you need to do (once, about 15 minutes)

1. Go to [Google Search Console](https://search.google.com/search-console) and choose **Domain**. Type `ghms.ng`. "Domain" covers every hotel's own address too, such as `firsthotel.ghms.ng`.
2. Google shows a TXT record. Add it where the domain's DNS is managed, then press **Verify**.
3. Open **Sitemaps** and add `https://ghms.ng/sitemap.xml`. That one address covers everything, now and later.
4. Do the same at [Bing Webmaster Tools](https://www.bing.com/webmasters), which can copy the settings from Google.
5. With the directory on, tick **Tell Bing and others at once** in the admin console (Google and adverts). They are then told of changed pages at once. Google doesn't take part; it reads the site map.

Expect days for the first pages and weeks to months for thousands. Nobody can promise a position on Google.

## Set in the admin console (Google and adverts)

| What | Notes |
|---|---|
| Titles and descriptions of the six main pages | With a preview. Empty means our words |
| Picture for shared links | Cut to 1200 by 630 and kept in the database |
| Codes that prove the site is yours | Google, Bing, Facebook, Yandex, Pinterest |
| Trackers | Google Analytics, Google Ads, Facebook and Instagram, TikTok, Microsoft (Bing) Ads |
| Your social pages, and telling Bing of changes | |

Only a super admin can change them, and each change is in Admin activity. Paste an ID or the company's whole code: only the ID is kept, never the code. Google Tag Manager isn't offered, because it can run any script on the site.

### Trackers

- **Asked first.** Nigeria's data protection directive (GAID 2025, article 19) covers consent for tracking tools. Nothing outside loads until the visitor taps Allow. The answer lasts six months and can be changed on the Privacy page. A browser set to refuse tracking isn't asked.
- **Where.** Home, search, List your hotel and the directory. Never on sign-up, contact, demo, claims, a hotel's own booking pages or payment, so **paid bookings are not reported**. Never when the address holds a position, a phone number or an email.
- **What is told.** Page views, searches, opening a hotel, and taps on Call or WhatsApp, Directions and List your hotel. Facebook's automatic reading of buttons and forms is off. Keep "advanced matching" off in Facebook's and TikTok's own settings.
- **Speed.** They load after the page is ready.

## What search engines get

| Page | Offered? | Why |
|---|---|---|
| Home, search, For hotels, Demo, Contact | Yes | |
| A state, and its further pages | Yes, if it has a hotel | |
| A town, such as `/directory/Lagos/Lekki` | Yes, from 3 hotels | One or two hotels are already on the state's page |
| A place's hotels with one facility, such as `/directory/Lagos?has=pool` | Yes, from 6 hotels and when it isn't every hotel there (T153) | People search for "hotels with a swimming pool in Lagos". Fewer than 6 is too thin; two facilities or a search say noindex |
| A listed hotel | Yes, every published one (T136), so a search for its name can find ghms.ng | A super admin can keep back those we know only by name and town (Google and adverts → "Keep back hotels we know only by name and town"), if Search Console shows many "Crawled, currently not indexed" |
| A hotel that takes bookings | Yes, at its own address | |
| `/hotels/…` for a place the directory covers | Points to the directory's page | Two pages about one place compete |
| Search results, saved hotels, claims, empty places | No | They say noindex. robots.txt blocks only `/owner/` and `/admin/`, so search engines can read the noindex instead of listing the pages as "Blocked by robots.txt". Claim links are `nofollow` |
| A hotel's own address, `robots.txt` | Allows everything and names the site map at ghms.ng | |
| A registered hotel's own page (e.g. `dannywhite.ghms.ng`) | Yes, from the day it signs up, also before it has rooms or prices; in the site map with the date it last changed | Suspended, held and hidden hotels are left out. With IndexNow on, Bing and others are told within about 10 minutes of sign-up, and again when the page changes (at most once a day). Google reads the site map instead: it needs ghms.ng added in Search Console as a **Domain** property, which covers every hotel's address |

- Titles, descriptions and the line under each heading are made from what we hold. No page promises a photo or phone it doesn't have.
- Data for search engines (schema.org): the site and company, the path to each page, lists, and each hotel's name, address, phone, position and photos. Listed hotels never get a price, rating or amenities there, because nobody checked them.
- State and town pages link to those lists and answer up to three questions with our own numbers. A hotel's page describes it in a sentence or two when we know its facilities or a landmark near it.
- A hotel's name typed with no capital letter is shown with capitals; the record isn't changed. A facility listed twice ("Pool" and "Swimming Pool") shows once. A hotel with no town links to the hotels of the town its address ends with.
- Links shared on WhatsApp, Facebook and X show a title, a sentence and a picture: the hotel's photo, or ours.
- The site map gives the true date of each hotel's last change, and its photo.
- The admin console (Overview) counts the hotels offered to Google and those kept back.

## Reading Search Console's "why pages aren't indexed"

| Reason | What it is here | Do anything? |
|---|---|---|
| Excluded by 'noindex' tag | Searches with words or filters, saved hotels, receipts, register checks, claims, reviews, sign-in pages; and, if you tick "Keep back…", hotels known only by name and town | No, these are kept out on purpose |
| Blocked by robots.txt | The owner dashboard and the admin console | No |
| Page with redirect | `www.ghms.ng` and `http://` going to `https://ghms.ng`; an old address of a hotel whose name changed; a listed hotel that joined, sent to its own page | No: Google indexes the page they lead to |
| Crawled, currently not indexed | Google read it and chose not to show it yet. Most likely for hotels with only a name | Add a phone, street or photo; if thousands, consider "Keep back…" |
| Not found (404) | An address that never existed, or a hotel taken down | Only if it is a page that should exist |

Open the report, click a reason, and look at the example addresses: they tell you which row it is.

## Jobs in Google's job search (T137, T154)

Each job page (`/jobs/{id}/…`) carries `JobPosting` data (title, hotel, town and state, type, pay if given, the date posted and the last day), and is in `sitemap-pages.xml`. Google's job search reads that.

To have Google read a new job within minutes rather than days, connect Google's **Indexing API**, which Google offers for job pages:

1. In Google Cloud (console.cloud.google.com), make a project and switch on the **Web Search Indexing API**.
2. IAM and admin → Service accounts → add one → Keys → Add key → JSON. A file downloads.
3. In Search Console, the ghms.ng property → Settings → Users and permissions → add the service account's email as an **Owner**.
4. Admin console → Integrations → Google job search → paste the whole file → Connect.

Then each new or changed job is sent as `URL_UPDATED`, and each closed, ended or taken-down job as `URL_DELETED`, within about a minute, up to 180 a day (Google allows 200). If Google refuses, the card says why (most often step 3 is missing) and the job is tried again. A closed job's page answers **410 Gone**, so Google drops it. With IndexNow on, Bing and others are told about the same jobs.

## Telling Bing (IndexNow)

Changed hotel pages go out 500 at a time, at most every ten minutes, so 12,000 take about four hours. A failed try is repeated. The key file at `/indexnow-….txt` is public by design and doesn't reveal the server's secret.

## What moves you up that no code can do

- Check more hotels: a phone, street and photo turn a kept-back name into a page Google wants.
- Ask hotels to link to their own page from their website, Facebook and Google Business Profile.
- Create a Google Business Profile for the company.
- Get mentioned by tourism boards, event sites and local news.
- Never buy links or reviews. Google removes sites for it.

## Not tested

Real Google, Bing, Facebook and TikTok accounts: trackers were tested in a real browser against stand-ins. After adding an ID, check it with Meta Pixel Helper, TikTok Pixel Helper, Google Tag Assistant or UET Tag Helper. The checks ran on 12,000 invented hotels: every page in the site map opened, was its own address, had one heading and a title nobody else had, and every hotel could be reached by links from the home page.
