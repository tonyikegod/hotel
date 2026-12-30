#!/usr/bin/env python3
"""room_move: a guest moves to another room from a later day (T176), pressed
as the desk presses it and checked in the records (dev only).

  python3 tools/uicheck/room_move.py --hms ./hms [--shots DIR]

It starts its own demo hotel in a temporary folder. Never a real one.
"""
import argparse, datetime, json, os, shutil, sqlite3, subprocess, sys, tempfile, time, urllib.request
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from uicheck import USERS, free_port

bad = []


def check(what, ok, got=""):
    print(("  ok    " if ok else "  WRONG ") + what + ("" if ok else f": {got}"))
    if not ok: bad.append(what)


def main():
    ap = argparse.ArgumentParser(); ap.add_argument("--hms", default="./hms"); ap.add_argument("--shots", default=""); a = ap.parse_args()
    from playwright.sync_api import sync_playwright
    tmp, port = tempfile.mkdtemp(prefix="move-"), free_port(); base = f"http://127.0.0.1:{port}"
    proc = subprocess.Popen([a.hms, "edge", "-data", tmp, "-listen", f"127.0.0.1:{port}", "-admin-password", USERS["admin"]], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    net = urllib.request.build_opener(urllib.request.ProxyHandler({})); tok = [""]

    def api(m, p, body=None):
        r = urllib.request.Request(base + "/api/v1" + p, method=m, data=None if body is None else json.dumps(body).encode(), headers={"Content-Type": "application/json", "Authorization": "Bearer " + tok[0]})
        return json.loads(net.open(r, timeout=10).read() or b"null")
    try:
        for _ in range(100):
            try: tok[0] = api("POST", "/auth/login", {"username": "admin", "password": USERS["admin"]})["token"]; break
            except Exception: time.sleep(0.1)
        rt = api("POST", "/room-types", {"name": "Standard", "rate_kobo": 2500000}); de = api("POST", "/room-types", {"name": "Deluxe", "rate_kobo": 4000000})
        ids = {n: api("POST", "/rooms", {"number": n, "room_type_id": t["id"], "active": True})["id"] for n, t in (("101", rt), ("102", rt), ("205", de))}
        today = datetime.date.fromisoformat(api("GET", "/today")["date"]); d = lambda n: (today + datetime.timedelta(days=n)).isoformat()
        ref = api("POST", "/bookings", {"room_id": ids["101"], "check_in": d(0), "check_out": d(5), "guest": {"name": "Ada Obi", "phone": "08030000000"}, "check_in_now": True})["ref"]
        api("POST", "/bookings", {"room_id": ids["205"], "check_in": d(0), "check_out": d(2), "guest": {"name": "Musa Bala", "phone": "08030000001"}})
        with sync_playwright() as p:
            kw = {"args": ["--no-proxy-server"]}; c = shutil.which("google-chrome") or shutil.which("chromium")
            if c: kw["executable_path"] = c
            br = p.chromium.launch(**kw)
            for w, h in ((1280, 900), (390, 844)):
                pg = br.new_context(viewport={"width": w, "height": h}).new_page(); errs = []
                pg.on("pageerror", lambda e: errs.append(str(e)))
                pg.on("console", lambda m: errs.append(m.text) if m.type == "error" and "Failed to load" not in m.text else None)
                shot = lambda n: a.shots and (os.makedirs(a.shots, exist_ok=True), pg.screenshot(path=f"{a.shots}/{n}-{w}.png"))
                pg.goto(base + "/"); pg.fill("input[autocomplete=username]", "admin"); pg.fill("input[type=password]", USERS["admin"]); pg.click("form button"); pg.wait_for_timeout(1000)
                pg.goto(base + "/#/booking/" + ref); pg.wait_for_timeout(1000)
                if pg.locator("button:has-text('Change dates or room'):visible").count() == 0: pg.locator("button:has-text('More'):visible").first.click(); pg.wait_for_timeout(200)
                pg.locator("button:has-text('Change dates or room'):visible").first.click(); pg.wait_for_timeout(800)
                form = pg.locator(".overlay:visible"); sel = form.locator("select").first
                check("205 is not offered while Musa has it", "205" not in sel.inner_text(), sel.inner_text())
                form.locator("input[type=date]").nth(2).fill(d(3)); pg.wait_for_timeout(700)
                check("205 is offered from the day it is free", "205" in sel.inner_text(), sel.inner_text())
                sel.select_option(str(ids["205"])); pg.wait_for_timeout(500)
                form.locator("input[value=list]").check(); pg.wait_for_timeout(700)
                check("3 nights at 25,000 and 2 at 40,000", "₦155,000" in form.inner_text(), form.inner_text()[-300:]); shot("form")
                form.locator("input[value=keep]").check(); pg.wait_for_timeout(700); form.locator("button:has-text('Save')").click(); pg.wait_for_timeout(1000)
                f = api("GET", "/bookings/" + ref)
                check("two rooms, one bill, the same price", [r["room"] for r in f.get("rooms", [])] == ["101", "205"] and f["booking"]["total_kobo"] == 12500000 and f["booking"]["room_number"] == "101", f.get("rooms"))
                check("the booking says so", pg.get_by_text("Moves to room 205 on").first.is_visible()); shot("planned")
                check("nothing wider than the screen", not pg.evaluate("document.documentElement.scrollWidth > innerWidth"))
                pg.goto(base + "/#/calendar"); pg.wait_for_timeout(900); shot("calendar")
                check("the calendar shows Ada in both rooms", pg.locator(".cal-bar:has-text('Ada')").count() == 2, pg.locator(".cal-bar:has-text('Ada')").count())
                pg.goto(base + "/#/booking/" + ref); pg.wait_for_timeout(900)
                pg.click("button:has-text('Stay in room 101')"); pg.wait_for_timeout(300); pg.locator("button:has-text('Drop the move'):visible").click(); pg.wait_for_timeout(900)
                check("the plan can be dropped", "rooms" not in api("GET", "/bookings/" + ref))
                check("no errors", not errs, errs)
            # Three days go by: the records are set back instead of the clock.
            api("POST", f"/bookings/{ref}/change", {"room_id": ids["205"], "from": d(3), "pricing": "keep"})
            db = sqlite3.connect(os.path.join(tmp, "hotel.db"), timeout=10)
            db.execute("UPDATE bookings SET check_in=date(check_in,'-3 days'),check_out=date(check_out,'-3 days')")
            db.execute("UPDATE booking_rooms SET from_date=date(from_date,'-3 days'),to_date=date(to_date,'-3 days')"); db.commit(); db.close()
            pg = br.new_context(viewport={"width": 1280, "height": 900}).new_page()
            pg.goto(base + "/"); pg.fill("input[autocomplete=username]", "admin"); pg.fill("input[type=password]", USERS["admin"]); pg.click("form button"); pg.wait_for_timeout(1300)
            check("Home says who moves today", "Ada Obi moves to room 205 today" in pg.locator("body").inner_text())
            if a.shots: pg.screenshot(path=f"{a.shots}/due.png")
            pg.goto(base + "/#/booking/" + ref); pg.wait_for_timeout(900)
            pg.click("button:has-text('Move to room 205 now')"); pg.wait_for_timeout(300); pg.locator(".overlay button:has-text('Move to room 205'):visible").click(); pg.wait_for_timeout(1000)
            f = api("GET", "/bookings/" + ref); rooms = {r["number"]: r for r in api("GET", "/board")}
            check("moved: in 205, same price", f["booking"]["room_number"] == "205" and f["booking"]["total_kobo"] == 12500000, f["booking"])
            pg.evaluate("window.print = () => {}"); inv = api("POST", f"/bookings/{ref}/invoices", {"bill_to": ""})
            pg.goto(base + "/#/calendar"); pg.wait_for_timeout(500); pg.goto(base + "/#/booking/" + ref); pg.wait_for_timeout(1200)
            pg.evaluate("window.print = () => {}"); pg.emulate_media(media="print"); pg.wait_for_timeout(200)
            check("the printed bill has both rooms", "Rooms 101 and 205" in pg.locator("body").inner_text() and "then room 205" in pg.locator("body").inner_text())
            if a.shots: pg.screenshot(path=f"{a.shots}/bill-print.png", full_page=True)
            pg.evaluate("i => Alpine.$data(document.body).printInvoice(i)", inv); pg.wait_for_timeout(700)
            t = pg.locator(".invoice").inner_text()
            check("the invoice has both rooms and their nights", "Rooms 101 and 205, 5 nights" in t and "then room 205" in t, t[:400])
            if a.shots: pg.screenshot(path=f"{a.shots}/invoice.png")
            check("101 is to be cleaned", rooms["101"]["hk_status"] == "dirty" and rooms["101"].get("current") is None, rooms["101"])
            br.close()
    finally:
        proc.terminate(); proc.wait(); shutil.rmtree(tmp, ignore_errors=True)
    print(f"\n{len(bad)} wrong"); sys.exit(1 if bad else 0)


main()
