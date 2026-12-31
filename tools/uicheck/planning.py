#!/usr/bin/env python3
"""planning: orders to a supplier, equipment with its depreciation, a budget,
and a manager's decision about a cash shortage, in a browser (T223, dev only).
The figures on the screen are compared each time.

  go build -o hms ./cmd/hms
  python3 tools/uicheck/planning.py --hms ./hms [--shots DIR] [--dark] [--width 1280] [--axe axe.min.js]

It starts its own hotel server in a temporary folder. Never point it at a
real hotel.
"""
import argparse, datetime, os, subprocess, sys, tempfile, time, urllib.request
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from uicheck import accounts_page, free_port
from workday import API, PW, bad, check as same
from playwright.sync_api import sync_playwright

def check(what, ok, more=""): same(what + (f" {more}" if more and not ok else ""), bool(ok), True)

ap = argparse.ArgumentParser()
ap.add_argument("--hms", required=True); ap.add_argument("--shots"); ap.add_argument("--dark", action="store_true"); ap.add_argument("--width", type=int, default=1280); ap.add_argument("--axe")
a = ap.parse_args()
if a.shots: os.makedirs(a.shots, exist_ok=True)
d = tempfile.mkdtemp(); port = free_port(); base = f"http://127.0.0.1:{port}"
srv = subprocess.Popen([os.path.abspath(a.hms), "edge", "-data", d, "-listen", f"127.0.0.1:{port}", "-admin-password", PW], stdout=open(d + "/log", "w"), stderr=subprocess.STDOUT)
try:
    for _ in range(100):
        try: urllib.request.build_opener(urllib.request.ProxyHandler({})).open(base + "/", timeout=1); break
        except Exception: time.sleep(.1)
    api = API(base); api.login("admin")
    std = api("admin", "POST", "/room-types", {"name": "Standard", "rate_kobo": 2500000, "capacity": 2})
    rooms = [api("admin", "POST", "/rooms", {"number": str(101 + n), "room_type_id": std["id"], "active": True}) for n in range(3)]
    today = datetime.date.fromisoformat(api("admin", "GET", "/me")["today"])
    beer = api("admin", "POST", "/stock", {"name": "Star", "unit": "crate", "cost_kobo": 900000, "active": True})
    api("admin", "POST", "/accounts/parties", {"kind": "supplier", "name": "Depot Drinks", "terms_days": 7, "active": True})
    api("admin", "POST", "/staff", {"username": "bisi", "password": PW, "role": "frontdesk"}); api.login("bisi")
    sh = api("bisi", "POST", "/shifts", {"float_kobo": 1000000}); api("bisi", "POST", f"/shifts/{sh['id']}/close", {"counted_cash_kobo": 900000, "note": "Not sure"})

    with sync_playwright() as p:
        b = p.chromium.launch(**({"executable_path": "/usr/bin/google-chrome"} if os.path.exists("/usr/bin/google-chrome") else {}))
        pg = b.new_context(viewport={"width": a.width, "height": 900}, accept_downloads=True).new_page(); errs = []; wide = []; axe = []
        pg.on("pageerror", lambda e: errs.append(str(e))); pg.on("console", lambda m: errs.append(m.text) if m.type == "error" else None)
        if a.dark: pg.add_init_script("localStorage.setItem('hms_theme','dark')")
        def shot(name):
            pg.wait_for_timeout(350)
            over = pg.evaluate("document.documentElement.scrollWidth - innerWidth")
            if over > 0: wide.append((name, over))
            if a.axe:
                pg.evaluate(open(a.axe).read())
                for v in pg.evaluate("axe.run(document,{runOnly:['wcag2a','wcag2aa','wcag21aa']}).then(r=>r.violations.map(v=>[v.id,v.nodes.length,v.nodes[0].html.slice(0,160)]))"): axe.append((name, *v))
            if a.shots: pg.screenshot(path=f"{a.shots}/{name}.png", full_page=True)
        def seen(text): return pg.locator(f"text={text}").locator("visible=true").count() > 0
        def field(label): return pg.get_by_label(label, exact=False).locator("visible=true").first
        def press(name): pg.get_by_role("button", name=name, exact=True).locator("visible=true").first.click(); pg.wait_for_timeout(400)

        pg.goto(base + "/"); pg.fill("input[autocomplete=username]", "admin"); pg.fill("input[type=password]", PW); pg.click("form button")
        pg.wait_for_selector("#staff-menu", state="attached"); pg.goto(base + "/#/accounts"); pg.wait_for_selector(".ac-tabs")
        accounts_page(pg, "Suppliers"); press("Orders"); check("no orders yet", seen("Nothing has been ordered yet")); press("Write an order")
        pg.locator("select[x-model='po.party']").select_option(label="Depot Drinks"); pg.locator("select[x-model='po.account']").select_option("exp:food and drinks")
        pg.locator("select[x-model='l.item']").first.select_option(label="Star"); pg.locator("input[x-model='l.qty']").first.fill("10")
        press("Add a line"); pg.locator("input[x-model='l.name']").nth(1).fill("Ice"); pg.locator("input[x-model='l.qty']").nth(1).fill("2.5"); pg.locator("input[x-model='l.price']").nth(1).fill("400")
        check("the order's total", seen("Together ₦91,000.00")); shot("1-order"); press("Approve the order")
        check("ordered", seen("PO-") and seen("0 of 10 crate came")); pg.locator(".po-came input").first.fill("6"); press("Save the delivery")
        check("part of it came", seen("6 of 10 crate came") and seen("₦54,000.00")); shot("2-delivery")
        check("the store's count followed", [s["on_hand"] for s in api("admin", "GET", "/stock")] == [6])
        press("Enter their bill"); check("the bill starts with what came", field("Amount").input_value() == "54000.00")
        field("Amount").fill("56000"); field("Their bill number").fill("INV-1"); press("Put it in the books"); check("more than came needs a reason", seen("Say why in the details"))
        field("Details").fill("Transport"); press("Put it in the books"); check("and says so on the bill", seen("₦2,000 more than what came")); shot("3-bill")

        accounts_page(pg, "Equipment"); check("an empty list says why it helps", seen("Nothing is on the list yet")); press("Add equipment")
        first = today.replace(day=1); last = (first - datetime.timedelta(days=1)).replace(day=1)
        field("Name").fill("60 kVA generator"); pg.locator("select[x-model='eq.account']").select_option("std:generator"); check("the depreciation account follows", pg.locator("select[x-model='eq.dep_account']").input_value() == "std:dep:power")
        field("Bought on").fill(str(last)); field("Cost").fill("1200000"); field("First month taken off").fill(str(last)[:7]); field("Used up over how many months").fill("12"); check("what a month takes", seen("₦100,000.00 a month")); shot("4-equipment"); press("Save")
        check("it isn't in the books yet, and it says so", seen("isn’t on the list, or is on the list and isn’t in the books")); check("last month's depreciation", seen("Together") and seen("₦100,000.00")); shot("5-depreciation")
        press("Put it in the books"); check("taken off", seen("taken off up to") and seen("₦1,100,000.00")); check("not twice", seen("depreciation is already written up to"))
        press("Sold or scrapped: 60 kVA generator"); field("What became of it").fill("Scrapped"); shot("6-gone"); press("Put it in the books"); check("gone", seen("Gone on")); shot("7-gone")

        accounts_page(pg, "Budget"); press("Write a budget"); pg.locator("select[x-model='bgAdd']").select_option("exp:food and drinks"); pg.wait_for_timeout(200)
        pg.locator(".bg-grid input").first.fill("50000"); press("Same every month for Food and Drinks"); check("every month filled", pg.locator(".bg-grid input").nth(11).input_value() == "50000"); shot("8-budget"); press("Make it the budget")
        check("worse than planned this month", seen("₦56,000.00") and seen("Left over")); shot("9-budget")

        pg.goto(base + "/#/shifts"); pg.wait_for_selector("text=All shifts"); pg.locator("tr.click").first.click(); pg.wait_for_selector("text=You looked at this difference")
        pg.locator("input[x-model='sReview']").fill("Change given wrongly"); press("To be paid back"); check("the decision is on the handover", seen("To be paid back by") and seen("Change given wrongly")); shot("10-shift")
        s = api("admin", "GET", f"/accounts/statements?from={last}&to={(today.replace(day=28) + datetime.timedelta(days=5)).replace(day=1)}")
        at = {r["key"]: r["closing_kobo"] for r in s["trial"]}
        check("the books", at.get("std:suppliers") == -5600000 and at.get("exp:depreciation") == 10000000 and at.get("std:loss") == 110000000 and at.get("std:dep:power", 0) == 0, at)
        pg.goto(base + "/#/accounts"); pg.wait_for_selector(".ac-tabs"); accounts_page(pg, "Overview"); pg.wait_for_selector(".ac-eq"); check("the reports agree", seen("All 5 figures agree"))
        check("no script errors", not [e for e in errs if "409" not in e], list(dict.fromkeys(errs))[:5]); check("nothing wider than the screen", not wide, wide); check("no access faults", not axe, axe[:8])
finally:
    srv.terminate()
print("\n%d wrong" % len(bad)); sys.exit(bool(bad))
