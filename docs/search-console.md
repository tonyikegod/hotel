# Google Search Console for ghms.ng (T107)

## Which property

Add a **Domain** property for `ghms.ng`, without `https://` or `www`. Prove it by adding Google's TXT record to the domain's DNS. One Domain property covers ghms.ng, www.ghms.ng, http and https, and every hotel's own address (`grandview.ghms.ng`). A URL-prefix property would miss the hotels' addresses.

## Which site map to submit

Submit **only** `https://ghms.ng/sitemap.xml`. It is an index that the server builds fresh on every request. It points to:

| File | What is in it |
|---|---|
| `/sitemap-pages.xml` | Our own pages (home, find, list your hotel, questions, demo, contact, privacy, terms), every hotel that takes bookings (with its cover photo), and the states and towns that have hotels |
| `/sitemap-directory/0.xml`, `/1.xml`, … | The directory: the states and towns, then up to 5,000 hotels per file, each with its last change date and photos |

There are no XML files to upload or keep up to date by hand. New hotels, photos and changes appear in the site map by themselves. Bing and others are also told at once through IndexNow when the admin switches it on.

## What keeps it from failing

`internal/cloud/searchconsole_test.go` checks every address in the site map. Each one must:

- open with 200;
- not ask to be kept out of search (`noindex`);
- give itself as its canonical address;
- carry schema.org data (JSON-LD).

The questions page is marked as an `FAQPage` with exactly the questions and answers it shows. The contact page is marked as a `ContactPage` with who we are. Every page names its place under the home page (breadcrumb).

Pages that would be thin or private are kept out of the site maps **and** marked `noindex`, so the two never contradict each other. That covers:

- a directory hotel with no details;
- a state or town with no hotels;
- searches with filters;
- saved hotels;
- booking confirmations;
- the owner and admin areas.

`www.ghms.ng` answers with a permanent redirect to `ghms.ng`, keeping the rest of the address, so Google sees one copy of each page.

## After submitting

- **Sitemaps:** the index should show "Success", with the number of discovered pages. The directory files can take a few days to be read.
- **Pages → "Discovered – currently not indexed":** normal for new directory pages. Google indexes them gradually. Pages with photos, checked phone numbers and map pins go first.
- **URL inspection:** paste `https://ghms.ng/questions` and choose *Test live URL*. It should say the page can be indexed and detect "FAQ" and "Breadcrumbs".
