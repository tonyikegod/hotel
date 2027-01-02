#!/usr/bin/env python3
"""guest_pages: every public page and every part of the owner's dashboard, at
the sizes people really have, in light and dark, and then on a slow phone
(T249). Started by TestGuestPagesBrowser with a made-up hotel and directory.

  guest_pages.py BASE CHECK_IN CHECK_OUT [SHOTS]

It fails on script errors, sideways scrolling, text under 14 px or hard to
read, overlapping text, controls under 44 px, a control stuck under a bar, and
layout shift over 0.1. HMS_AXE=axe.min.js adds the accessibility rules.
"""
import json, os, statistics, sys, time
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from uicheck import MEASURE, CLS, COVERED
from playwright.sync_api import sync_playwright

BASE, IN, OUT = sys.argv[1:4]; SHOTS = sys.argv[4] if len(sys.argv) > 4 else ""
WIDTHS = [int(w) for w in os.environ.get("HMS_WIDTHS", "320,360,375,390,414,768,1280").split(",")]
stay = f"check_in={IN}&check_out={OUT}"
PAGES = {
    "home": "/", "find": "/find", "find-town": "/find?q=hotels+in+Ikeja", "find-dates": f"/find?{stay}&adults=2", "find-sentence": "/find?q=Lekki&has=pool&has=parking&max=30000",
    "find-none": "/find?q=zzqqxx", "directory": "/directory", "state": "/directory/lagos", "town": "/directory/lagos/ikeja", "listed-hotel": "LISTED",
    "hotel": "/h/garden/", "hotel-dates": f"/h/garden/?{stay}", "compare": "/compare?h=garden&h=lagoon", "saved": "/saved", "jobs": "/jobs", "for-hotels": "/for-hotels", "signup": "/signup",
    "downloads": "/downloads", "help": "/help", "help-book": "/help/book", "questions": "/questions", "contact": "/contact", "privacy": "/privacy", "terms": "/terms", "booking": "/booking", "missing": "/no-such-page",
}
OWNER = ["overview", "bookings", "rooms", "listing", "payments", "transfers", "billing", "shifts", "activity", "alerts", "jobs", "help", "settings"]
# 1.6 Mbit/s, 300 ms and a processor six times slower than this one
SLOW = {"offline": False, "latency": 300, "downloadThroughput": 1.6e6 / 8, "uploadThroughput": 750e3 / 8}
VITALS = """window.__lcp = 0; window.__long = 0;
try { new PerformanceObserver(l => { for (const e of l.getEntries()) window.__lcp = e.startTime }).observe({type: 'largest-contentful-paint', buffered: true});
new PerformanceObserver(l => { for (const e of l.getEntries()) window.__long += Math.max(0, e.duration - 50) }).observe({type: 'longtask', buffered: true}) } catch (e) {}"""
# What isn't a fault here: a name whose whole card is the link, a field whose
# label is the thing tapped, words kept for screen readers only (size 0), and
# words on a photo, whose colour can't be read from the styles.
NOT = """window.notThis = (kind, el) => {
  const after = getComputedStyle(el, '::after');
  if (kind === 'control') return after.position === 'absolute' && after.content !== 'none' && parseFloat(after.height) >= 44 || el.tagName === 'INPUT' && (el.closest('label')?.offsetHeight || 0) >= 44;
  return parseFloat(getComputedStyle(el).fontSize) === 0 || !!el.closest('a')?.querySelector('img:not([src*=logo])');
};"""
axe = open(os.environ["HMS_AXE"]).read() if os.environ.get("HMS_AXE") else ""
bad = []


def look(pg, name, width, errors):
    what = pg.evaluate(MEASURE); out = []
    for k in ("sideways", "overlap", "lowContrast"):
        if what[k]: out.append((k, what[k]))
    if what["tiny"]: out.append(("small text", what["tinyAt"]))
    if what["small44"] and width < 1000: out.append(("small control", what["small"]))
    under = pg.evaluate(COVERED, "top")
    pg.evaluate("scrollTo(0, document.documentElement.scrollHeight)"); pg.wait_for_timeout(60)
    under += pg.evaluate(COVERED, "bottom"); pg.evaluate("scrollTo(0, 0)")
    if under: out.append(("under a bar", under))
    cls = pg.evaluate("window.__cls || 0")
    if cls > .1: out.append(("layout shift", round(cls, 3)))
    if axe:
        pg.evaluate(axe)
        v = pg.evaluate("axe.run(document, {runOnly: ['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa']}).then(r => r.violations.map(v => [v.id, v.nodes.length, v.nodes[0].html.slice(0, 140)]))")
        if v: out.append(("axe", v))
    if errors: out.append(("script error", list(errors)))
    errors.clear()
    for x in out: bad.append((name, width, *x)); print("WRONG", name, width, *x)


