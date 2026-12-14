#!/usr/bin/env python3
"""speedcheck: how fast allhotel.ng feels on a cheap phone (T61, dev only).

It starts its own servers (a demo hotel PC, a VPS with a paired hotel, and
optionally the BIG test hotel), slows Chrome down like a cheap phone (CPU 4x
slower) on hotel Wi-Fi (10 Mbps, 20 ms) or slow mobile data (1.6 Mbps,
150 ms), and measures, five times each, reporting the middle value:

  1. staff app, first open: until the Home tiles show AND a tap on one works
  2. staff app, opened again (files already on the phone)
  3. switching screens: Home -> Today -> Rooms -> a booking -> back
  4. data sent to open the app, first and second visit (KB, counted by a
     small relay between the browser and the server, so the service worker's
     own downloads count too)
  5. busy screens in the BIG hotel: time on the hotel PC (the API call) and
     until the screen shows on the slow phone
  6. public hotel page on slow mobile data: until name, price and Book show
  7. owner dashboard, first open on slow mobile data
  9. hotel PC start-up time and memory after the busy screens (with --big)

Number 8 (the VPS with 200 hotels) is cmd/hmsload; see docs/load-test.md.

  go build -o hms ./cmd/hms                         # add -tags devsqlite where needed
  go run ./tools/bighotel -out /dev/shm/big/hotel.db    # once, a few minutes
  python3 tools/speedcheck/speedcheck.py --hms ./hms --big /dev/shm/big --save after.json --compare before.json

Never point it at a real hotel: it creates staff, bookings and a hotel sign-up.
"""
import argparse, asyncio, json, os, pathlib, re, shutil, statistics, subprocess, sys, tempfile, threading, time, urllib.parse, urllib.request

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent / "uicheck"))
import uicheck as U  # the demo hotel seeder and free_port

WIFI = {"offline": False, "latency": 20, "downloadThroughput": 10e6 / 8, "uploadThroughput": 10e6 / 8}
G3 = {"offline": False, "latency": 150, "downloadThroughput": 1.6e6 / 8, "uploadThroughput": 0.75e6 / 8}
OP = urllib.request.build_opener(urllib.request.ProxyHandler({}))


# ---- a relay that counts what the server sends ----
class Relay:
    """Listens on a local port and passes everything to the server, counting
    the bytes the server sends back. Adds well under a millisecond."""
    def __init__(self, target_port):
        self.target, self.sent, self.port = target_port, 0, U.free_port()
        self.loop = asyncio.new_event_loop()
        threading.Thread(target=self.loop.run_forever, daemon=True).start()
        asyncio.run_coroutine_threadsafe(self._start(), self.loop).result()

    async def _start(self):
        await asyncio.start_server(self._client, "127.0.0.1", self.port)

    async def _client(self, cr, cw):
        try:
            sr, sw = await asyncio.open_connection("127.0.0.1", self.target)
        except OSError:
            cw.close(); return
        async def pipe(r, w, count):
            try:
                while (b := await r.read(65536)):
                    if count: self.sent += len(b)
                    w.write(b); await w.drain()
            except (ConnectionError, asyncio.CancelledError):
                pass
            finally:
                try: w.close()
                except Exception: pass
        await asyncio.gather(pipe(cr, sw, False), pipe(sr, cw, True))

    def take(self):
        n, self.sent = self.sent, 0
        return n

    @property
    def url(self): return f"http://127.0.0.1:{self.port}"


def wait_up(url, secs=30):
    t = time.time()
    while time.time() - t < secs:
        try: OP.open(url + "/", timeout=1); return time.time() - t
        except Exception: time.sleep(0.02)
    raise RuntimeError("server did not start: " + url)


def api(base, path, token=None, body=None):
    req = urllib.request.Request(base + "/api/v1" + path, data=json.dumps(body).encode() if body is not None else None,
                                 headers={"Content-Type": "application/json", **({"Authorization": "Bearer " + token} if token else {})})
    return json.loads(OP.open(req).read())


def login(base, user, pw): return api(base, "/auth/login", body={"username": user, "password": pw})["token"]


def rss_mb(pid, field="VmRSS"):
    """Memory of a process in MB. VmRSS counts everything, including database
    pages the system has mapped in and can drop at any time; RssAnon is the
    program's own memory."""
    for line in open(f"/proc/{pid}/status"):
        if line.startswith(field + ":"): return round(int(line.split()[1]) / 1024, 1)


