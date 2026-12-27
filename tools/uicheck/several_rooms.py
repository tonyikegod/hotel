"""Books several rooms in one go, as a guest does, on a phone and a computer.

Run by TestSeveralRoomsBrowser against its own throwaway hotel.
usage: several_rooms.py BASE CHECK_IN CHECK_OUT [FOLDER FOR PICTURES]
"""
import sys

from playwright.sync_api import sync_playwright

base, start, end = sys.argv[1:4]
shots = sys.argv[4] if len(sys.argv) > 4 else ""
errors = []


def look(page, name):
    size = page.evaluate("[document.documentElement.scrollWidth, innerWidth]")
    assert size[0] <= size[1], f"{name} scrolls sideways: {size}"
    small = page.evaluate("""[...document.querySelectorAll('main button, main input:not([type=hidden]), main select')]
        .filter(e => e.offsetHeight && e.offsetHeight < 44).map(e => e.name)""")
    assert not small, f"{name}: too small to tap: {small}"
    bare = page.evaluate("""[...document.querySelectorAll('main input:not([type=hidden]), main select')]
        .filter(e => !e.labels || !e.labels.length).length""")
    assert bare == 0, f"{name}: {bare} fields without a label"
    if shots:
        page.screenshot(path=f"{shots}/{name}.png", full_page=True)


with sync_playwright() as p:
    browser = p.chromium.launch()
    for device, width, height in (("phone", 360, 740), ("computer", 1280, 900)):
        context = browser.new_context(viewport={"width": width, "height": height})
        page = context.new_page()
        page.on("console", lambda m: errors.append(m.text) if m.type == "error" else None)
        page.on("pageerror", lambda e: errors.append(str(e)))
        page.goto(f"{base}/h/garden/?check_in={start}&check_out={end}&adults=5&children=0#rooms")
        look(page, f"rooms-hotel-{device}")
        page.get_by_role("link", name="Book 2 rooms together").click()
        look(page, f"rooms-choose-{device}")
        assert page.get_by_label("Adults").first.input_value() == "3"
        page.get_by_role("button", name="Add a room").click()
        assert page.get_by_role("group").count() == 3
        page.get_by_role("button", name="Remove room 3").click()
        page.get_by_label("Kind of room").nth(1).select_option(index=1)
        page.get_by_label("Kind of room").nth(0).select_option(index=1)
        page.get_by_role("button", name="Update rooms and price").click()
        assert page.get_by_text("Only 1 left of this kind").is_visible() and page.locator("#book").count() == 0
        look(page, f"rooms-problem-{device}")
        page.get_by_label("Kind of room").nth(1).select_option(index=0)
        page.get_by_role("button", name="Update rooms and price").click()
        page.get_by_label("Full name").fill("Example Guest")
        page.get_by_label("Phone").fill("08030000000")
        page.get_by_label("Email").fill("guest@example.com")
        look(page, f"rooms-book-{device}")
        if device == "computer":  # one hotel, one set of rooms: only one of them books
            page.get_by_role("button", name="Pay at hotel").click()
            page.get_by_role("heading", name="Booking confirmed").wait_for()
            assert page.locator(".ref").inner_text().startswith("GR-")
            look(page, "rooms-booked-computer")
        context.close()
    browser.close()
assert not errors, errors
print("ok")
