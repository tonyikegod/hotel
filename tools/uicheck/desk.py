#!/usr/bin/env python3
"""desk: the one box, the rooms that act and the "Next" card (T186), pressed
as staff press them, and then checked in the hotel's own records (dev only).

  go build -o hms ./cmd/hms
  python3 tools/uicheck/desk.py --hms ./hms [--shots DIR]

It starts its own demo hotel in a temporary folder. Never a real one.
"""
import argparse, os, shutil, subprocess, sys, tempfile, time, json, urllib.request
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from uicheck import USERS, free_port, seed

bad = []


def check(what, ok, got=""):
    print(("  ok    " if ok else "  WRONG ") + what + ("" if ok else f": {got}"))
    if not ok: bad.append(what)


def main():
    ap = argparse.ArgumentParser(); ap.add_argument("--hms", default="./hms"); ap.add_argument("--shots", default="")
    a = ap.parse_args()
    from playwright.sync_api import sync_playwright
    tmp, port = tempfile.mkdtemp(prefix="desk-"), free_port(); base = f"http://127.0.0.1:{port}"
    proc = subprocess.Popen([a.hms, "edge", "-data", tmp, "-listen", f"127.0.0.1:{port}", "-admin-password", USERS["admin"]], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    net = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    for _ in range(100):
        try: net.open(base + "/", timeout=1); break
        except Exception: time.sleep(0.1)
    seed(base)

    def api(tok, p):
        return json.loads(net.open(urllib.request.Request(base + "/api/v1" + p, headers={"Authorization": "Bearer " + tok})).read())
    r = urllib.request.Request(base + "/api/v1/auth/login", data=json.dumps({"username": "admin", "password": USERS["admin"]}).encode(), headers={"Content-Type": "application/json"})
    tok = json.loads(net.open(r).read())["token"]
    room = lambda n: next(x for x in api(tok, "/board") if x["number"] == n)

    def shot(pg, name):
        if a.shots: os.makedirs(a.shots, exist_ok=True); pg.screenshot(path=f"{a.shots}/{name}.png")
    try:
        with sync_playwright() as p:
            kw = {"args": ["--no-proxy-server"]}; c = shutil.which("google-chrome") or shutil.which("chromium")
            if c: kw["executable_path"] = c
            br = p.chromium.launch(**kw)

            def sign_in(user, w=1280, h=900):
                pg = br.new_context(viewport={"width": w, "height": h}).new_page(); pg.errs = []
                pg.on("pageerror", lambda e: pg.errs.append(str(e)))
                pg.on("console", lambda m: pg.errs.append(m.text) if m.type == "error" else None)
                pg.goto(base + "/"); pg.fill("input[autocomplete=username]", user); pg.fill("input[type=password]", USERS[user]); pg.click("form button"); pg.wait_for_timeout(1200)
                return pg
            hits = lambda pg: [x.strip().replace("\n", " ") for x in pg.locator("#find-hits .hit").all_inner_texts()]

            pg = sign_in("amaka")
            check("Next offers a job with its button", pg.locator(".nextup .btn").last.is_visible()); shot(pg, "home")
            text = pg.locator(".nextup b").inner_text(); pg.click(".nextup >> text=Skip"); pg.wait_for_timeout(200)
            check("Skip shows another", pg.locator(".nextup b").inner_text() != text)
            pg.keyboard.press("/"); pg.wait_for_timeout(700)
            check("/ opens the box with this person's jobs", any("Check in" in h for h in hits(pg)), hits(pg)); shot(pg, "box")
            pg.keyboard.type("out"); pg.wait_for_timeout(300)
            check("out lists the guests who can leave", len(hits(pg)) >= 3 and all("Check out" in h for h in hits(pg)), hits(pg))
            pg.keyboard.type(" ada"); pg.wait_for_timeout(300)
            check("out ada is one guest", len(hits(pg)) == 1 and "101" in hits(pg)[0], hits(pg))
            pg.keyboard.press("Enter"); pg.wait_for_timeout(700)
            owes = pg.get_by_text("still owes").count()
            check("a guest who owes is not checked out", owes == 1 and room("101")["current"] is not None, owes); shot(pg, "owes")
            pg.click("text=Cancel"); pg.wait_for_timeout(200)

            pg.keyboard.press("Control+k"); pg.keyboard.type("in 104"); pg.wait_for_timeout(900)
            check("in 104 is the arriving guest", hits(pg)[:1] and "Check in · room 104" in hits(pg)[0], hits(pg)); shot(pg, "in104")
            pg.keyboard.press("Enter"); pg.wait_for_timeout(1000)
            if room("104")["state"] == "arriving": shot(pg, "after-in104")
            check("checked in, or asked for the registration card", room("104")["current"] is not None or pg.locator(".overlay").first.is_visible(), pg.url)
            pg.goto(base + "/#/rooms"); pg.reload(); pg.wait_for_timeout(1300)
            check("rooms are grouped by floor", pg.locator(".floor:visible").all_inner_texts() == ["Floor 1", "Floor 2"], pg.locator(".floor:visible").all_inner_texts())
            check("a room shows what its guest owes", pg.locator(".tile .owes:visible").count() >= 1); shot(pg, "rooms")
            pg.click(".tile:has(.n:text-is('105'))"); pg.wait_for_timeout(500)
            check("an empty ready room can be booked", pg.locator(".acts .btn").first.inner_text().strip() == "Book this room"); shot(pg, "room105")
            pg.click(".acts .btn >> nth=0"); pg.wait_for_timeout(1200)
            check("the booking starts with that room", "Book room 105" in pg.locator("body").inner_text(), pg.url)
            check("no errors on the way", not pg.errs, pg.errs)

            hk = sign_in("bisi", 390, 844)
            hk.goto(base + "/#/rooms"); hk.wait_for_timeout(1000)
            check("a cleaner sees no money", hk.locator(".owes:visible").count() == 0 and "₦" not in hk.locator("body").inner_text())
            hk.click(".tile:has(.n:text-is('108'))"); hk.wait_for_timeout(500)
            acts = [x.strip() for x in hk.locator(".acts .btn").all_inner_texts()]
            check("a cleaner may only mark the room", acts == ["Mark as clean"], acts); shot(hk, "cleaner")
            hk.click(".acts .btn"); hk.wait_for_timeout(700)
            check("and it is clean", room("108")["hk_status"] == "clean", room("108")["hk_status"])
            check("no errors for the cleaner", not hk.errs, hk.errs)

            m = sign_in("amaka", 390, 844); shot(m, "home-phone")
            m.click("button[aria-label=Search]"); m.wait_for_timeout(300); m.fill("#find-q", "pay"); m.wait_for_timeout(900)
            check("pay on a phone lists guests to pay", any("Take" in h for h in hits(m)), hits(m)); shot(m, "pay-phone")
            check("nothing wider than the phone", not m.evaluate("document.documentElement.scrollWidth > innerWidth"))
            m.fill("#find-q", "repairs"); m.wait_for_timeout(500)
            check("a screen can be opened by its name", any(h.startswith("Repairs") for h in hits(m)), hits(m))
            br.close()
    finally:
        proc.terminate(); proc.wait(); shutil.rmtree(tmp, ignore_errors=True)
    print(f"\n{len(bad)} wrong"); sys.exit(1 if bad else 0)


main()
