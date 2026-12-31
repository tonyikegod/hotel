#!/usr/bin/env python3
"""workday: one working day at a demo hotel, every department, in a browser
(T106, dev only). Each person signs in on their own screen and does their
job by pressing buttons; then every figure is checked against what was done:
stock, bills, cash, reports.

  go build -o hms ./cmd/hms
  python3 tools/uicheck/workday.py --hms ./hms [--shots DIR]

It starts its own hotel server in a temporary folder. Never point it at a
real hotel.
"""
import argparse, datetime, json, os, subprocess, sys, tempfile, time, urllib.error, urllib.request
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from uicheck import free_port

PW = "a-demo-password-1"
bad, good = [], 0


def check(what, got, want):
    global good
    if got == want: good += 1; print(f"  ok    {what}: {got}")
    else: bad.append(f"{what}: {got}, should be {want}"); print(f"  WRONG {what}: {got}, should be {want}")


class API:
    def __init__(self, base): self.b, self.t = base + "/api/v1", {}
    def __call__(self, user, m, p, body=None, ok=True):
        r = urllib.request.Request(self.b + p, method=m, data=json.dumps(body).encode() if body is not None else None,
            headers={"Content-Type": "application/json", **({"Authorization": "Bearer " + self.t[user]} if user in self.t else {})})
        try: return json.loads(urllib.request.build_opener(urllib.request.ProxyHandler({})).open(r).read() or b"null")
        except urllib.error.HTTPError as e:
            if ok: raise RuntimeError(f"{m} {p}: {e.code} {e.read()[:200]}")
            return e.code
    def login(self, user): self.t[user] = self("", "POST", "/auth/login", {"username": user, "password": PW})["token"]


class Person:
    """Someone at their own screen."""
    def __init__(self, browser, base, user, shots, width=1280):
        self.user, self.shots, self.base = user, shots, base
        self.pg = browser.new_context(viewport={"width": width, "height": 900}).new_page(); self.errs = []
        self.pg.on("pageerror", lambda e: self.errs.append(str(e)) if str(e) not in self.errs else None)
        self.pg.goto(base + "/"); self.pg.fill("input[autocomplete=username]", user); self.pg.fill("input[type=password]", PW)
        self.pg.click("form button"); self.pg.wait_for_selector("#staff-menu", state="attached"); self.wait()
    def wait(self, ms=350): self.pg.wait_for_timeout(ms)
    def go(self, where): self.pg.goto(self.base + "/#/" + where); self.wait(700)
    def see(self, sel):
        for i in range(self.pg.locator(sel).count()):
            if self.pg.locator(sel).nth(i).is_visible(): return self.pg.locator(sel).nth(i)
    def tap(self, sel, times=1):
        for _ in range(20):
            el = self.see(sel)
            if el and el.is_enabled(): break
            self.wait(150)
        if not el: raise RuntimeError(f"{self.user} can't see {sel} at {self.pg.url}")
        if times == 1: el.click()
        else: el.evaluate("(b, n) => { for (let i = 0; i < n; i++) b.click(); }", times) # an impatient finger
        self.wait()
    def type(self, sel, v):
        el = self.see(sel)
        if not el: raise RuntimeError(f"{self.user} can't see {sel} at {self.pg.url}")
        el.fill(str(v)); self.wait(120)
    def pick(self, sel, label):
        el = self.see(sel); opts = [o.strip() for o in el.locator("option").all_inner_texts()]
        el.select_option(index=next(i for i, o in enumerate(opts) if label in o)); self.wait(200)
    def shot(self, name):
        if self.shots: self.pg.screenshot(path=f"{self.shots}/{name}.png", full_page=False)
    def text(self): return self.pg.locator("main").inner_text()


