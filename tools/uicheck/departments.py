#!/usr/bin/env python3
"""departments: what the store holds in money, profit by department, a month's
salaries, and a supplier's statement as a PDF, in a browser (T225 to T227).
The figures on the screen are compared each time.

  go build -o hms ./cmd/hms
  python3 tools/uicheck/departments.py --hms ./hms [--shots DIR] [--dark] [--width 1280] [--axe axe.min.js]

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
    A = lambda *x: api("admin", *x)
    std = A("POST", "/room-types", {"name": "Standard", "rate_kobo": 2500000, "capacity": 2}); A("POST", "/rooms", {"number": "101", "room_type_id": std["id"], "active": True})
    today = datetime.date.fromisoformat(A("GET", "/me")["today"]); month = str(today)[:7]
    star = A("POST", "/stock", {"name": "Star", "unit": "bottle", "category": "Beer", "cost_kobo": 90000, "active": True}); A("POST", "/stock/%d/move" % star["id"], {"kind": "receive", "qty": 10, "note": "First"})
    bar = A("POST", "/outlets", {"name": "Pool bar", "active": True}); dish = A("POST", "/menu", {"outlet_id": bar["id"], "name": "Star", "price_kobo": 100000, "stock_item_id": star["id"], "stock_qty": 1, "active": True})
    party = A("POST", "/accounts/parties", {"kind": "supplier", "name": "Depot Drinks", "terms_days": 7, "active": True})
    def sell(n):
        o = A("POST", "/orders", {"outlet_id": bar["id"], "label": "T1"}); A("POST", f"/orders/{o['ref']}/items", {"menu_item_id": dish["id"], "qty": n}); A("POST", f"/orders/{o['ref']}/pay", {"method": "cash"})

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
        accounts_page(pg, "Stock value"); check("it says it is a comparison", seen("For comparison only")); check("it starts with a count", seen("Set it up once") and seen("0 of 3 done")); shot("1-stock-empty")
        press("Signed counts"); press("Sign a count"); check("no cost is filled in", pg.locator(".sv-line input").first.input_value() == "" and seen("10 bottle")); check("it can't be signed without costs", pg.get_by_role("button", name="Sign and start from it").is_disabled())
        pg.locator(".sv-line input").first.fill("5000"); field("Where the costs come from").fill("Bills of November"); shot("2-count"); press("Sign and start from it"); check("signed", seen("Approved") and seen("₦5,000.00"))
        sell(4); A("POST", "/stock/%d/move" % star["id"], {"kind": "receive", "qty": 6, "note": "From the market"})
        press("Value"); check("a delivery without a cost is named, not guessed", seen("1 item can’t be valued") and seen("A delivery has no cost yet")); shot("3-no-cost")
        press("Type its cost"); press("Type the cost of Star"); field("What all of it cost").fill("4200"); field("Where it comes from").fill("Receipt 12"); shot("4-cost"); press("Save the cost"); check("every delivery has a cost", seen("Every delivery since the last signed count has a cost"))
        press("Sorting"); field("beer").select_option("alcohol"); pg.get_by_label("Food and Drinks", exact=True).check(); shot("5-sorting"); press("Save"); check("sorted", seen("Approved by"))
        press("Value"); check("4 of 10 left at 500 each, 6 came for 4,200", seen("₦5,000.00") and seen("₦4,200.00") and seen("₦2,000.00") and seen("₦7,200.00")); check("goods in what the bar sold", seen("50%")); check("beside the books", seen("Profit would be lower by") and seen("came into the store but isn’t in the books")); shot("6-value")
        press("Show every item"); check("by item", seen("12 bottle left")); press("Show the parts")

        accounts_page(pg, "Suppliers"); press("No bill yet"); check("nothing is waiting for a bill", seen("Every delivery had its bill")); press("Orders")
        o = A("POST", "/accounts/purchases", {"party_id": party["id"], "account": "exp:food and drinks", "approve": True, "lines": [{"stock_item_id": star["id"], "qty": 5000, "price_kobo": 80000}]}); A("POST", f"/accounts/purchases/{o['id']}/receive", {"came": [{"line": o["lines"][0]["id"], "qty": 5000}]})
        press("No bill yet"); check("what came without a bill", seen("₦4,000.00 to be billed")); shot("7-no-bill")
        A("POST", "/accounts/party-records", {"party_id": party["id"], "kind": "bill", "date": str(today), "kobo": 400000, "account": "exp:food and drinks", "order_id": o["id"], "their_ref": "INV-7", "approve": True})
        pg.locator(".ac-seg button", has_text="Accounts").click(); pg.wait_for_timeout(400); pg.locator("button.ac-row", has_text="Depot Drinks").first.click(); pg.wait_for_timeout(400)
        with pg.expect_download() as dl: press("Download PDF")
        f = dl.value.path(); data = open(f, "rb").read(); check("the statement is a PDF", data[:5] == b"%PDF-" and dl.value.suggested_filename.endswith(".pdf"), dl.value.suggested_filename)
        if a.shots: open(a.shots + "/statement.pdf", "wb").write(data)

        accounts_page(pg, "Departments"); check("the bar's income", seen("₦4,000.00") and seen("isn’t given to a department")); shot("8-departments")
        press("Share the costs"); check("it starts with what isn't given", seen("Food and Drinks")); check("not ready", pg.get_by_role("button", name="Share costs this way").is_disabled())
        pct = pg.locator(".dp-pct input"); pct.nth(1).fill("70"); check("part of it", seen("70% of 100% is given")); pct.nth(pct.count() - 1).fill("30"); field("Why this way").fill("Count of November"); shot("9-share"); press("Share costs this way")
        check("shared", not seen("isn’t given to a department")); press(bar["name"]); check("its costs", seen("₦2,800.00")); shot("10-shared")

        accounts_page(pg, "Salaries"); check("no rates are assumed", seen("doesn’t work out tax")); row = pg.locator(".bg-grid tbody tr").first.locator("input"); row.nth(0).fill("4"); row.nth(1).fill("400000"); row.nth(2).fill("20000"); check("what is paid out", seen("₦380,000.00")); shot("11-salaries")
        csv = tempfile.mktemp(suffix=".csv"); open(csv, "w").write("Name,Department,Gross\nAda,Rooms,5\n"); pg.set_input_files("input[type=file]", csv); pg.wait_for_timeout(400); check("a file with names is refused", seen("Leave out names"))
        open(csv, "w").write("Department,People,Gross,PAYE\nRooms,3,300000,10000\n"); pg.set_input_files("input[type=file]", csv); pg.wait_for_timeout(400); check("a file of totals is read", row.nth(1).input_value() == "300000.00")
        press("Put it in the books"); check("in the books", seen("is in the books")); shot("12-paid")
        d = A("GET", f"/accounts/departments?from={month}-01&to={(today.replace(day=28) + datetime.timedelta(days=5)).replace(day=1)}"); s = A("GET", f"/accounts/statements?from={month}-01&to={(today.replace(day=28) + datetime.timedelta(days=5)).replace(day=1)}")
        check("the departments add up to the books", d["total"]["profit_kobo"] == s["net_profit"]["kobo"] == 400000 - 400000 - 30000000, (d["total"], s["net_profit"]))
        pg.goto(base + "/#/accounts"); pg.wait_for_selector(".ac-tabs"); accounts_page(pg, "Overview"); pg.wait_for_selector(".ac-eq"); check("the reports agree", seen("All 5 figures agree"))
        check("nothing left to do says so, or lists it", seen("To do") or seen("Nothing waits for you in Accounts"))
        A("POST", "/stock/%d/move" % star["id"], {"kind": "receive", "qty": 1, "note": "Market"}); accounts_page(pg, "Statements"); accounts_page(pg, "Overview"); pg.wait_for_selector(".ac-todo")
        check("a delivery without a cost is on the list", seen("1 delivery has no cost yet")); shot("13-todo"); pg.locator(".ac-todo .ac-row", has_text="no cost yet").click(); pg.wait_for_timeout(600); check("and leads there", seen("What deliveries cost") and pg.locator(".ac-row", has_text="Star, 1 bottle").count() > 0)
        check("each page has its address", pg.url.endswith("#/accounts/stock"), pg.url); pg.locator(".ac-sub button", has_text="Equipment").click(); pg.wait_for_timeout(500); pg.go_back(); pg.wait_for_timeout(600); check("Back goes back", pg.url.endswith("#/accounts/stock") and seen("For comparison only"), pg.url)
        pg.goto(base + "/#/accounts/closing"); pg.wait_for_timeout(700); check("an address opens its page", seen("Closed so far")); pg.goto(base + "/#/accounts/nonsense"); pg.wait_for_timeout(700); check("a wrong address opens the overview", pg.locator(".ac-tabs [aria-current=true]").inner_text().startswith("Overview"))
        if a.width > 600:
            pg.keyboard.press("/"); pg.keyboard.type("wages"); pg.wait_for_timeout(400); check("the search box finds a page of Accounts", seen("In Accounts")); pg.keyboard.press("Escape")
        else:
            for name in ("Departments", "Stock value", "Salaries", "Budget"):
                accounts_page(pg, name); over = pg.evaluate("[...document.querySelectorAll('.tablewrap')].filter(e => e.offsetParent && e.scrollWidth > e.clientWidth + 1).length"); check(name + " fits a phone without pushing sideways", over == 0, over)
        check("no script errors", not [e for e in errs if "400" not in e], list(dict.fromkeys(errs))[:5]); check("nothing wider than the screen", not wide, wide); check("no access faults", not axe, axe[:8])
finally:
    srv.terminate()
print("\n%d wrong" % len(bad)); sys.exit(bool(bad))
