"""Disposable guest and owner test. Run through Go with the uicheck tag."""
import re
import shutil
import sys
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright


def check(browser, base, arrival, departure):
    errors = []
    page = browser.new_page(viewport={"width": 390, "height": 860})
    page.set_default_timeout(12000)
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.on("console", lambda msg: errors.append(msg.text) if msg.type == "error" else None)
    page.route("**/*", lambda route: route.continue_() if
               route.request.url.startswith(base + "/") else route.abort())
    find = page.locator
    page.goto(base + "/")
    form = find("form.trip")
    form.locator('[name="q"]').fill("garden")
    form.locator(".trip-more").click()
    for key, value in (("check_in", arrival), ("check_out", departure),
                       ("adults", "2"), ("children", "1")):
        form.locator(f'[name="{key}"]').fill(value)
    form.locator(".stay-done").click()
    form.get_by_role("button", name="Search", exact=True).click()
    page.wait_for_url("**/find?*")
    find('a[href="#filters"]').first.click()
    find('[name="min"]').fill("40000")
    find('[name="max"]').fill("75000")  # the room that sleeps three, not the hotel's cheapest (T162)
    find('[name="sort"]').select_option("price_desc")
    find(".side-go button").click()
    expect(find("a.book").first).to_be_visible(timeout=20000)
    find("a.book").first.click()
    expect(find("main")).to_contain_text("Too small for 3 guests")
    find("summary").first.press("Enter")
    expect(find(".review-cost")).to_contain_text("₦150,000")
    find("input[name=name]").fill("Example Guest")
    find("input[name=phone]").fill("08030000000")
    find("button[value=hotel]").click()
    page.get_by_role("heading", name="Booking confirmed").wait_for()
    page.set_viewport_size({"width": 1280, "height": 850})
    page.goto(base + "/owner/")

    def login():
        find("input[autocomplete=username]").fill("garden@example.com")
        find("input[autocomplete=current-password]").fill("owner-password")
        page.get_by_role("button", name="Log in").click()
        find(".today-panel").wait_for()

    def show(tab):
        find("#owner-menu nav").get_by_text(tab, exact=True).first.click()
        expect(find(".deskonly.ownerhead h1")).to_have_text(tab)
        expect(find(".main > p").filter(has_text=re.compile("^Updated "))).to_be_visible()

    def logout():
        page.get_by_role("button", name="Log out").first.click()
        find("input[autocomplete=username]").wait_for()
        expect(find("#owner-menu")).to_have_count(0)

    login()
    for tab in ("Bookings", "Payments", "Rooms", "Paystack payments",
                "Cash shifts", "Staff activity", "Overview"):
        show(tab)
    # Incomplete successful response must never display the previous month.
    pattern = "**/owner/api/overview?*"
    page.route(pattern, lambda route: route.fulfill(status=200, json={}))
    month = find(".ov input[type=month]")
    month.fill("2024-02" if month.input_value() != "2024-02" else "2024-01")
    page.get_by_text("Could not load", exact=False).first.wait_for()
    expect(find(".today-panel")).to_have_count(0)
    logout()
    page.unroute(pattern)
    for tab in ("Payments", "Bookings", "Overview"):
        login()
        show(tab)
        logout()
    page.close()
    if errors:
        raise AssertionError(errors)


if __name__ == "__main__":
    _, url, start, end = sys.argv
    if urlsplit(url).hostname not in ("127.0.0.1", "::1"):
        raise SystemExit("Run via TestGuestBrowser on a temporary local hotel only")
    with sync_playwright() as p:
        chrome = p.chromium.launch(executable_path=shutil.which("chromium"))
        try:
            check(chrome, url, start, end)
        finally:
            chrome.close()
