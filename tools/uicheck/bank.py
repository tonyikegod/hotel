#!/usr/bin/env python3
"""bank: check a made-up bank statement against the books, pressed as an
accountant presses it (T200, dev only).

  python3 tools/uicheck/bank.py --hms ./hms [--shots DIR]

It starts its own demo hotel in a temporary folder. Never a real one.
"""
import argparse, datetime, json, os, shutil, subprocess, sys, tempfile, time, urllib.request
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from uicheck import USERS, free_port

bad = []


def check(what, ok, got=""):
    print(("  ok    " if ok else "  WRONG ") + what + ("" if ok else f": {got}"))
    if not ok: bad.append(what)


def main():
    ap = argparse.ArgumentParser(); ap.add_argument("--hms", default="./hms"); ap.add_argument("--shots", default=""); a = ap.parse_args()
    from playwright.sync_api import sync_playwright
    for w, h in ((1280, 900), (390, 844)):
        tmp, port = tempfile.mkdtemp(prefix="bank-"), free_port(); base = f"http://127.0.0.1:{port}"
        proc = subprocess.Popen([a.hms, "edge", "-data", tmp, "-listen", f"127.0.0.1:{port}", "-admin-password", USERS["admin"]], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        net = urllib.request.build_opener(urllib.request.ProxyHandler({})); tok = [""]

        def api(m, p, body=None):
            r = urllib.request.Request(base + "/api/v1" + p, method=m, data=None if body is None else json.dumps(body).encode(), headers={"Content-Type": "application/json", "Authorization": "Bearer " + tok[0]})
            return json.loads(net.open(r, timeout=10).read() or b"null")
        try:
            for _ in range(100):
                try: tok[0] = api("POST", "/auth/login", {"username": "admin", "password": USERS["admin"]})["token"]; break
                except Exception: time.sleep(0.1)
            rt = api("POST", "/room-types", {"name": "Standard", "rate_kobo": 2500000}); today = api("GET", "/today")["date"]
            d = datetime.date.fromisoformat(today); out = (d + datetime.timedelta(days=3)).isoformat(); refs = []
            for n, who in (("101", "Ada Obi"), ("102", "Musa Bala"), ("103", "Chioma Eze")):
                room = api("POST", "/rooms", {"number": n, "room_type_id": rt["id"], "active": True})["id"]
                refs.append(api("POST", "/bookings", {"room_id": room, "check_in": today, "check_out": out, "guest": {"name": who, "phone": "08030000000"}})["ref"])
            for ref, kobo, slip in ((refs[0], 2500000, "NIP00012345"), (refs[1], 4000000, ""), (refs[1], 1000000, ""), (refs[2], 1000000, "")):
                api("POST", f"/bookings/{ref}/folio", {"kind": "payment", "method": "transfer", "amount_kobo": kobo, "reference": slip})
            day = d.strftime("%d/%m/%Y")
            text = ("GRAND VIEW HOTEL LTD\nTrans Date,Reference,Narration,Debit,Credit,Balance\n"
                    f'{day},NIP00012345,NIP FROM ADA OBI,,"25,000.00","25,000.00"\n{day},FT2,TRF {refs[1]} MUSA,,"40,000.00","65,000.00"\n'
                    f'{day},FT3,TRANSFER,,"10,000.00","75,000.00"\n{day},FT4,SMS AND ACCOUNT FEES,450.50,,"74,549.50"\n')
            good, wrong = os.path.join(tmp, "Bank.csv"), os.path.join(tmp, "Wrong.csv")
            open(good, "w").write(text); open(wrong, "w").write("Date,Amount\n12/31/2026,500\n")
            with sync_playwright() as p:
                kw = {"args": ["--no-proxy-server"]}; c = shutil.which("google-chrome") or shutil.which("chromium")
                if c: kw["executable_path"] = c
                br = p.chromium.launch(**kw); pg = br.new_context(viewport={"width": w, "height": h}).new_page(); errs = []
                pg.on("pageerror", lambda e: errs.append(str(e)))
                pg.on("console", lambda m: errs.append(m.text) if m.type == "error" and "Failed to load" not in m.text else None)
                shot = lambda n: a.shots and (os.makedirs(a.shots, exist_ok=True), pg.screenshot(path=f"{a.shots}/bank-{n}-{w}.png", full_page=True))
                fits = lambda what: check(what + " fits the screen", not pg.evaluate("document.documentElement.scrollWidth > innerWidth"))
                body = lambda: pg.locator("body").inner_text()
                press = lambda t: (pg.locator(f"button:has-text('{t}'):visible").first.click(), pg.wait_for_timeout(700))
                pg.goto(base + "/"); pg.fill("input[autocomplete=username]", "admin"); pg.fill("input[type=password]", USERS["admin"]); pg.click("form button"); pg.wait_for_timeout(1000)
                pg.wait_for_selector("#staff-menu", state="attached"); pg.goto(base + "/#/accounts"); pg.wait_for_selector(".ac-eq")
                tab = lambda: pg.locator(".ac-tabs button", has_text="Bank").click()
                tab(); pg.wait_for_timeout(800); shot("empty")
                check("it says how to begin", "None yet" in body()); press("Check a statement")
                f = pg.locator("input[type=file]:visible")
                f.set_input_files(wrong); pg.wait_for_timeout(700)
                check("a month written first is refused, with the row", "Row 2" in body() and "day first" in body()); shot("wrong")
                check("it can't go on", pg.locator("button:has-text('Start matching')").is_disabled())
                f.set_input_files(good); pg.wait_for_timeout(700); fits("the file"); shot("file")
                bal = pg.locator("input[inputmode=decimal]:visible")
                check("the balances come from the file", [bal.nth(i).input_value() for i in range(2)] == ["0.00", "74549.50"], [bal.nth(i).input_value() for i in range(2)])
                pg.locator("input[type=date]:visible").nth(1).fill(today); press("Start matching")
                check("two lines have the same reference", "Match 2 lines with the same reference" in body(), body()[-900:]); fits("the statement"); shot("start")
                check("two that fit are left to a person", "More than one could be this" in body())
                press("Match 2 lines"); press("Choose from the books")
                boxes = pg.locator(".bk-could input"); check("both ₦10,000 payments are listed", boxes.count() >= 2, boxes.count())
                boxes.first.check(); pg.wait_for_timeout(300); check("it says when the amounts agree", "The same as the line" in body()); shot("choose")
                pg.locator(".bk-pick button.btn").click(); pg.wait_for_timeout(700)
                check("one line to go", "1 line to go" in body())
                press("Not in the books"); shot("write")
                sel = pg.locator("select:visible"); check("the journal is begun", "Money the bank took" in body(), body()[-600:])
                pg.evaluate("Alpine.$data(document.body).jv.lines[0].key = 'exp:bank charges'"); pg.locator("input:visible[maxlength='200']").first.fill("Bank fees"); pg.wait_for_timeout(300)
                n0 = len(api("GET", "/accounts/written")["items"])
                j = api("POST", "/accounts/written", {"date": today, "kind": "transfer", "memo": "Bank fees", "send": True, "lines": [{"key": "exp:bank charges", "kobo": 45050}, {"key": "transfer", "kobo": -45050}]})
                api("POST", f"/accounts/written/{j['id']}/post", {})
                check("matching wrote nothing by itself", n0 == 0, n0)
                pg.goto(base + "/#/home"); pg.wait_for_timeout(500); pg.goto(base + "/#/accounts"); pg.wait_for_timeout(1200)
                tab(); pg.wait_for_timeout(900)
                if "All statements" not in body(): pg.locator(".bk-row").first.click(); pg.wait_for_timeout(700)
                press("Yes, match"); check("it can be finished", "Finish: they agree" in body(), body()[-900:]); shot("ready")
                press("Finish: they agree"); check("it is agreed, with what is on its way", "Agreed" in body() and "In the books, not at the bank" in body()); shot("agreed"); fits("the agreed statement")
                press("Undo this statement"); pg.locator("input[maxlength='200']:visible").fill("wrong month"); press("Undo it")
                check("undone, with the reason", "Undone: wrong month" in body(), body()[-600:])
                check("no errors", not errs, errs); br.close()
        finally:
            proc.terminate(); proc.wait(); shutil.rmtree(tmp, ignore_errors=True)
    print(f"\n{len(bad)} wrong"); sys.exit(1 if bad else 0)


main()
