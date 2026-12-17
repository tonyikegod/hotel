# Being found on Google

## What you need to do (once, about 15 minutes)

1. Go to [Google Search Console](https://search.google.com/search-console) and choose **Domain**. Type `ghms.ng`. "Domain" covers every hotel's own address too, such as `firsthotel.ghms.ng`.
2. Google shows a TXT record. Add it where the domain's DNS is managed, then press **Verify**.
3. Open **Sitemaps** and add `https://ghms.ng/sitemap.xml`. That one address covers everything, now and later.
4. Do the same at [Bing Webmaster Tools](https://www.bing.com/webmasters), which can copy the settings from Google.
5. With the directory on, add `HMS_INDEXNOW=1` to `/etc/hms/env` and restart. Bing and others are then told of changed pages at once. Google doesn't take part; it reads the site map.

Expect days for the first pages and weeks to months for thousands. Nobody can promise a position on Google.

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

Real Google and Bing. The checks ran on 12,000 invented hotels: every page in the site map opened, was its own address, had one heading and a title nobody else had, and every hotel could be reached by links from the home page.
