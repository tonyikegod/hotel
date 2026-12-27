"""Searches by dates as a guest does, on a phone and a computer.

Run by TestFreeRoomsBrowser against its own throwaway hotels: garden is free,
palms is sold out.
usage: free_rooms.py BASE CHECK_IN CHECK_OUT [FOLDER FOR PICTURES]
"""
import sys

from playwright.sync_api import sync_playwright

base, start, end = sys.argv[1:4]
shots = sys.argv[4] if len(sys.argv) > 4 else ""
errors = []

with sync_playwright() as p:
    browser = p.chromium.launch()
    for device, width, height in (("phone", 360, 740), ("computer", 1280, 900)):
        page = browser.new_context(viewport={"width": width, "height": height}).new_page()
        page.on("console", lambda m: errors.append(m.text) if m.type == "error" else None)
        page.on("pageerror", lambda e: errors.append(str(e)))

        def look(name):
            size = page.evaluate("[document.documentElement.scrollWidth, innerWidth]")
            assert size[0] <= size[1], f"{name} on a {device} scrolls sideways: {size}"
            if shots:
                page.screenshot(path=f"{shots}/{name}-{device}.png", full_page=True)

        page.goto(base + "/")
        page.get_by_label("Check in").fill(start)
        page.get_by_label("Check out").fill(end)
        page.get_by_label("Adults").fill("2")
        look("search-home")
        page.get_by_role("button", name="Search", exact=True).click()
        page.wait_for_url("**/find?**")
        cards = page.locator("article.stay")
        assert cards.count() == 2
        assert "Free on your dates" in cards.nth(0).inner_text() and "garden" in cards.nth(0).inner_text()
        assert "Sold out on your dates" in cards.nth(1).inner_text()
        assert page.get_by_text("1 hotel with a room free").is_visible()
        look("search-dates")
        cards.nth(1).get_by_role("link", name="Free from").click()
        assert page.get_by_text("Book this room").first.is_visible(), "the next free dates should be bookable"
        page.goto(f"{base}/find?check_in={start}&check_out={end}&adults=5&children=0&rooms=2")
        assert "2 rooms from" in page.locator("article.stay").first.inner_text()
        page.get_by_role("link", name="See rooms at").first.click()
        page.get_by_role("link", name="Book 2 rooms together").click()
        page.get_by_role("heading", name="Your booking").wait_for()
    browser.close()
assert not errors, errors
print("ok")