def day(p, base, shots, fixed):
    a = API(base); a.t = {}
    a.login("admin")
    for u, n, r in [("amaka", "Amaka Eze", "frontdesk"), ("bisi", "Bisi Ade", "housekeeping"), ("tunde", "Tunde Bello", "pos"), ("kemi", "Kemi Lawal", "kitchen"), ("musa", "Musa Garba", "store")]:
        a("admin", "POST", "/staff", {"username": u, "full_name": n, "password": "first-" + PW, "role": r})
        a.t[u] = a("", "POST", "/auth/login", {"username": u, "password": "first-" + PW})["token"]
        a(u, "POST", "/auth/password", {"current": "first-" + PW, "new": PW}); a.login(u)
    today = a("admin", "GET", "/me")["today"]; D = lambda n: (datetime.date.fromisoformat(today) + datetime.timedelta(n)).isoformat()
    std = a("admin", "POST", "/room-types", {"name": "Standard", "rate_kobo": 2500000, "capacity": 2})
    rooms = {n: a("admin", "POST", "/rooms", {"number": n, "room_type_id": std["id"], "active": True})["id"] for n in ("101", "102", "103")}
    rest = a("admin", "POST", "/outlets", {"name": "Restaurant", "active": True}); bar = a("admin", "POST", "/outlets", {"name": "Pool bar", "active": True})
    stock = {n: a("admin", "POST", "/stock", {"name": n, "unit": u, "cost_kobo": c, "reorder_level": r, "active": True})["id"] for n, u, c, r in
             [("Star lager", "bottle", 60000, 5), ("Rice", "kg", 150000, 2), ("Soap", "pcs", 20000, 2)]}
    a("admin", "POST", "/menu", {"outlet_id": bar["id"], "name": "Star lager", "category": "Beer", "price_kobo": 100000, "active": True, "stock_item_id": stock["Star lager"], "stock_qty": 1})
    a("admin", "POST", "/menu", {"outlet_id": rest["id"], "name": "Jollof rice", "category": "Mains", "price_kobo": 450000, "kitchen": True, "active": True, "stock_item_id": stock["Rice"], "stock_qty": 0.25})
    a("admin", "POST", "/menu", {"outlet_id": rest["id"], "name": "Chapman", "category": "Drinks", "price_kobo": 180000, "active": True})
    a("admin", "POST", "/tables", {"outlet_id": rest["id"], "name": "T1", "seats": 4, "active": True})
    on_hand = lambda n: next(s["on_hand"] for s in a("admin", "GET", "/stock") if s["name"] == n)

    print("\nStore: goods arrive, the bar asks for drinks, the store hands them out")
    musa = Person(p, base, "musa", shots); musa.go("stock")
    for n, q in [("Star lager", 48), ("Rice", 10), ("Soap", 20)]:
        musa.tap(f"tr.click:has-text('{n}')"); musa.type("input[x-model='mv.qty']", q); musa.type("input[x-model='mv.note']", "Invoice 77"); musa.tap(".drawer button:text-is('Save')", 3); musa.wait(500)
        musa.tap(".drawer button:text-is('Close')")
        check(f"{n} received once although Save was pressed three times", on_hand(n), q)
    musa.shot("store")
    tunde = Person(p, base, "tunde", shots)
    if tunde.see("a:has-text('Stock')") or True:
        tunde.go("stock")
        tunde.pick("select[x-model\\.number=depItem]", "Star lager"); tunde.pick("select[x-model\\.number=depTo]", "Bar"); tunde.type("input[x-model=depQty]", 24); tunde.tap("button:has-text('Send request')"); tunde.wait(500)
    musa.go("home"); musa.go("stock"); musa.shot("store-request")
    musa.tap("button:text-is('Approve')"); musa.wait(500); musa.tap("button:text-is('Issue stock')", 2); musa.wait(600)
    dep = a("admin", "GET", "/departments"); ids = {d["name"]: str(d["id"]) for d in dep["Departments"]}
    print("   departments:", list(ids), "outlets take from", dep["Outlets"])
    barid = next(v for k, v in ids.items() if "Bar" in k)
    check("bar has the 24 bottles, handed out once", dep["Balances"][barid].get(str(stock["Star lager"])), 24)
    check("main store keeps 24", dep["Balances"]["1"].get(str(stock["Star lager"])), 24)
    check("the hotel still owns 48", on_hand("Star lager"), 48)

    print("\nFront desk: a walk-in pays part, a second guest is checked in")
    amaka = Person(p, base, "amaka", shots)
    amaka.go("shifts"); amaka.type("input[x-model='sOpen.float']", 10000); amaka.tap("button:has-text('Open shift')"); amaka.wait(400)
    for room, name, dep_ in [("101", "Ada Obi", 30000), ("102", "Chinedu Okafor", 25000)]:
        amaka.go("home"); amaka.go("new"); amaka.tap(f".choice button:has-text('{room}')"); amaka.type("input[x-model='nb.name']", name); amaka.type("input[x-model='nb.phone']", "+2348031112233")
        if room == "101": amaka.pg.evaluate("d => { const s = Alpine.$data(document.body); s.nb.check_out = d; s.loadFree && 0; }", D(2)); amaka.wait(400)
        amaka.type("input[x-model='nb.deposit']", dep_); amaka.tap("button:has-text('Book room')", 2); amaka.wait(900)
    found = a("admin", "GET", "/bookings/search?q=Ada")
    check("one booking for Ada although the button was pressed twice", len(found), 1)
    ada = found[0]["ref"]; chin = a("admin", "GET", "/bookings/search?q=Chinedu")[0]["ref"]
    amaka.shot("booking")

    print("\nBar: a cash sale, pressed twice")
    tunde.go("shifts"); tunde.type("input[x-model='sOpen.float']", 5000); tunde.tap("button:has-text('Open shift')"); tunde.wait(400)
    tunde.go("pos"); tunde.tap("button:text-is('Pool bar')"); tunde.wait(500)
    for _ in range(3): tunde.tap(".menu-btn:has-text('Star lager')"); tunde.wait(250)
    tunde.shot("bar-order"); tunde.tap("button:text-is('Cash')", 3); tunde.wait(700)
    check("3 bottles left the stock, once", on_hand("Star lager"), 45)
    sold = a("admin", "GET", "/orders/closed?page=1&outlet_id=" + str(bar["id"]))
    check("one bar sale of ₦3,000", (sold["sold"], sold["sold_kobo"]), (1, 300000))

    print("\nRestaurant and kitchen: a table orders, the cook cooks, it goes on the room")
    tunde.tap("button:text-is('Restaurant')"); tunde.wait(500); tunde.tap(".table-btn:has-text('T1')"); tunde.wait(400)
    tunde.tap(".menu-btn:has-text('Jollof')"); tunde.wait(250); tunde.tap(".menu-btn:has-text('Jollof')"); tunde.wait(250); tunde.tap(".menu-btn:has-text('Chapman')"); tunde.wait(400)
    kemi = Person(p, base, "kemi", shots); kemi.go("kitchen"); kemi.shot("kitchen"); t = kemi.text()
    check("the kitchen sees the dish, in plain words", ("Jollof rice" in t, "Waiting" in t, "preparing" in t), (True, True, False))
    check("a drink is not sent to the kitchen", "Chapman" in t, False)
    for b in ["Start cooking", "Mark ready"]:
        while kemi.see(f"button:text-is('{b}')"): kemi.tap(f"button:text-is('{b}')", 2); kemi.wait(500)
    kemi.shot("kitchen-ready")
    tunde.go("home"); tunde.go("pos"); tunde.tap("button:text-is('Restaurant')"); tunde.wait(500)
    if not tunde.see("button:text-is('Charge to room')"): tunde.tap(".table-btn:has-text('T1')"); tunde.wait(400)
    check("the waiter sees it is ready", "Ready to serve" in tunde.text(), True)
    tunde.shot("restaurant-order")
    tunde.tap("button:text-is('Charge to room')"); tunde.wait(400); tunde.pick("select[x-model=chargeRef]", "101"); tunde.tap("button:text-is('Charge to room')", 2); tunde.wait(700)
    bill = a("admin", "GET", "/bookings/" + ada)
    check("Ada's bill has the meal once: 2 × ₦4,500 + ₦1,800", bill["charges_kobo"], 1080000)
    check("half a kilo of rice used", on_hand("Rice"), 9.5)
    while kemi.see("button:text-is('Mark served')"): kemi.tap("button:text-is('Mark served')"); kemi.wait(400)

    print("\nFront desk: the second guest leaves; the room needs cleaning")
    amaka.go("booking/" + chin); amaka.tap("button:text-is('Check out')"); amaka.wait(800)
    check("checked out", a("admin", "GET", "/bookings/" + chin)["booking"]["status"], "checked_out")
    print("\nHousekeeping: given out, cleaned with supplies, inspected")
    amaka.go("hk"); amaka.pick("select[x-model='hk.to']", "Bisi"); amaka.tap("button:has-text('Select matching unassigned dirty rooms')"); amaka.wait(200); amaka.tap("button:has-text('Assign 1 room')"); amaka.wait(500)
    bisi = Person(p, base, "bisi", shots, 390); bisi.go("hk"); bisi.shot("cleaning"); bisi.tap("button:text-is('Start cleaning')"); bisi.wait(400); bisi.tap("button:text-is('Finish cleaning')"); bisi.wait(300)
    if not bisi.see("select[aria-label='Supply 1']"): bisi.tap("button:text-is('Add another supply')")
    bisi.pick("select[aria-label='Supply 1']", "Soap"); bisi.type("input[aria-label^='How many']", 2); bisi.tap("button:has-text('Room is clean')", 2); bisi.wait(600)
    check("2 soaps used, once", on_hand("Soap"), 18)
    amaka.go("home"); amaka.go("hk"); amaka.shot("cleaning-supervisor"); amaka.tap("button:text-is('Pass')" if amaka.see("button:text-is('Pass')") else "button:has-text('Passed')" if amaka.see("button:has-text('Passed')") else "button:has-text('nspect')"); amaka.wait(500)
    check("room 102 is ready again", next(r["hk_status"] for r in a("admin", "GET", "/board") if r["number"] == "102"), "inspected")

    print("\nMaintenance: reported, given out, fixed with a cost")
    admin = Person(p, base, "admin", shots); bisi.go("maintenance")
    if bisi.see("button:has-text('Report a fault')"): bisi.tap("button:has-text('Report a fault')"); bisi.wait(300)
    bisi.pick("select[x-model='mtNew.room_id']", "103"); bisi.type("input[x-model='mtNew.title']", "Tap leaking"); bisi.tap("form button:has-text('Report')", 2); bisi.wait(600)
    check("one repair although Report was pressed twice", len(a("admin", "GET", "/maintenance?show=active")), 1)
    admin.go("maintenance"); admin.shot("repairs"); admin.tap("button:text-is('Mark fixed')" if admin.see("button:text-is('Mark fixed')") else "button:text-is('Fixed')" if admin.see("button:text-is('Fixed')") else "button:has-text('Mark as fixed')" if admin.see("button:has-text('Mark as fixed')") else "button:has-text('ixed')"); admin.wait(300)
    admin.type("input[x-model='mtAct.resolution']", "New washer"); admin.type("input[x-model='mtAct.cost']", 3500); admin.tap("form button:not(.ghost):has-text('ixed')"); admin.wait(600)
    check("nothing left to repair", len(a("admin", "GET", "/maintenance?show=active")), 0)

    print("\nAccounts: an expense; the cashiers count their money")
    admin.go("expenses"); admin.type("input[x-model='ex.category']", "Fuel"); admin.type("input[x-model='ex.amount']", 12000); admin.type("input[x-model='ex.description']", "Diesel"); admin.tap("button:has-text('Record expense')", 2); admin.wait(800)
    check("one expense although Record was pressed twice", a("admin", "GET", "/expenses?page=1")["total"], 1)
    # the hotel PC saves, but the Wi-Fi drops before the answer arrives; the person presses again
    lost = []
    def lose(route):
        if not lost: lost.append(route.fetch()); route.abort()
        else: route.continue_()
    admin.pg.route("**/api/v1/expenses", lambda r: lose(r) if r.request.method == "POST" else r.continue_())
    admin.go("home"); admin.go("expenses"); admin.type("input[x-model='ex.category']", "Repairs"); admin.type("input[x-model='ex.amount']", 8000); admin.tap("button:has-text('Record expense')"); admin.wait(600); admin.shot("wifi-lost")
    check("after the Wi-Fi dropped the form still has the amount", admin.see("input[x-model='ex.amount']").input_value(), "8000")
    admin.tap("button:has-text('Record expense')"); admin.wait(800); admin.pg.unroute("**/api/v1/expenses")
    check("one more expense, not two, after trying again", a("admin", "GET", "/expenses?page=1")["total"], 2)
    amaka.go("shifts"); sh = a("amaka", "GET", "/shifts/current")["shift"]
    check("front desk should have float + deposits: ₦65,000", sh["expected_cash_kobo"], 6500000)
    amaka.type("input[x-model='sClose.cash']", 65000); amaka.shot("shift"); amaka.tap("button:has-text('Close shift')"); amaka.wait(700)
    tunde.go("shifts"); check("bar should have float + sale: ₦8,000", a("tunde", "GET", "/shifts/current")["shift"]["expected_cash_kobo"], 800000)
    tunde.type("input[x-model='sClose.cash']", 7500); tunde.type("input[x-model='sClose.note'], textarea[x-model='sClose.note']", "500 short, gave wrong change"); tunde.tap("button:has-text('Close shift')"); tunde.wait(700)
    sh = a("admin", "GET", "/shifts?page=1")["items"]
    check("the ₦500 short is shown against Tunde only", sorted((s["staff_name"], s["cash_difference_kobo"]) for s in sh), [("Amaka Eze", 0), ("Tunde Bello", -50000)])

    print("\nManagement: the reports agree with the day")
    q = f"?from={today}&to={D(1)}"
    s = a("admin", "GET", "/reports/summary" + q); pay = a("admin", "GET", "/reports/payments" + q); sales = a("admin", "GET", "/reports/sales" + q); prof = a("admin", "GET", "/reports/profit" + q); st = a("admin", "GET", "/reports/stock" + q)
    json.dump({"summary": s, "payments": pay, "sales": sales, "profit": prof, "stock": st}, open((shots or tempfile.gettempdir()) + "/reports.json", "w"), indent=1)
    check("money received: ₦55,000 at the desk + ₦3,000 at the bar", sum(s["payments"].values()) if "payments" in s else None, 5800000)
    check("bar and restaurant sales: ₦3,000 + ₦10,800", s.get("pos_sales_kobo"), 1380000)
    check("expenses: diesel ₦12,000 + repairs ₦8,000", a("admin", "GET", "/reports/expenses" + q)["total_kobo"], 2000000)
    admin.go("reports"); admin.wait(600); admin.shot("reports")
    print("\nNight audit: yesterday is closed")
    amaka.go("close"); amaka.shot("night-audit")
    if amaka.see("button:has-text('Close ')"):
        amaka.tap("button:has-text('Close ')"); amaka.tap(".dialog button:has-text('Close the day')"); amaka.wait(700)
    check("a closed day can be reached", a("admin", "GET", "/day-close?page=1")["total"], 1)

    print("\nPermissions: nobody can do another department's work")
    for u, m, path, body in [("kemi", "GET", "/bookings/" + ada, None), ("bisi", "GET", "/reports/summary" + q, None), ("tunde", "POST", "/stock/%d/move" % stock["Soap"], {"kind": "receive", "qty": 5}),
                             ("musa", "POST", "/orders", {"outlet_id": bar["id"]}), ("amaka", "POST", "/expenses/1/void", {"reason": "x"}), ("kemi", "GET", "/shifts?page=1", None), ("bisi", "GET", "/guests?page=1", None), ("musa", "GET", "/audit", None)]:
        check(f"{u} {m} {path.split('?')[0]} refused", a(u, m, path, body, ok=False), 403)
    for x in (musa, tunde, amaka, kemi, bisi, admin):
        if x.errs: bad.append(f"errors on {x.user}'s screen: {x.errs}")


def main():
    ap = argparse.ArgumentParser(); ap.add_argument("--hms", default="./hms"); ap.add_argument("--shots", default=""); o = ap.parse_args()
    from playwright.sync_api import sync_playwright
    tmp, port = tempfile.mkdtemp(prefix="workday-"), free_port(); base = f"http://127.0.0.1:{port}"
    srv = subprocess.Popen([o.hms, "edge", "-data", tmp, "-listen", f"127.0.0.1:{port}", "-admin-password", PW], stdout=open(tmp + "/log", "w"), stderr=subprocess.STDOUT)
    try:
        time.sleep(2)
        if o.shots: os.makedirs(o.shots, exist_ok=True)
        with sync_playwright() as p:
            b = p.chromium.launch(args=["--no-proxy-server"])
            try: day(b, base, o.shots, False)
            except Exception as e: bad.append("stopped: " + str(e).split("\n")[0][:300])
    finally: srv.terminate()
    print(f"\n{good} checks right, {len(bad)} wrong"); [print("  -", x) for x in bad]
    sys.exit(bool(bad))


if __name__ == "__main__": main()