with sync_playwright() as p:
    b = p.chromium.launch(**({"executable_path": "/usr/bin/google-chrome"} if os.path.exists("/usr/bin/google-chrome") else {}))
    first = b.new_page(); first.goto(BASE + "/find?q=hotels+in+Ikeja")
    PAGES["listed-hotel"] = first.evaluate("document.querySelector('a[href^=\"/directory/hotel/\"]').getAttribute('href')"); first.close()
    seen = 0
    for width in WIDTHS:
        for theme in ("light", "dark"):
            c = b.new_context(viewport={"width": width, "height": 800}, color_scheme=theme, reduced_motion="reduce"); pg = c.new_page(); errors = []
            pg.add_init_script(CLS + NOT); pg.on("pageerror", lambda e: errors.append(str(e)))
            pg.on("console", lambda m: errors.append(m.text) if m.type == "error" and "404" not in m.text else None)
            for name, path in PAGES.items():
                pg.goto(BASE + path, wait_until="load")
                for _ in range(20):  # its button can be pressed once the offline helper has kept a page
                    if name != "saved" or pg.locator("#device-clear").is_enabled(): break
                    pg.wait_for_timeout(300); pg.reload(wait_until="load"); pg.wait_for_timeout(200)
                pg.wait_for_timeout(120); look(pg, name + " " + theme, width, errors); seen += 1
                if SHOTS: pg.screenshot(path=f"{SHOTS}/{name}-{width}-{theme}.png", full_page=width < 800)
                if name == "home":
                    if width <= 860:
                        pg.locator("header .menu > summary").click()
                        pg.locator("header .menu a[href='/downloads']").click()
                    else:
                        pg.locator("header .main-nav a[href='/downloads']").click()
                    pg.wait_for_url(BASE + "/downloads")
                    assert pg.get_by_role("heading", name="Downloads", exact=True).is_visible()
            pg.goto(BASE + "/owner/garden"); pg.goto(BASE + "/owner/"); pg.wait_for_timeout(300)
            pg.locator("input[type=email]:visible, input[autocomplete=username]:visible").first.fill("garden@example.com"); pg.locator("input[autocomplete=current-password]:visible").first.fill("owner-password"); pg.keyboard.press("Enter")
            pg.wait_for_function("document.body._x_dataStack?.[0]?.ov || Alpine.$data(document.querySelector('[x-data]'))?.ov", timeout=15000)
            for name in OWNER:
                pg.evaluate("n => Alpine.$data(document.querySelector('[x-data]')).show(n)", name); pg.wait_for_load_state("networkidle"); pg.wait_for_timeout(200)
                look(pg, "owner " + name + " " + theme, width, errors); seen += 1
                if SHOTS: pg.screenshot(path=f"{SHOTS}/owner-{name}-{width}-{theme}.png", full_page=width < 800)
            c.close()
    print(seen, "screens looked at;", len(bad), "findings")
    rounds = int(os.environ.get("HMS_SLOW_ROUNDS", "0"))
    for name in ("home", "find", "find-town", "find-dates", "listed-hotel", "hotel", "hotel-dates", "directory", "town", "for-hotels") if rounds else ():
        for kind in ("cold", "warm"):
            lcp, work, size, count = [], [], [], []
            for _ in range(rounds):
                c = b.new_context(viewport={"width": 360, "height": 740}, device_scale_factor=2, is_mobile=True, has_touch=True, service_workers="block"); pg = c.new_page()
                pg.add_init_script(CLS + VITALS); got = []
                s = c.new_cdp_session(pg); s.send("Network.enable"); s.send("Network.emulateNetworkConditions", SLOW); s.send("Emulation.setCPUThrottlingRate", {"rate": 6})
                s.on("Network.loadingFinished", lambda e: got.append(e["encodedDataLength"]))
                if kind == "warm": pg.goto(BASE + PAGES[name], wait_until="load"); got.clear()
                pg.goto(BASE + PAGES[name], wait_until="load"); pg.wait_for_timeout(400)
                lcp.append(pg.evaluate("__lcp")); work.append(pg.evaluate("__long")); size.append(sum(got)); count.append(len(got)); c.close()
            at = lambda q, x: sorted(x)[min(len(x) - 1, int(len(x) * q))]
            print(f"SLOW {name:13} {kind} LCP median {statistics.median(lcp):5.0f} p75 {at(.75, lcp):5.0f} p95 {at(.95, lcp):5.0f} ms  script over 50 ms: {statistics.median(work):4.0f} ms  {statistics.median(size) / 1024:5.0f} KB in {statistics.median(count):.0f} files")
    b.close()
sys.exit(1 if bad else 0)
