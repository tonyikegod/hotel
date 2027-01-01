#!/usr/bin/env python3
"""screens: Stock, Room power, Setup, Expenses and Cash shift, used the way a
person does, on a computer and a phone (T236, dev only).

  go build -o hms ./cmd/hms
  python3 tools/uicheck/screens.py --hms ./hms [--shots DIR] [--dark] [--width 1280] [--axe axe.min.js]

It starts its own hotel server in a temporary folder. Never point it at a
real hotel.
"""
import argparse, os, subprocess, sys, tempfile, time, urllib.request
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from uicheck import free_port
from workday import API, PW, bad, check as same
from playwright.sync_api import sync_playwright

def check(what, ok, more=""): same(what + (f" {more}" if more and not ok else ""), bool(ok), True)

ap = argparse.ArgumentParser()
ap.add_argument("--hms", required=True); ap.add_argument("--shots"); ap.add_argument("--dark", action="store_true"); ap.add_argument("--width", type=int, default=1280); ap.add_argument("--axe")
a = ap.parse_args(); phone = a.width <= 600
if a.shots: os.makedirs(a.shots, exist_ok=True)
d = tempfile.mkdtemp(); port = free_port(); base = f"http://127.0.0.1:{port}"
srv = subprocess.Popen([os.path.abspath(a.hms), "edge", "-data", d, "-listen", f"127.0.0.1:{port}", "-admin-password", PW], stdout=open(d + "/log", "w"), stderr=subprocess.STDOUT)
try:
    for _ in range(100):
        try: urllib.request.build_opener(urllib.request.ProxyHandler({})).open(base + "/", timeout=1); break
        except Exception: time.sleep(.1)
    api = API(base); api.login("admin"); A = lambda *x: api("admin", *x)
    with sync_playwright() as p:
        b = p.chromium.launch(**({"executable_path": "/usr/bin/google-chrome"} if os.path.exists("/usr/bin/google-chrome") else {}))
        pg = b.new_context(viewport={"width": a.width, "height": 844}).new_page(); errs = []; wide = []; axe = []
        pg.on("pageerror", lambda e: errs.append(str(e))); pg.on("console", lambda m: errs.append(m.text) if m.type == "error" else None)
        if a.dark: pg.add_init_script("localStorage.setItem('hms_theme','dark')")
        def shot(name):
            pg.wait_for_timeout(350)
            over = pg.evaluate("document.documentElement.scrollWidth - innerWidth")
            side = pg.evaluate("[...document.querySelectorAll('main *')].filter(e => e.offsetParent && e.scrollWidth > e.clientWidth + 1 && ['auto','scroll'].includes(getComputedStyle(e).overflowX)).length") if phone else 0
            if over > 0 or side: wide.append((name, over, side))
            if a.axe:
                pg.evaluate(open(a.axe).read())
                for v in pg.evaluate("axe.run(document,{runOnly:['wcag2a','wcag2aa','wcag21aa']}).then(r=>r.violations.map(v=>[v.id,v.nodes.length,v.nodes[0].html.slice(0,160)]))"): axe.append((name, *v))
            if a.shots: pg.screenshot(path=f"{a.shots}/{name}.png", full_page=True)
        def seen(text): return pg.locator(f"main >> text={text}").locator("visible=true").count() > 0
        def field(label): return pg.get_by_label(label, exact=False).locator("visible=true").first
        def press(name): pg.get_by_role("button", name=name, exact=True).locator("visible=true").first.click(); pg.wait_for_timeout(450)
        def go(view): pg.goto(base + "/#/" + view); pg.wait_for_timeout(700)
        def part(name): # a part of Setup or a report: a list on a phone, buttons on a computer
            if phone: pg.locator(".pick select:visible").select_option(label=name); pg.wait_for_timeout(400)
            else: press(name)
        pg.goto(base + "/"); pg.fill("input[autocomplete=username]", "admin"); pg.fill("input[type=password]", PW); pg.click("form button"); pg.wait_for_selector("#staff-menu", state="attached")

        go("setup"); check("a new hotel starts with the first room type's form", seen("Add room type")); check("no technical keys in the way", not seen("Tuya")); field("Name").fill("Standard"); field("Rate per night").fill("25000"); press("Save")
        check("saved, and the form steps aside", seen("₦25,000") and not seen("Add room type") and seen("Add a room type")); shot("1-types")
        part("Rooms"); field("Room number").fill("101"); press("Save"); press("Add a room"); check("ready to type", pg.evaluate("document.activeElement.getAttribute('x-model')") == "rm.number"); field("Room number").fill("102"); press("Save"); check("two rooms", len(A("GET", "/rooms")) == 2)
        pg.locator("tr.click", has_text="101").first.focus(); pg.keyboard.press("Enter"); pg.wait_for_timeout(400); check("a row opens from the keyboard", seen("Edit room 101")); shot("2-room"); press("Cancel"); check("cancelled", not seen("Edit room 101"))
        for name in ("Seasons & taxes", "Bar & restaurant menu", "Staff", "Roles & permissions", "Hotel profile", "Online booking", "Check-in & out", "Invoices & receipts", "Backups & data"): part(name); shot("3-setup-" + name.split()[0].lower())
        check("the hotel's data is with the backups", seen("Hotel data") and seen("Back up now"))

        go("stock"); check("an empty store asks for the first item", seen("Add stock item")); field("Name").fill("Star lager"); field("Category").fill("Beer"); field("Unit").fill("bottle"); field("Tell me when").fill("10"); press("Save")
        for n in ("Fanta", "Rice", "Soap", "Towels", "Water", "Yam"): A("POST", f"/stock/{A('POST', '/stock', {'name': n, 'unit': 'pcs', 'active': True})['id']}/move", {"kind": "receive", "qty": 9, "note": "x"})
        go("home"); go("stock"); pg.locator("tr.click", has_text="Star lager").first.click(); pg.wait_for_timeout(400); field("How many").fill("48"); field("Note").fill("Invoice 77"); press("Save"); press("Close"); check("48 came in", seen("48 bottle")); check("nothing is low", not seen("running low"))
        A("POST", "/stock/1/move", {"kind": "issue", "qty": 40, "note": "Party"}); go("home"); go("stock"); check("it says what is low", seen("running low")); press("Show"); check("only that one", pg.locator("tr.click:visible").count() == 1); shot("4-low"); press("Show all items")
        field("Find an item").fill("ric"); pg.wait_for_timeout(300); check("found by a part of the name", pg.locator("tr.click:visible").count() == 1); field("Find an item").fill("")
        press("Move stock"); pg.locator("select[x-model\\.number=depItem]").select_option(label="Star lager · bottle"); pg.locator("select[x-model\\.number=depTo]").select_option(label="Bar"); field("Quantity").fill("5"); press("Send request"); shot("5-move")
        press("Items"); check("what is asked for comes first", seen("Waiting for you") and seen("Bar: 5 × Star lager")); shot("6-asked"); press("Approve"); press("Issue stock"); check("done, and out of the way", not seen("Waiting for you")); press("Departments"); check("but still on record", seen("Issued by")); shot("7-departments")

        go("power"); check("no room yet, and why it helps", seen("No room is connected yet")); shot("8-power"); press("Connect a room"); check("the ways to connect one", seen("Nearby devices") and seen("Get keys from Tuya cloud") and seen("Bring in a device file")); shot("9-connect")
        A("POST", "/power", {"name": "Room 101 breaker", "room_id": A("GET", "/rooms")[0]["id"], "device_id": "dev1", "local_key": "0123456789abcdef", "ip": "127.0.0.1", "version": "3.5", "switch_dp": "1"}); go("home"); go("power"); press("Set up"); pg.get_by_role("button", name="Test Room 101 breaker").click(); pg.wait_for_timeout(1500)
        go("home"); go("power"); press("Set up"); check("a silent device is explained in plain words", seen("It does not answer") and not seen("dial tcp")); shot("10-silent"); press("Times"); shot("11-times"); press("Electricity"); check("today's use", seen("Electricity each room used")); shot("12-use")

        go("expenses"); field("Amount").fill("12000"); field("Category").fill("Diesel"); field("What for").fill("20 litres"); press("Record expense"); check("recorded with four fields, dated today", seen("₦12,000") and seen("20 litres")); shot("13-expenses")
        go("shifts"); field("Float in the drawer").fill("5000"); press("Open shift"); check("the shift is open", seen("Cash that should be in the drawer")); shot("14-shift")
        go("reports"); part("Money received"); check("the report changes", seen("Money received")); shot("15-reports")
        for t in ("Profit", "Rooms", "Bar & restaurant", "Tax", "Stock value", "Booking sources"): part(t); shot("15-" + t.split()[0])
        go("close"); shot("16-close"); go("register"); shot("17-register"); go("hk"); shot("18-cleaning")
        errs = [e for e in errs if "409" not in e]; check("no script errors", not errs, errs[:5])  # 409: the breaker that isn't there
        check("nothing to push sideways", not wide, wide); check("no access faults", not axe, axe[:8])
finally:
    srv.terminate()
print("\n%d wrong" % len(bad)); sys.exit(bool(bad))