# Runs in every page: counts the app's API calls that are still waiting, and
# records which ones it made, so a screen counts as shown only when its data is in.
WATCH = """(() => {
  window.__busy = 0; window.__calls = [];
  const f = window.fetch;
  window.fetch = function (u, o) { window.__busy++; window.__calls.push(String(u));
    return f.apply(this, arguments).finally(() => setTimeout(() => window.__busy--, 0)); };
})();"""
SETTLED = "() => window.__busy === 0 && document.body && document.body._x_dataStack && !document.body._x_dataStack[0].busy"


def phone(ctx, page, net):
    cdp = ctx.new_cdp_session(page)
    cdp.send("Network.enable"); cdp.send("Network.emulateNetworkConditions", net)
    cdp.send("Emulation.setCPUThrottlingRate", {"rate": 4})
    return cdp


def frames(page):  # two frames after the data is in: the screen has been drawn
    page.evaluate("() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)))")


def open_app(page, url):
    """Open the staff app; return ms until the Home tiles show and a tap on one is handled."""
    page.goto(url + "/", wait_until="commit")
    page.wait_for_selector(".job", state="visible", timeout=60000)
    shown = page.evaluate("performance.now()")
    page.locator(".job").first.click()
    page.wait_for_function("() => location.hash !== '#/home' && location.hash !== ''", timeout=60000)
    page.wait_for_function(SETTLED, timeout=60000); frames(page)
    return round(shown), round(page.evaluate("performance.now()"))


def switch(page, target, expect_view):
    t0 = page.evaluate("performance.now()")
    if target == "back": page.evaluate("history.back()")
    else: page.evaluate(f"location.hash = {json.dumps(target)}")
    page.wait_for_function(f"() => document.body._x_dataStack[0].view === {json.dumps(expect_view)}", timeout=60000)
    page.wait_for_function(SETTLED, timeout=60000); frames(page)
    return round(page.evaluate("performance.now()") - t0)


def quiet(relay, secs=1.0):
    """Wait until the server has sent nothing for a while (the service worker's downloads included)."""
    last, t = -1, time.time()
    while time.time() - t < 30:
        n = relay.sent
        if n == last: return
        last = n; time.sleep(secs)


def med(xs):
    xs = [x for x in xs if x is not None]
    return round(statistics.median(xs), 1) if xs else None


