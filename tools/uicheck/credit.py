#!/usr/bin/env python3
"""credit: a company that pays later and a supplier who is paid later, in a
browser (T222, dev only). A guest's bill is charged to a company, the company
pays with tax kept back, a supplier's bill is entered, half paid and undone,
and the figures on the screen are compared each time.

  go build -o hms ./cmd/hms
  python3 tools/uicheck/credit.py --hms ./hms [--shots DIR] [--dark] [--width 1280] [--axe axe.min.js]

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
    b1 = api("admin", "POST", "/bookings", {"room_id": rooms[0]["id"], "check_in": str(today), "check_out": str(today + datetime.timedelta(days=2)), "check_in_now": True,
                                            "guest": {"name": "Ada Obi", "phone": "+2348031112233"}})
    ref = b1.get("ref") or b1["booking"]["ref"]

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
        accounts_page(pg, "Companies"); shot("1-no-companies"); check("the empty list says what to do", seen("No company has an account yet"))
        press("Add a company"); field("Name").fill("Acme Nigeria Ltd"); field("Days to pay").fill("14"); field("The most they may owe").fill("40000"); shot("2-add-company"); press("Save")
        check("the company's page", seen("Left to charge") and seen("₦40,000.00"))

        pg.goto(f"{base}/#/booking/{ref}"); pg.wait_for_selector("text=Still to pay")
        press("Charge to a company"); check("over the limit is said before sending", seen("may owe only ₦40,000 more"))
        check("and can't be sent", pg.get_by_role("button", name="Charge ₦50,000 to Acme Nigeria Ltd").is_disabled())
        pg.locator("input[x-model='co.amount']").fill("30000"); pg.locator("input[x-model='co.ref']").fill("LPO 77"); shot("3-charge"); check("no leave to go over is asked when nobody is over", not seen("Let them go over"))
        press("Charge ₦30,000 to Acme Nigeria Ltd")
        check("the bill shows who took it over", seen("Charged to Acme Nigeria Ltd") and seen("their order LPO 77"))
        check("the guest owes the rest", pg.locator(".big").first.inner_text().strip() == "₦20,000"); shot("4-bill")

        pg.goto(base + "/#/accounts"); pg.wait_for_selector(".ac-tabs"); accounts_page(pg, "Companies"); pg.click("text=Acme Nigeria Ltd"); pg.wait_for_timeout(500)
        press("Payment received"); field("What they paid off").fill("30000"); field("Withholding tax in it").fill("1500")
        pg.locator(".pt-bill input[type=checkbox]").first.check(); pg.wait_for_timeout(200)
        check("ticking a bill fills in the amount", pg.locator(".pt-bill>input").first.input_value() == "30000.00" and seen("All of it is put against bills"))
        check("what reaches the bank", seen("₦28,500.00 reaches the bank")); shot("5-payment"); press("Put it in the books")
        check("nothing owed now", seen("Nothing owed") and seen("Settled by")); shot("6-company")

        accounts_page(pg, "Suppliers"); press("Add a supplier"); field("Name").fill("Depot Drinks"); press("Save"); press("Bill from them")
        field("Amount").fill("100000"); pg.locator("select[x-model='ptForm.account']").select_option("exp:food and drinks"); field("Their bill number").fill("INV-9"); shot("7-supplier-bill"); press("Put it in the books")
        press("Pay them"); field("Amount").fill("60000"); pg.locator(".pt-bill input[type=checkbox]").first.check(); press("Put it in the books")
        check("half paid", seen("The hotel owes") and seen("₦40,000.00")); shot("8-supplier")
        pg.locator(".pt-doc", has_text="Payment made").get_by_role("button", name="Undo").click(); pg.get_by_label("Why?", exact=False).first.fill("bounced")
        pg.locator("form", has_text="Undo SP-").locator("button").first.click(); pg.wait_for_timeout(600)
        check("undone and owed again", seen("Undone by") and seen("₦100,000.00")); shot("9-undone")
        press("All suppliers"); press("What is due"); check("the report agrees with the books", seen("agrees with the books") and not seen("isn’t on anyone’s page")); shot("10-ages")
        with pg.expect_download() as dl: press("CSV")
        text = open(dl.value.path(), encoding="utf-8-sig").read(); check("the CSV has the total", "Depot Drinks" in text and "100000.00" in text)

        s = api("admin", "GET", f"/accounts/statements?from={today.replace(day=1)}&to={(today.replace(day=28) + datetime.timedelta(days=5)).replace(day=1)}")
        at = {r["key"]: r["closing_kobo"] for r in s["trial"]}
        check("the books say the same", at.get("std:suppliers") == -10000000 and at.get("std:corporate", 0) == 0 and at.get("std:whtcredit") == 150000 and at.get("transfer") == 2850000)
        accounts_page(pg, "Overview"); pg.wait_for_selector(".ac-eq"); check("the reports agree", seen("All 5 figures agree"))
        check("no script errors", not errs, list(dict.fromkeys(errs))[:5]); check("nothing wider than the screen", not wide, wide); check("no access faults", not axe, axe[:8])
finally:
    srv.terminate()
print("\n%d wrong" % len(bad)); sys.exit(bool(bad))
