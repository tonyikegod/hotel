#!/usr/bin/env python3
"""hotel_computer: the owner's side of the Windows setup, in a browser (T240).

  python3 tools/uicheck/hotel_computer.py --hms ./hms [--shots DIR] [--help-pictures DIR]

It starts the platform with a release of its own (a key made for this run and
an invented setup file) and looks at Settings, Rooms and the help guide as an
owner on Windows and on a phone, before and after there is a release.
Needs Python 3, Playwright, Chromium, openssl and Go. Nothing leaves the machine.
"""
import argparse, base64, functools, hashlib, http.server, os, pathlib, shutil, sqlite3, subprocess, sys, tempfile, threading, time, urllib.request
from playwright.sync_api import sync_playwright
from uicheck import free_port

ROOT = pathlib.Path(__file__).resolve().parents[2]
ap = argparse.ArgumentParser(); ap.add_argument("--hms", required=True); ap.add_argument("--shots"); ap.add_argument("--help-pictures"); a = ap.parse_args()
tmp = pathlib.Path(tempfile.mkdtemp()); rel = tmp / "rel" / "dist"; rel.mkdir(parents=True)
if a.shots: pathlib.Path(a.shots).mkdir(parents=True, exist_ok=True)
sh = lambda *c, **k: subprocess.run(c, check=True, capture_output=True, **k).stdout
sh("openssl", "genpkey", "-algorithm", "ed25519", "-outform", "DER", "-out", tmp / "k.der")
seed = base64.b64encode((tmp / "k.der").read_bytes()[-32:]).decode()
pub = base64.b64encode(sh("openssl", "pkey", "-inform", "DER", "-in", tmp / "k.der", "-pubout", "-outform", "DER")[-32:]).decode()
for f in ("hms.exe", "hms-linux-amd64", "hms-linux-arm64"): (rel / f).write_bytes(b"x")
(rel / "GHMS-Setup.exe").write_bytes(os.urandom(1 << 20) * 18)
sh("go", "build", "-o", tmp / "sign", "./cmd/sign-release", cwd=ROOT)
sh(tmp / "sign", cwd=rel.parent, env={**os.environ, "HMS_RELEASE_SEED": seed, "HMS_RELEASE_PUBLIC": pub, "HMS_BUILD": "12"})
def quiet(self, f, to):
    try: shutil.copyfileobj(f, to)
    except OSError: pass  # the platform reads only the start first


src = http.server.ThreadingHTTPServer(("127.0.0.1", 0), functools.partial(type("Q", (http.server.SimpleHTTPRequestHandler,), {"log_message": lambda *x: None, "copyfile": quiet}), directory=str(rel)))
threading.Thread(target=src.serve_forever, daemon=True).start()
port = free_port(); U = f"http://127.0.0.1:{port}"; wrong = 0


def start(source):
    p = subprocess.Popen([a.hms, "cloud", "-data", str(tmp / "cloud"), "-listen", f"127.0.0.1:{port}", "-public-url", U, "-backup-dir", "off"], stdout=open(tmp / "log", "a"), stderr=subprocess.STDOUT,
                         env={**{k: v for k, v in os.environ.items() if not k.startswith("HMS_")}, "HMS_SECRET": "s" * 40, **({"HMS_RELEASE_SOURCE": source, "HMS_RELEASE_PUBLIC": pub} if source else {})})
    for _ in range(100):
        try: urllib.request.build_opener(urllib.request.ProxyHandler({})).open(U + "/healthz", timeout=1); return p
        except Exception: time.sleep(.1)
    sys.exit((tmp / "log").read_text())


def check(what, ok, more=""):
    global wrong
    wrong += not ok; print(("  ok    " if ok else "  WRONG ") + what, more if not ok else "")


def hotel(slug, mode):
    salt = os.urandom(16); b64 = lambda x: base64.urlsafe_b64encode(x).decode().rstrip("=")
    h = f"pbkdf2-sha256$1000${b64(salt)}${b64(hashlib.pbkdf2_hmac('sha256', b'owner-password', salt, 1000))}"
    c = sqlite3.connect(tmp / "cloud" / "control.db"); q = c.execute("INSERT INTO tenants (slug,name,phone,city,mode,created_at) VALUES (?,?,?,?,?,?)", (slug, slug.title() + " Hotel", "+2348030000000", "Lagos", mode, "2027-01-01T00:00:00Z"))
    c.execute("INSERT INTO owners (tenant_id,email,pass_hash,created_at) VALUES (?,?,?,?)", (q.lastrowid, slug + "@example.com", h, "2027-01-01T00:00:00Z")); c.execute("INSERT OR IGNORE INTO listings (tenant_id) VALUES (?)", (q.lastrowid,)); c.commit(); c.close()


