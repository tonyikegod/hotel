#!/usr/bin/env python3
"""accounts: an accountant's first morning in Accounts, in a browser (T164,
dev only). It fills a demo hotel with three months of work, then sets up the
opening balances from a CSV, writes journals in plain words, reads every
statement, follows a figure to where it came from, closes a month and opens it
again, checking the figures on the screen each time.

  go build -o hms ./cmd/hms
  python3 tools/uicheck/accounts.py --hms ./hms [--shots DIR] [--dark] [--width 1280]

It starts its own hotel server in a temporary folder. Never point it at a
real hotel.
"""
import argparse, datetime, os, random, sqlite3, subprocess, sys, tempfile, time, urllib.request
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from uicheck import free_port
from workday import API, PW, bad, check
import workday
from playwright.sync_api import sync_playwright

ap = argparse.ArgumentParser()
ap.add_argument("--hms", required=True); ap.add_argument("--shots"); ap.add_argument("--dark", action="store_true"); ap.add_argument("--width", type=int, default=1280)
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
    dlx = api("admin", "POST", "/room-types", {"name": "Deluxe", "rate_kobo": 4500000, "capacity": 3})
    for n in range(12): api("admin", "POST", "/rooms", {"number": str(101 + n), "room_type_id": (std if n < 8 else dlx)["id"], "active": True})
    bar = api("admin", "POST", "/outlets", {"name": "Restaurant", "active": True})
    today = datetime.date.fromisoformat(api("admin", "GET", "/me")["today"])
    first = today.replace(day=1); last = (first - datetime.timedelta(days=1)).replace(day=1); start = (last - datetime.timedelta(days=1)).replace(day=1)

    api("admin", "POST", "/profile", {"address": "14 Ọba Adéṣidà Road, Akure", "phone": "0803 000 0000", "email": "stay@example.com"})
    # Three months of trading, written straight into the demo hotel's file.
    db = next(os.path.join(r, f) for r, _, fs in os.walk(d) for f in fs if f.endswith(".db")); random.seed(7)
    c = sqlite3.connect(db, timeout=20); n = 0
    c.execute("INSERT INTO guests (id, name, phone, updated_at) VALUES (900, 'Ada Obi', '+2348031112233', '')")
    day = start
    while day < today:
        at = f"{day}T10:00:00Z"
        for room in range(1, 13):
            if (day.toordinal() + room) % 3 or random.random() < .3 or (room > 8 and random.random() < .4): continue
            n += 1; rate = 2500000 if room <= 8 else 4500000; out = day + datetime.timedelta(days=2)
            c.execute("INSERT INTO bookings (ref, room_id, guest_id, check_in, check_out, status, source, total_kobo, created_at, updated_at) VALUES (?,?,900,?,?,'checked_out','desk',?,?,?)",
                      (f"BK-{n:04d}", room, str(day), str(out), rate * 2, at, at))
            bid = c.execute("SELECT last_insert_rowid()").fetchone()[0]
            c.execute("INSERT INTO folio_lines (booking_id, kind, description, amount_kobo, method, staff_name, created_at, updated_at) VALUES (?,'payment','Room paid',?,?,'Amaka',?,?)",
                      (bid, rate * 2 if random.random() < .93 else rate, random.choice(["transfer", "transfer", "pos", "cash"]), at, at))
        for _ in range(random.randint(3, 8)):
            n += 1; v = random.randint(8, 60) * 50000
            c.execute("INSERT INTO orders (ref, outlet_id, status, total_kobo, subtotal_kobo, method, created_at, closed_at, updated_at) VALUES (?,?,'paid',?,?,'cash',?,?,?)", (f"ORD-{n:05d}", bar["id"], v, v, at, at, at))
            c.execute("INSERT INTO order_payments (order_id, method, amount_kobo, created_at) VALUES (last_insert_rowid(),'cash',?,?)", (v, at))
        for cat, every, lo, hi in [("Diesel", 3, 90, 160), ("Food and drinks", 2, 40, 120), ("Electricity", 10, 80, 150), ("Repairs", 9, 15, 90), ("Internet", 30, 35, 35), ("Salaries", 30, 1450, 1450), ("Supplies", 5, 10, 45)]:
            if day.day % every == 0: c.execute("INSERT INTO expenses (date, category, description, amount_kobo, method, created_at, updated_at) VALUES (?,?,'',?,?,?,?)",
                                              (str(day), cat, random.randint(lo, hi) * 100000, "transfer" if hi > 100 else "cash", at, at))
        day += datetime.timedelta(days=1)
    c.execute("INSERT OR REPLACE INTO meta (key, value) VALUES ('tenant_name', 'Demo Hotel Ọláyẹmí')")
    c.commit(); c.close()

    with sync_playwright() as p:
        b = p.chromium.launch(); ctx = b.new_context(viewport={"width": a.width, "height": 900}, accept_downloads=True); pg = ctx.new_page(); errs = []
        pg.on("pageerror", lambda e: errs.append(str(e))); pg.on("console", lambda m: errs.append(m.text) if m.type == "error" else None)
        if a.dark: pg.add_init_script("localStorage.setItem('hms_theme','dark')")
        pg.goto(base + "/"); pg.fill("input[autocomplete=username]", "admin"); pg.fill("input[type=password]", PW); pg.click("form button")
        pg.wait_for_selector("#staff-menu", state="attached"); pg.goto(base + "/#/accounts"); pg.wait_for_selector(".ac-eq")
        wide = []
        def shot(name):
            pg.wait_for_timeout(350)
            over = pg.evaluate("document.documentElement.scrollWidth - innerWidth")
            if over > 0: wide.append(f"{name}: {over}px too wide")
            small = pg.evaluate("[...document.querySelectorAll('main button, main input, main select')].filter(e => e.offsetParent && e.type !== 'radio' && e.type !== 'checkbox' && e.getBoundingClientRect().height < 43.5).map(e => (e.textContent || e.placeholder).trim().slice(0, 30))")
            if small: wide.append(f"{name}: small to tap: {small[:4]}")
            if a.shots: pg.screenshot(path=f"{a.shots}/{name}.png", full_page=True)
        def tab(name): pg.click(f".ac-tabs button:has-text('{name}')"); pg.wait_for_timeout(500)
        data = lambda e: pg.evaluate("e => { const d = Alpine.$data(document.body); return new Function('d', 'return ' + e)(d); }", e)
        shot("1-overview-new")

        # Opening balances from the old books, dated the first day of trading.
        pg.click("text=Enter opening balances"); pg.wait_for_selector(".ac-grid")
        pg.fill(".ac-write input[type=date]", str(start)); pg.wait_for_timeout(300)
        csv = "Account,Debit,Credit\nHotel Bank Account,\"8,400,000.00\",\nCash on Hand,\"350,000\",\nGenerators,\"6,000,000\",\nFurniture and Fittings,\"9,500,000\",\nDepreciation to Date - Generators and Solar,,\"1,200,000\"\nZenith Loan,,\"5,000,000\"\nSuppliers,,\"740,000\"\nOwner's Capital,,\"15,000,000\"\nProfit from Earlier Years,,\"2,310,000\"\nTotal,24250000,24250000\n"
        pg.set_input_files(".ac-bring input[type=file]", {"name": "tb.csv", "mimeType": "text/csv", "buffer": csv.encode()}); pg.wait_for_timeout(500)
        check("one account isn't recognised", pg.locator(".gr.bad").count(), 1)
        shot("2-opening")
        pg.locator(".gr.bad select").select_option("std:bankloan"); pg.wait_for_timeout(200)
        check("it balances", pg.locator(".ac-diff").inner_text().startswith("It balances: ₦24,250,000.00"), True)
        pg.click("button:has-text('Put it in the books')"); pg.wait_for_timeout(700)
        check("opening balances are in", data("d.jvList[0].status"), "posted")

        # What happened, in plain words.
        def write(name, picks, typed, memo):
            pg.click(f".ac-does button:has(b:text-is('{name}'))"); pg.wait_for_selector(".ac-write"); pg.wait_for_timeout(150)
            for i, v in enumerate(picks): pg.locator(".ac-write .form select").nth(i).select_option(v)
            money = pg.locator(".ac-write .form input[inputmode=decimal]")
            for i, v in enumerate(typed): money.nth(i).fill(v)
            pg.fill(".ac-write .wide input", memo); pg.wait_for_timeout(200)
        write("Card or online money reached the bank", ["pos", "transfer"], ["500,000", "497,500"], "POS payout"); shot("3-settlement")
        check("the charge is worked out", "Payment Charges\t₦2,500.00" in pg.locator(".ac-pre").inner_text(), True)
        pg.click("button:has-text('Put it in the books')"); pg.wait_for_timeout(600)
        write("Moved money", ["cash", "transfer"], ["1,000,000"], "Cash banked"); pg.click("button:has-text('Put it in the books')"); pg.wait_for_timeout(600)
        write("Bought equipment", ["std:aircon", "transfer"], ["780,000"], "Air conditioners for 4 rooms"); pg.click("button:has-text('Put it in the books')"); pg.wait_for_timeout(600)
        write("Depreciation", ["std:dep:power"], ["100,000"], "Generator, this month"); pg.click("button:has-text('Save as a draft')"); pg.wait_for_timeout(600)
        check("journals written", len(data("d.jvList")), 5); shot("4-journals")
        pg.click(".ac-row:has-text('Generator, this month')"); pg.wait_for_timeout(400); shot("5-one-journal"); pg.click("button:text-is('Approve')"); pg.wait_for_timeout(600)

        tab("Overview"); shot("6-overview")
        s = data("d.acS")
        check("the two beams agree", s["assets"]["kobo"], s["liabilities"]["kobo"] + s["equity"]["kobo"])
        tab("Statements"); shot("7-profit")
        for i, name in enumerate(["Balance sheet", "Cash flow", "Owner’s money", "Trial balance"]):
            pg.click(f".ac-seg button:text-is('{name}')"); shot(f"8-{i}-{name.split()[0].lower()}")
        with pg.expect_download() as dl: pg.click("button:has-text('PDF of all')")
        if a.shots: dl.value.save_as(a.shots + "/statements.pdf")
        tab("Accounts"); shot("9-accounts"); pg.click(".ac-names .ac-row:has-text('Hotel Bank Account')"); pg.wait_for_selector(".ac-lrow"); shot("10-bank")
        end = data("d.acL.closing_kobo")
        pg.click(".ac-bank summary")
        pg.locator(".ac-bank input[type=text]").first.fill("100")
        pg.locator(".ac-bank input[type=text]").last.fill("125.50")
        sample = f"Date,Reference,Amount\n{data('d.acL.from')},DEMO,25.50\n"
        pg.set_input_files(".ac-bank input[type=file]", {"name": "bank.csv", "mimeType": "text/csv", "buffer": sample.encode()})
        pg.click(".ac-bank button[type=submit]")
        pg.wait_for_selector(".ac-bank-result")
        check("statement preview", pg.locator(".ac-bank-result dd").first.inner_text(), "₦25.50")
        shot("10-bank-check")
        pg.locator(".ac-bank input[type=text]").last.fill("125.51")
        check("changing a balance clears the old result", pg.locator(".ac-bank-result").count(), 0)
        pg.click(".ac-bank button[type=submit]")
        pg.wait_for_selector(".ac-bank [role=alert]")
        check("one kobo difference", "₦125.50" in pg.locator(".ac-bank [role=alert]").inner_text(), True)
        pg.click(".ac-bank button:text-is('Clear')")
        pg.click(".ac-bank summary")
        check("the bank's page ends at the balance sheet's figure", end, next(l["kobo"] for l in s["balance"][0]["lines"] if l["key"] == "transfer"))
        pg.fill(".ac-sheet .find input", "payout"); pg.wait_for_timeout(1200); check("finding a line keeps the balances", data("[d.acLRows.length, d.acL.closing_kobo]"), [1, end])
        pg.click(".ac-lrow:has-text('POS payout')"); pg.wait_for_selector("h2:has-text('POS payout')"); check("a line leads to its journal", data("d.jvOne.total_kobo"), 50000000)
        tab("Daily entries"); shot("11-daily")

        tab("Closing"); shot("12-closing")
        name = data("d.clName(d.cl)"); pg.click(".btn.big"); pg.wait_for_timeout(900)
        check("closed", data("d.cl.closes.length"), 1); shot("13-closed")
        check("an expense can't go into it", api("admin", "POST", "/expenses", {"date": str(start), "category": "Diesel", "amount_kobo": 100, "method": "cash"}, ok=False), 409)
        pg.click("button:text-is('Reopen')"); pg.fill("form:has-text('Why reopen') input", "Missed a receipt"); pg.click("form:has-text('Why reopen') button.danger"); pg.wait_for_timeout(700)
        check("open again", data("d.cl.closes[0].reopened"), True)
        tab("QuickBooks"); shot("14-quickbooks")
        check("errors in the browser", sorted(set(errs)), []); check("layout", wide, [])
        b.close()
finally:
    srv.terminate(); srv.wait()
print(f"\n{workday.good} checks passed, {len(bad)} failed"); sys.exit(bool(bad))
