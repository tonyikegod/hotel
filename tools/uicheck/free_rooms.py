"""Searches by dates as a guest does, on a phone and a computer.

Run by TestFreeRoomsBrowser against its own throwaway hotels: garden and lagoon are
free, palms is sold out.
usage: free_rooms.py BASE CHECK_IN CHECK_OUT [FOLDER FOR PICTURES]
"""
import os
import sys
from urllib.parse import urlparse, parse_qs

from playwright.sync_api import sync_playwright

base, start, end = sys.argv[1:4]
shots = sys.argv[4] if len(sys.argv) > 4 else ""
errors = []

with sync_playwright() as p:
    browser = p.chromium.launch(executable_path=os.getenv("CHROMIUM"))
    for device, width, height in (("phone", 360, 740), ("computer", 1280, 900)):
        page = browser.new_context(viewport={"width": width, "height": height}).new_page()
        page.route(lambda u: not u.startswith(base), lambda r: r.fulfill(status=200, content_type="image/svg+xml",
                   body='<svg xmlns="http://www.w3.org/2000/svg"/>'))  # no outside map in a test
        page.on("console", lambda m: errors.append(m.text) if m.type == "error" else None)
        page.on("pageerror", lambda e: errors.append(str(e)))

        def look(name):
            size = page.evaluate("[document.documentElement.scrollWidth, innerWidth]")
            assert size[0] <= size[1], f"{name} on a {device} scrolls sideways: {size}"
            if shots:
                page.screenshot(path=f"{shots}/{name}-{device}.png", full_page=True)

        page.goto(base + "/")
        page.locator("form.trip-ready .trip-more").click()
        page.get_by_label("Check in").fill(start)
        page.get_by_label("Check out").fill(end)
        page.get_by_label("Adults", exact=True).fill("2")
        page.locator(".stay-done").click()
        look("search-home")
        page.get_by_role("button", name="Search", exact=True).click()
        page.wait_for_url("**/find?**")
        cards = page.locator("article.stay")
        assert cards.count() == 3
        words = [cards.nth(i).inner_text() for i in range(3)]
        assert all("Available on your dates" in w and "₦96,750" in w and "taxes included" in w and "Free to cancel until" in w
                   for w in words[:2]), words
        assert "Sold out on your dates" in words[2] and "palms" in words[2], words
        assert page.get_by_text("2 hotels with rooms available").is_visible()
        assert page.locator(".days a").count() >= 4 and page.locator(".days [aria-current]").count() == 1
        look("search-dates")
        page.locator("#toggle").click()
        page.locator(".rate-pin.out").wait_for()
        assert page.locator(".rate-pin").count() == 3
        look("search-map")
        page.goto(f"{base}/find?check_in={start}&check_out={end}&adults=2&has=pool")
        assert cards.count() == 1 and "Swimming pool" in cards.first.inner_text()
        share = cards.first.locator("a.share").get_attribute("href")
        message = parse_qs(urlparse(share).query)["text"][0]
        expected = cards.first.locator("a.pic").get_attribute("href").split("?")[0]
        assert message.endswith("\nMore: " + expected), message
        page.get_by_role("link", name="Remove filter: Swimming pool").click()
        assert cards.count() == 3
        if device == "phone":
            page.get_by_role("link", name="Filters").click()
        page.get_by_label("Available on my dates").check()
        page.get_by_text("Facilities", exact=True).click()
        page.locator(".side").get_by_label("Restaurant").check()
        look("search-filters")
        page.get_by_role("button", name="Show hotels").click()
        assert cards.count() == 1 and "lagoon" in cards.first.inner_text()
        page.goto(f"{base}/find?check_in={start}&check_out={end}&adults=2")
        cards.nth(2).get_by_role("link", name="Find nearby hotels").click()
        recovery = page.locator(".hp-recovery")
        assert recovery.is_visible()
        assert recovery.get_by_text("Nearby hotels within 3.5 km").is_visible()
        assert recovery.get_by_text("Flexible dates? Book ahead here").is_visible()
        assert recovery.locator(".rec-list article").count() == 1
        assert recovery.get_by_text("Arrive earlier").is_visible() and recovery.get_by_text("Arrive later").is_visible()
        small = page.evaluate("[...document.querySelectorAll('.hp-recovery a')].filter(a=>a.offsetHeight<44).map(a=>a.textContent)")
        assert not small, small
        assert recovery.get_by_role("link", name="Search more hotels for these dates").is_visible()
        assert "check_in=" + start in recovery.get_by_role("link", name="Search more hotels for these dates").get_attribute("href")
        assert page.evaluate("document.documentElement.scrollWidth <= innerWidth + 1")
        assert "garden" in recovery.locator(".rec-list article").first.inner_text()
        assert "lagoon" not in recovery.inner_text()
        look("stay-recovery")
        recovery.get_by_role("link", name="View rooms at Hotel garden").click()
        assert "check_in=" + start in page.url and "check_out=" + end in page.url
        assert page.get_by_text("Book this room").first.is_visible()
        page.goto(f"{base}/find?check_in={start}&check_out={end}&adults=2")
        next_dates = cards.nth(2).get_by_role("link", name="Available from")
        assert "rooms=1" in next_dates.get_attribute("href")
        next_dates.click()
        assert page.get_by_text("Book this room").first.is_visible(), "the next free dates should be bookable"
        page.goto(f"{base}/find?check_in={start}&check_out={end}&adults=5&children=0&rooms=2")
        two = page.locator("article.stay").first.inner_text()
        assert "2 rooms, 2 nights, taxes included" in two and "₦258,000" in two, two
        page.get_by_role("link", name="See rooms at").first.click()
        page.get_by_role("link", name="Book 2 rooms together").click()
        page.get_by_role("heading", name="Your booking").wait_for()
    browser.close()
assert not errors, errors
print("ok")
