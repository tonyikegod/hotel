# Being found on Google

## What you need to do (once, about 15 minutes)

1. Go to [Google Search Console](https://search.google.com/search-console) and choose **Domain**. Type `ghms.ng`. "Domain" covers every hotel's own address too, such as `firsthotel.ghms.ng`.
2. Google shows a TXT record. Add it where the domain's DNS is managed, then press **Verify**.
3. Open **Sitemaps** and add `https://ghms.ng/sitemap.xml`. That one address covers everything, now and later.
4. Do the same at [Bing Webmaster Tools](https://www.bing.com/webmasters), which can copy the settings from Google.
5. With the directory on, tick **Tell Bing and others at once** in the admin console (Google & adverts). They are then told of changed pages at once. Google doesn't take part; it reads the site map.

Expect days for the first pages and weeks to months for thousands. Nobody can promise a position on Google.

## Set in the admin console (Google & adverts)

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
| A listed hotel | Yes, if we hold a phone, street, photo, map position or kinds of room | Thousands of bare names would make the whole site look poor |
| A hotel that takes bookings | Yes, at its own address | |
| `/hotels/…` for a place the directory covers | Points to the directory's page | Two pages about one place compete |
| Search results, saved hotels, claims, empty places | No | |

- Titles, descriptions and the line under each heading are made from what we hold. No page promises a photo or phone it doesn't have.
- Data for search engines (schema.org): the site and company, the path to each page, lists, and each hotel's name, address, phone, position and photos. Listed hotels never get a price, rating or amenities there, because nobody checked them.
- Links shared on WhatsApp, Facebook and X show a title, a sentence and a picture: the hotel's photo, or ours.
- The site map gives the true date of each hotel's last change, and its photo.
- The admin console (Hotel guide, Overview) counts the hotels offered to Google and those kept back.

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
