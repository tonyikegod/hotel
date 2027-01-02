"""What guests and staff see of private links, requests for help, a hotel's
answers, reviews and comparing (T188 to T195).

Run by TestGuestTrustBrowser against its own throwaway hotels.
usage: guest_trust.py BASE PRIVATE_PAGE CHECK_IN CHECK_OUT [FOLDER FOR PICTURES]
"""
import os
import sys

from playwright.sync_api import sync_playwright

base, private, start, end = sys.argv[1:5]
shots = sys.argv[5] if len(sys.argv) > 5 else ""
axe = os.getenv("HMS_AXE")
SIZES = [(320, 568), (360, 740), (390, 844), (430, 932), (568, 320), (844, 390), (768, 1024), (1024, 768), (1280, 900), (1440, 900), (1920, 1080)]
faults = []


def fault(text):
    print("FAULT", text)
    faults.append(text)


def wide(page, name):
    over = page.evaluate("document.documentElement.scrollWidth - document.documentElement.clientWidth")
    if over > 0:
        what = page.evaluate("""() => [...document.querySelectorAll('body *')].filter(e => e.getBoundingClientRect().right > document.documentElement.clientWidth + 1 && !e.closest('.cp-wrap')).slice(0, 3).map(e => e.tagName + '.' + e.className)""")
        fault(f"{name} scrolls sideways by {over}px: {what}")


def rules(page, name):
    if not axe:
        return
    page.evaluate(open(axe).read())
    found = page.evaluate("axe.run(document, {runOnly: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']}).then(r => r.violations.map(v => v.id + ': ' + v.nodes.slice(0, 3).map(n => n.target.join(' ')).join(', ')))")
    for v in found:
        fault(f"{name}: {v}")


def picture(page, name):
    if shots:
        page.screenshot(path=f"{shots}/{name}.png", full_page=True)


dates = f"check_in={start}&check_out={end}&adults=2"
PAGES = {
    "hotel": f"/h/garden/?{dates}", "questions": "/h/garden/questions", "questions-none": "/h/lagoon/questions",
    "reviews": "/h/garden/reviews", "reviews-topic": "/h/garden/reviews?about=water", "report": "/h/garden/reviews/report?id=1",
    "find-booking": "/h/garden/d", "booking": private, "help": private + "/help",
    "compare": f"/compare?h=garden&h=lagoon&{dates}", "results": f"/find?{dates}", "downloads": "/downloads",
}
# How a phone at twice the text size, or a computer zoomed to 200%, lays out.
LARGE = "html{font-size:200%!important}body{font-size:34px!important}"