def staff_app(browser, a, out):
    """Numbers 1-4 on the demo hotel."""
    tmp = tempfile.mkdtemp(prefix="speed-")
    port = U.free_port()
    p = subprocess.Popen([a.hms, "edge", "-data", tmp, "-listen", f"127.0.0.1:{port}", "-admin-password", U.USERS["admin"], "-backup-dir", "off"],
                         stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        base = f"http://127.0.0.1:{port}"; wait_up(base); U.seed(base)
        token = login(base, "amaka", U.USERS["amaka"])
        ref = api(base, "/bookings/search?q=Ada", token)[0]["ref"]
        relay = Relay(port)
        r = {k: [] for k in ["first_open", "first_shown", "again_open", "again_shown", "kb_first", "kb_again", "to_today", "to_rooms", "to_booking", "back"]}
        for run in range(a.runs):
            ctx = browser.new_context(viewport={"width": 360, "height": 780}, device_scale_factor=2, is_mobile=True, has_touch=True)
            ctx.add_init_script(f"if (!localStorage.getItem('hms_token:/api/v1')) localStorage.setItem('hms_token:/api/v1', {json.dumps(token)});" + WATCH)
            pg = ctx.new_page(); phone(ctx, pg, WIFI)
            quiet(relay, 0.3); relay.take()
            shown, opened = open_app(pg, relay.url); quiet(relay)
            r["first_shown"].append(shown); r["first_open"].append(opened); r["kb_first"].append(relay.take() / 1024)
            pg.close()
            pg = ctx.new_page(); phone(ctx, pg, WIFI)
            shown, opened = open_app(pg, relay.url); quiet(relay)
            r["again_shown"].append(shown); r["again_open"].append(opened); r["kb_again"].append(relay.take() / 1024)
            pg.evaluate("location.hash = '#/home'"); pg.wait_for_function(SETTLED); frames(pg)
            r["to_today"].append(switch(pg, "#/today", "today"))
            r["to_rooms"].append(switch(pg, "#/rooms", "rooms"))
            r["to_booking"].append(switch(pg, "#/booking/" + ref, "booking"))
            r["back"].append(switch(pg, "back", "rooms"))
            ctx.close()
            print(f"  staff app run {run + 1}: first {r['first_open'][-1]} ms, again {r['again_open'][-1]} ms, {r['kb_first'][-1]:.0f} KB / {r['kb_again'][-1]:.0f} KB", flush=True)
        out.update({k: med(v) for k, v in r.items()})
    finally:
        p.terminate(); p.wait(); shutil.rmtree(tmp, ignore_errors=True)


BUSY = [("rooms", "Rooms board"), ("calendar", "Calendar"), ("bookings", "Bookings search"), ("guests", "Guests"), ("reports", "Reports"),
        ("audit", "Activity log"), ("stock", "Stock"), ("kitchen", "Kitchen"), ("shifts", "Cash shifts")]


def big_hotel(browser, a, out):
    """Numbers 5 and 9 on a copy of the BIG hotel."""
    tmp = tempfile.mkdtemp(prefix="speed-big-", dir="/dev/shm" if os.path.isdir("/dev/shm") else None)
    shutil.copy(os.path.join(a.big, "hotel.db"), tmp)
    port = U.free_port(); base = f"http://127.0.0.1:{port}"
    cmd = [a.hms, "edge", "-data", tmp, "-listen", f"127.0.0.1:{port}", "-backup-dir", "off"]
    # Start once and stop, so a new version's one-off database upgrade is not
    # counted as everyday start-up time; that first start is reported on its own.
    p = subprocess.Popen(cmd, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    out["edge_first_start_ms"] = round(wait_up(base) * 1000); p.terminate(); p.wait()
    p = subprocess.Popen(cmd, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        out["edge_start_ms"] = round(wait_up(base) * 1000)
        out["edge_rss_start_mb"] = rss_mb(p.pid); out["edge_own_start_mb"] = rss_mb(p.pid, "RssAnon")
        token = login(base, "admin", "admin-password")
        relay = Relay(port)
        ctx = browser.new_context(viewport={"width": 360, "height": 780}, device_scale_factor=2, is_mobile=True, has_touch=True)
        ctx.add_init_script(f"if (!localStorage.getItem('hms_token:/api/v1')) localStorage.setItem('hms_token:/api/v1', {json.dumps(token)});" + WATCH)
        pg = ctx.new_page(); phone(ctx, pg, WIFI)
        pg.goto(relay.url + "/", wait_until="commit"); pg.wait_for_function(SETTLED, timeout=120000)
        # The bookings screen searches for a name; the guests screen lists guests.
        pg.evaluate("() => { const d = document.body._x_dataStack[0]; if (d.bf) d.bf.q = 'Ada'; }")
        calls = {}
        for view, name in [v for v in BUSY if not a.screens or v[0] in a.screens.split(",")]:
            phone_ms, server = [], []
            for run in range(a.runs):
                pg.evaluate("location.hash = '#/home'"); pg.wait_for_function(SETTLED, timeout=120000)
                pg.evaluate("window.__calls = []")
                t = pg.evaluate("performance.now()")
                pg.evaluate(f"location.hash = '#/{view}'")
                pg.wait_for_function(f"() => document.body._x_dataStack[0].view === '{view}'", timeout=120000)
                pg.wait_for_function(SETTLED, timeout=120000); frames(pg)
                phone_ms.append(pg.evaluate("performance.now()") - t)
                made = [c for c in pg.evaluate("window.__calls") if "/api/v1/" in c and not re.search(r"/(status|notifications)", c)]
                out[f"busy_{view}_requests"] = len(made)  # what the phone really sent (the app may ask twice)
                calls[view] = list(dict.fromkeys(made))     # what the screen needs, each once
            # time the same API calls straight on the hotel PC, no slow-down
            for run in range(a.runs):
                t = time.perf_counter(); kb = 0
                for c in calls[view]:
                    path = "/api/v1/" + c.split("/api/v1/", 1)[1]
                    kb += len(OP.open(urllib.request.Request(base + path, headers={"Authorization": "Bearer " + token, "Accept-Encoding": "gzip"})).read())
                server.append((time.perf_counter() - t) * 1000)
            out[f"busy_{view}_pc_ms"] = med(server); out[f"busy_{view}_phone_ms"] = med(phone_ms); out[f"busy_{view}_kb"] = round(kb / 1024, 1)
            out[f"busy_{view}_calls"] = [re.sub(r"^.*/api/v1", "", c) for c in calls[view]]
            print(f"  {name}: hotel PC {out[f'busy_{view}_pc_ms']} ms, phone {out[f'busy_{view}_phone_ms']} ms, {out[f'busy_{view}_kb']} KB", flush=True)
        ctx.close()
        out["edge_rss_busy_mb"] = rss_mb(p.pid); out["edge_own_busy_mb"] = rss_mb(p.pid, "RssAnon")
    finally:
        p.terminate(); p.wait(); shutil.rmtree(tmp, ignore_errors=True)


def cloud_pages(browser, a, out):
    """Numbers 6 and 7: a VPS with one signed-up hotel, on slow mobile data."""
    sys.path.insert(0, str(HERE))
    tmp = tempfile.mkdtemp(prefix="speed-cloud-")
    cport = U.free_port(); cloud = f"http://127.0.0.1:{cport}"
    env = dict(os.environ, HMS_SECRET="s" * 64, HMS_DEV_OTP_LOG="1")
    log = open(os.path.join(tmp, "cloud.log"), "w+")
    p = subprocess.Popen([a.hms, "cloud", "-data", tmp + "/cloud", "-listen", f"127.0.0.1:{cport}", "-public-url", cloud, "-backup-dir", "off"],
                         env=env, stdout=log, stderr=subprocess.STDOUT)
    edge = None
    try:
        wait_up(cloud)
        slug, pair = signup(cloud, log)
        eport = U.free_port(); eb = f"http://127.0.0.1:{eport}"
        edge = subprocess.Popen([a.hms, "edge", "-data", tmp + "/edge", "-listen", f"127.0.0.1:{eport}", "-cloud", cloud, "-pair", pair,
                                 "-admin-password", U.USERS["admin"], "-backup-dir", "off"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        wait_up(eb); U.seed(eb); time.sleep(3)  # let the hotel's rooms and prices reach the VPS
        relay = Relay(cport)
        pub, kb = [], []
        for run in range(a.runs):
            ctx = browser.new_context(viewport={"width": 360, "height": 780}, device_scale_factor=2, is_mobile=True, has_touch=True)
            pg = ctx.new_page(); phone(ctx, pg, G3)
            quiet(relay, 0.3); relay.take()
            pg.goto(relay.url + f"/h/{slug}/", wait_until="commit")
            pg.wait_for_selector("h1", state="visible"); pg.wait_for_selector(".price", state="visible")
            pg.wait_for_selector("summary, .btn", state="visible"); frames(pg)
            pub.append(pg.evaluate("performance.now()"))
            pg.wait_for_load_state("load"); quiet(relay, 0.5); kb.append(relay.take() / 1024)
            ctx.close()
        out["public_ms"], out["public_kb"] = med(pub), med(kb)
        print(f"  public hotel page on 3G: {out['public_ms']} ms, {out['public_kb']} KB", flush=True)
        tok = json.loads(OP.open(urllib.request.Request(cloud + "/owner/api/login", data=json.dumps({"email": "owner@example.com", "password": "owner-password"}).encode(),
                                                        headers={"Content-Type": "application/json"})).read())["token"]
        own, okb = [], []
        for run in range(a.runs):
            ctx = browser.new_context(viewport={"width": 360, "height": 780}, device_scale_factor=2, is_mobile=True, has_touch=True)
            ctx.add_init_script(f"localStorage.setItem('hms_owner', {json.dumps(tok)});" + WATCH)
            pg = ctx.new_page(); phone(ctx, pg, G3)
            quiet(relay, 0.3); relay.take()
            pg.goto(relay.url + "/owner/", wait_until="commit")
            pg.wait_for_selector(".stat .v", state="visible", timeout=60000)
            pg.wait_for_function("() => window.__busy === 0", timeout=60000); frames(pg)
            own.append(pg.evaluate("performance.now()")); quiet(relay, 0.5); okb.append(relay.take() / 1024)
            ctx.close()
        out["owner_ms"], out["owner_kb"] = med(own), med(okb)
        print(f"  owner dashboard on 3G: {out['owner_ms']} ms, {out['owner_kb']} KB", flush=True)
    finally:
        if edge: edge.terminate(); edge.wait()
        p.terminate(); p.wait(); shutil.rmtree(tmp, ignore_errors=True)


def signup(cloud, log):
    cookie = [None]
    def step(_step, **v):
        v["step"] = _step
        req = urllib.request.Request(cloud + "/signup/step", data=urllib.parse.urlencode(v).encode(), method="POST",
                                     headers={"Content-Type": "application/x-www-form-urlencoded", **({"Cookie": cookie[0]} if cookie[0] else {})})
        try: r = OP.open(req)
        except urllib.error.HTTPError as e: r = e
        c = r.headers.get("Set-Cookie")
        if c: cookie[0] = c.split(";")[0]
        return r.read().decode()
    step("phone", phone="08031230001", consent="yes")
    time.sleep(0.3); log.flush(); log.seek(0)
    code = re.findall(r"code=(\d{6})", log.read())[-1]
    step("code", code=code)
    step("hotel", owner="Ngozi Adeyemi", name="Palm Grove Hotel", slug="palmgrove", email="owner@example.com", password="owner-password", mode="edge")
    step("location", address="3 Allen Avenue", area="Ikeja", state="Lagos", city="Lagos", lat="6.6", lng="3.35")
    body = step("review", confirm="yes")
    return "palmgrove", re.search(r'class="code">([A-Z0-9-]+)<', body).group(1)


ROWS = [("Staff app opens the first time on a cheap phone", "first_open", "ms"), ("  (Home tiles show)", "first_shown", "ms"),
        ("Staff app opens again", "again_open", "ms"), ("  (Home tiles show)", "again_shown", "ms"),
        ("Data to open the app, first time", "kb_first", "KB"), ("Data to open the app again", "kb_again", "KB"),
        ("Switch Home → Today", "to_today", "ms"), ("Switch Today → Rooms", "to_rooms", "ms"),
        ("Switch Rooms → a booking", "to_booking", "ms"), ("Back to Rooms", "back", "ms")] + \
       [r for v, n in BUSY for r in [(f"{n}, big hotel: hotel PC", f"busy_{v}_pc_ms", "ms"), (f"{n}, big hotel: slow phone", f"busy_{v}_phone_ms", "ms"),
                                     (f"{n}, big hotel: data", f"busy_{v}_kb", "KB")]] + \
       [("Public hotel page on 3G", "public_ms", "ms"), ("  data", "public_kb", "KB"), ("Owner dashboard on 3G", "owner_ms", "ms"), ("  data", "owner_kb", "KB"),
        ("Hotel PC start-up, big hotel", "edge_start_ms", "ms"),
        ("Hotel PC first start after an upgrade", "edge_first_start_ms", "ms"),
        ("Hotel PC own memory at start", "edge_own_start_mb", "MB"),
        ("Hotel PC own memory after busy screens", "edge_own_busy_mb", "MB"),
        ("Hotel PC memory incl. mapped database, at start", "edge_rss_start_mb", "MB"),
        ("Hotel PC memory incl. mapped database, after busy", "edge_rss_busy_mb", "MB")]


def fmt(v, unit):
    if v is None: return "–"
    if unit == "ms": return f"{v / 1000:.2f} s" if v >= 1000 else f"{v:.0f} ms"
    return f"{v:,.0f} {unit}" if v >= 10 else f"{v} {unit}"


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--hms", default="./hms")
    ap.add_argument("--big", help="folder with the BIG hotel's hotel.db (tools/bighotel); without it, number 5 and 9 are skipped")
    ap.add_argument("--runs", type=int, default=5)
    ap.add_argument("--only", default="staff,big,cloud", help="which groups to measure: staff, big, cloud")
    ap.add_argument("--save", help="write the numbers to this JSON file")
    ap.add_argument("--screens", help="busy screens to measure, e.g. calendar,stock (default: all)")
    ap.add_argument("--compare", help="a JSON file from an earlier run, printed as 'Before'")
    ap.add_argument("--chrome", default=shutil.which("google-chrome") or shutil.which("chromium") or "")
    a = ap.parse_args()
    from playwright.sync_api import sync_playwright
    out = {}
    with sync_playwright() as pw:
        kw = {"args": ["--no-proxy-server"]}
        if a.chrome: kw["executable_path"] = a.chrome
        browser = pw.chromium.launch(**kw)
        groups = a.only.split(",")
        if "staff" in groups: print("Staff app (demo hotel, cheap phone, hotel Wi-Fi):", flush=True); staff_app(browser, a, out)
        if "big" in groups and a.big: print("Busy screens (BIG hotel):", flush=True); big_hotel(browser, a, out)
        if "cloud" in groups: print("VPS pages (cheap phone, 3G):", flush=True); cloud_pages(browser, a, out)
        browser.close()
    before = json.load(open(a.compare)) if a.compare else {}
    if a.save:
        merged = json.load(open(a.save)) if os.path.exists(a.save) else {}
        merged.update(out); json.dump(merged, open(a.save, "w"), indent=1)
    print(f"\n| What | {'Before | ' if before else ''}{'After' if before else 'Now'} |\n|---|{'---:|' if before else ''}---:|")
    for label, key, unit in ROWS:
        if key not in out and key not in before: continue
        print(f"| {label} | {fmt(before.get(key), unit) + ' | ' if before else ''}{fmt(out.get(key), unit)} |")


if __name__ == "__main__":
    main()