WIN = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"
PHONE = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Mobile Safari/537.36"
srv = start("")
hotel("palm", "edge"); hotel("cloudy", "cloud")
try:
    with sync_playwright() as p:
        b = p.chromium.launch()
        def page(width, agent, who="palm", scale=1):
            pg = b.new_context(viewport={"width": width, "height": 900}, user_agent=agent, device_scale_factor=scale, permissions=["clipboard-read", "clipboard-write"]).new_page()
            pg.errs = []; pg.on("pageerror", lambda e: pg.errs.append(str(e))); pg.on("response", lambda r: r.status >= 400 and pg.errs.append(f"{r.status} {r.url}")); pg.on("console", lambda m: pg.errs.append(m.text) if m.type == "error" else None)
            pg.goto(U + "/owner/"); pg.fill("input[autocomplete=username]", who + "@example.com"); pg.fill("input[type=password]", "owner-password"); pg.keyboard.press("Enter"); pg.wait_for_timeout(1500); return pg
        def go(pg, tab): pg.evaluate(f"Alpine.$data(document.querySelector('[x-data]')).show('{tab}')"); pg.wait_for_timeout(900)
        def seen(pg, t): return pg.get_by_text(t).locator("visible=true").count() > 0
        def fits(pg, what): check(what + " fits", pg.evaluate("document.documentElement.scrollWidth<=innerWidth"))
        def shot(pg, name):
            if a.shots: pg.screenshot(path=f"{a.shots}/{name}.png", full_page=True)

        print("== before there is a release")
        for w in (1280, 360):
            pg = page(w, WIN if w > 999 else PHONE); go(pg, "settings")
            check(f"{w}: it says so, with someone to ask", seen(pg, "The Windows setup is not ready yet. Contact us and we will help you."))
            check(f"{w}: no dead button", pg.get_by_role("link", name="Download for Windows").count() == 0 and not seen(pg, "Send the link")); fits(pg, f"{w}: Settings"); shot(pg, f"none-{w}"); check(f"{w}: no errors", not pg.errs, pg.errs)
        srv.kill(); srv.wait(); srv = start(f"http://127.0.0.1:{src.server_port}")
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        for _ in range(60):
            try: r = opener.open(U + "/download/windows"); break
            except urllib.error.HTTPError: time.sleep(.2)
        check("the file arrives whole", r.read() == (rel / "GHMS-Setup.exe").read_bytes())

        print("== with a release")
        for w, agent in ((1280, WIN), (360, PHONE)):
            pg = page(w, agent); go(pg, "rooms")
            check(f"{w}: Rooms explains itself", seen(pg, "Connect the hotel’s computer first") and not seen(pg, "Room electricity")); fits(pg, f"{w}: Rooms"); shot(pg, f"rooms-{w}")
            pg.get_by_role("button", name="Set up the hotel computer").click(); pg.wait_for_timeout(900)
            check(f"{w}: and leads to the steps", seen(pg, "Download the setup file") and seen(pg, "Version 12, 19 MB"))
            if w > 999: check("on Windows: the button", seen(pg, "Download for Windows") and pg.get_by_role("link", name="Download for Windows").get_attribute("href") == U + "/download/windows")
            else:
                check("on a phone: the link to send", seen(pg, "This file is for a Windows computer") and not pg.get_by_role("link", name="Download for Windows").is_visible())
                pg.evaluate("delete Navigator.prototype.share"); pg.get_by_role("button", name="Send the link").click(); pg.wait_for_timeout(300)
                check("the link is copied", pg.evaluate("navigator.clipboard.readText()") == U + "/download/windows")
            pg.get_by_role("button", name="Get a connection code").click(); pg.wait_for_timeout(500)
            check(f"{w}: a code", pg.locator(".pc-code").inner_text().count("-") == 1); fits(pg, f"{w}: Settings"); shot(pg, f"steps-{w}"); check(f"{w}: no errors", not pg.errs, pg.errs)
        for w in (1280, 360):
            pg = page(w, WIN, "cloudy"); go(pg, "settings"); s1 = seen(pg, "Set up the hotel computer"); go(pg, "rooms")
            check(f"{w}: a cloud-only hotel sees none of it", not s1 and not seen(pg, "Connect the hotel’s computer first")); check(f"{w}: no errors", not pg.errs, pg.errs)
            g = b.new_context(viewport={"width": w, "height": 900}).new_page(); g.errs = []; g.on("console", lambda m: g.errs.append(m.text) if m.type == "error" else None); g.goto(U + "/help/hotel-computer"); g.wait_for_timeout(500)
            check(f"{w}: the guide opens", g.locator(".hb-steps>li").count() >= 5 and not g.errs, g.errs); fits(g, f"{w}: the guide"); shot(g, f"guide-{w}")
        if a.help_pictures:
            from PIL import Image
            pg = page(780, WIN, scale=1); pg.set_viewport_size({"width": 780, "height": 1500}); go(pg, "settings"); pg.evaluate("document.getElementById('pc-setup').open=true"); pg.wait_for_timeout(300)
            ring = "e=>{const b=e.getBoundingClientRect(),d=document.createElement('div');d.id='ring';d.style.cssText=`position:fixed;z-index:9999;left:${b.x-8}px;top:${b.y-8}px;width:${b.width+16}px;height:${b.height+16}px;border:4px solid #f59e0b;border-radius:16px;box-shadow:0 0 0 3px #fff`;document.body.append(d)}"
            top = lambda: max(0, pg.locator("#pc-setup").bounding_box()["y"] - 20)
            for name, loc in (("pc-get", pg.get_by_role("link", name="Download for Windows")), ("pc-code", None)):
                if loc is None: pg.get_by_role("button", name="Get a connection code").click(); pg.wait_for_timeout(400); pg.evaluate("document.querySelector('.pc-code').textContent='ABCD-EFGH'"); loc = pg.locator(".pc-code")
                loc.evaluate(ring); y = top() + (0 if name == "pc-get" else 150)
                pg.screenshot(path=str(tmp / "s.png"), clip={"x": 0, "y": y, "width": 780, "height": 620}); pg.evaluate("document.getElementById('ring').remove()")
                Image.open(tmp / "s.png").convert("RGB").save(f"{a.help_pictures}/{name}.webp", quality=82, method=6)
        b.close()
finally:
    srv.kill(); src.shutdown(); shutil.rmtree(tmp, ignore_errors=True)
print(f"\n{wrong} wrong"); sys.exit(bool(wrong))