with sync_playwright() as p:
    browser = p.chromium.launch(executable_path=os.getenv("CHROMIUM"))

    def context(**kw):
        c = browser.new_context(**kw)
        c.route(lambda u: not u.startswith(base), lambda r: r.fulfill(status=200, content_type="image/svg+xml", body='<svg xmlns="http://www.w3.org/2000/svg"/>'))
        return c

    def watch(page, name):
        page.on("console", lambda m: fault(f"{name}: {m.text}") if m.type == "error" else None)
        page.on("pageerror", lambda e: fault(f"{name}: {e}"))

    # Every guest page, at every size.
    page = context().new_page()
    watch(page, "guest page")
    for name, path in PAGES.items():
        for w, h in SIZES:
            page.set_viewport_size({"width": w, "height": h})
            page.goto(base + path)
            wide(page, f"{name} at {w}")
            if w in (390, 1280):
                rules(page, f"{name} at {w}")
                picture(page, f"{name}-{w}")
        page.set_viewport_size({"width": 320, "height": 568})
        page.add_style_tag(content=LARGE)
        wide(page, f"{name} at 320 with large text")

    # No JavaScript: compare from the results, and ask for a second look.
    page = context(java_script_enabled=False, viewport={"width": 390, "height": 844}).new_page()
    page.goto(f"{base}/find?{dates}")
    boxes = page.locator('input[name="h"]')
    for i in range(boxes.count()):
        boxes.nth(i).check(force=True)
    page.locator('button:has-text("Compare")').first.click()
    page.wait_for_url("**/compare?**")
    assert page.get_by_text("Light day and night").count() == 1, "the hotel's answers are missing from the comparison"
    page.go_back()
    assert page.locator('input[name="h"]').count() == 2
    page.goto(base + private)
    page.get_by_label("Why should it come back?").fill("I named nobody")
    page.get_by_role("button", name="Ask for a second look").click()
    assert page.get_by_text("You asked for a second look").is_visible()

    # The front desk, by keyboard: open a request, take it, mark it, answer.
    for w, h in ((390, 844), (1280, 900)):
        page = context(viewport={"width": w, "height": h}).new_page()
        watch(page, "staff app")
        page.goto(base + "/h/garden/staff/")
        page.locator('input[autocomplete="username"]').fill("desk")
        page.locator('input[autocomplete="current-password"]').fill("desk-password")
        page.keyboard.press("Enter")
        page.wait_for_timeout(800)
        page.goto(base + "/h/garden/staff/#/guesthelp")
        page.locator(".gh-item").first.wait_for()
        page.locator(".gh-item").first.focus()
        page.keyboard.press("Enter")
        page.locator("#gh-one").wait_for()
        page.wait_for_function("document.activeElement.id === 'gh-one'", timeout=1000)  # else the keyboard is left behind
        page.wait_for_timeout(300)
        assert page.evaluate("document.activeElement.id") == "gh-one", "the keyboard is left behind"
        for want, then in (("I’ll take it", "Give it back"), ("Mark urgent", "Remove urgent mark")):
            b = page.get_by_role("button", name=want)
            b.focus()
            page.keyboard.press("Enter")
            page.get_by_role("button", name=then).wait_for()
        wide(page, f"staff request at {w}")
        rules(page, f"staff request at {w}")
        picture(page, f"staff-help-{w}")
        page.get_by_role("button", name="Remove urgent mark").click()
        page.get_by_role("button", name="Give it back").click()
        page.get_by_role("button", name="I’ll take it").wait_for()

    # The owner answers a question and reads a request.
    for w, h in ((390, 844), (1280, 900)):
        page = context(viewport={"width": w, "height": h}).new_page()
        watch(page, "owner dashboard")
        page.goto(base + "/owner/?desk=page")
        page.locator('input[x-model="email"]').first.fill("garden@example.com")
        page.locator('input[x-model="password"]').first.fill("owner-password")
        page.keyboard.press("Enter")
        page.locator("#facts .fact").first.wait_for()
        before = page.locator("#facts .chip").first.inner_text()
        if w == 390:
            page.locator('#facts input[name="fact-hot_water"][value="yes"]').check()
            page.wait_for_function("b => document.querySelector('#facts .chip').innerText !== b", arg=before)
        assert page.locator("#facts .error:visible").count() == 1, "the clash with the amenities list should show once"
        wide(page, f"owner answers at {w}")
        rules(page, f"owner answers at {w}")
        if shots:
            page.locator("#facts").screenshot(path=f"{shots}/owner-facts-{w}.png")
    # ghms.ng's console: the removed review and the guest's words about it.
    page = context(viewport={"width": 1280, "height": 900}).new_page()
    watch(page, "console")
    page.goto(base + "/admin/")
    page.locator('input[x-model="email"]').first.fill("ops@platform.example")
    page.locator('input[x-model="password"]').first.fill("admin-password-123")
    page.keyboard.press("Enter")
    page.wait_for_timeout(1000)
    page.goto(base + "/admin/#/reviews?off=1")
    page.get_by_text("The guest asks for a second look").wait_for()
    assert page.get_by_role("button", name="Leave it off").is_visible() and not page.get_by_role("button", name="Remove", exact=True).is_visible()
    wide(page, "console removed reviews")
    rules(page, "console removed reviews")
    picture(page, "console-removed")
    browser.close()
print(f"{len(PAGES)} pages at {len(SIZES)} sizes, {len(faults)} faults")
sys.exit(1 if faults else 0)
