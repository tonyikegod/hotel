#!/usr/bin/env python3
"""console: opens every screen of the platform console with made-up hotels, in
light and dark and at many sizes (T230). Never the real server (dev only).

  python3 tools/uicheck/console.py --hms ./hms [--shots DIR] [--sizes 390,1280] [--themes light,dark] [--only home,hotels] [--roles]

It fails on script errors, sideways scrolling, controls without a name, small
buttons on a phone, and, with HMS_AXE=axe.min.js, on the WCAG 2.2 A and AA
rules a program can check.
"""
import argparse, json, os, random, secrets, shutil, sqlite3, subprocess, sys, tempfile, time, urllib.request
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from uicheck import free_port

PW = "a-long-test-password"
ROLES = ["super", "reviewer", "support", "finance", "marketing"]
HEIGHT = {320: 640, 360: 740, 390: 844, 768: 1024, 1024: 768, 1280: 800, 1440: 900, 1920: 1080}
PLACES = [("Lagos", "Ikeja", 6.5965, 3.3421), ("Lagos", "Lekki", 6.4463, 3.4772), ("FCT", "Wuse", 9.0765, 7.4727), ("Abia", "Aba", 5.1066, 7.3667), ("Rivers", "Port Harcourt", 4.7774, 7.0134),
          ("Oyo", "Ibadan", 7.3776, 3.9059), ("Enugu", "Enugu", 6.4413, 7.4988), ("Kano", "Kano", 12.0001, 8.5167), ("Delta", "Asaba", 6.1982, 6.7319), ("Akwa Ibom", "Uyo", 5.0513, 7.9335)]
NAMES = "Royal,Golden,Palm,Harmony,Crystal,Emerald,Unity,Comfort,Imperial,Garden,Hillside,Lagoon,Crown,Heritage,Majestic,Pearl".split(",")
KINDS = ["Hotel", "Hotel and Suites", "Guest House", "Lodge", "Inn", "Apartments"]
bad = []


def seed(tmp, listed):
    """Made-up records only: names, phones and emails belong to nobody."""
    r, now = random.Random(7), time.time()
    ts = lambda ago=0: time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(now - ago))
    g = sqlite3.connect(os.path.join(tmp, "guide", "guide.db"), timeout=20)
    for i in range(1, listed + 1):
        st, town, la, ln = PLACES[i % len(PLACES)]
        name = f"{NAMES[r.randrange(16)]} {NAMES[r.randrange(16)]} {KINDS[r.randrange(6)]}" + (" International Conference and Events Centre Annex" if i % 97 == 0 else "")
        ok = i % 6 != 0
        life = "published" if ok and i % 5 else "draft" if i % 11 else "archived"
        pin = i % 4 == 0 and ok
        g.execute("INSERT INTO hotels(id,source,source_id,name,name_key,state,city,lga,address,address_ok,amenities,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,thin,created_at,updated_at,publish_basis) VALUES(?,'sample',?,?,?,?,?,'',?,?,?,'',0,?,?,?,?,?,?,?,'')",
                  (i, str(i), name, name.lower(), st, town, f"{r.randrange(1, 200)} {r.choice(['Unity', 'Market', 'Church', 'Station'])} Road, {town}" if ok else town, ok, json.dumps(r.sample(["WiFi", "Swimming Pool", "Restaurant", "Bar", "Gym", "Generator"], 3)), life,
                   int((la + r.uniform(-.05, .05)) * 1e6) if pin else None, int((ln + r.uniform(-.05, .05)) * 1e6) if pin else None, "building" if pin else "", r.randrange(16), ts(9e6), ts(r.randrange(20000000))))
        if not pin and i % 7 == 0 and ok:
            g.execute("INSERT INTO pins(hotel_id,lat_e6,lng_e6,precision,source,status,created_at) VALUES(?,?,?,'building','sample','candidate',?)", (i, int(la * 1e6) + i, int(ln * 1e6) + i, ts(i * 60)))
    for i in range(10, 26, 2):
        g.execute("INSERT INTO duplicates(a,b,reason,created_at) VALUES(?,?,'Same town and nearly the same name',?)", (i, i + 1, ts(i * 3600)))
    g.execute("UPDATE meta SET v=v+1 WHERE k='rev'"); g.commit(); g.close()
    c = sqlite3.connect(os.path.join(tmp, "control.db"), timeout=20)
    cols = {x[1]: x for x in c.execute("PRAGMA table_info(tenants)")}
    for i in range(1, 61):
        st, town, la, ln = PLACES[i % len(PLACES)]
        row = dict(name=f"{NAMES[i % 16]} {KINDS[i % 6]} {town}", slug=f"sample-{i}", phone="+2348000000%03d" % i, city=town, state=st, area=town, address=f"{i} Unity Road", owner_email=f"owner{i}@example.com", mode="edge" if i % 3 == 0 else "cloud",
                   suspended=int(i % 20 == 0), billing_state=["trial", "active", "past_due", "free", "active"][i % 5], created_at=ts(i * 90000), lat_e6=int(la * 1e6), lng_e6=int(ln * 1e6))
        for k, x in cols.items():
            if k not in row and x[3] and x[4] is None and not x[5]: row[k] = "x" if "TEXT" in x[2].upper() else 0
        row = {k: v for k, v in row.items() if k in cols}
        t = c.execute(f"INSERT INTO tenants({','.join(row)}) VALUES({','.join('?' * len(row))})", list(row.values())).lastrowid
        for q, a in [("INSERT OR IGNORE INTO listings(tenant_id) VALUES(?)", (t,)), ("UPDATE listings SET ready=? WHERE tenant_id=?", (i % 4 != 0, t)),
                     ("INSERT INTO message_usage(day,tenant_id,channel,purpose,accepted,failed,last_at) VALUES(date('now',?),?,?,'guest_confirm',?,?,?)", (f"-{i % 28} days", t, ["sms", "email", "whatsapp"][i % 3], i % 17 + 1, int(i % 9 == 0), ts(i * 5000)))] + \
                    ([("INSERT INTO support_tasks(tenant_id,subject,priority,due,author,created_at) VALUES(?,?,?,date('now',?),'support@example.com',?)", (t, ["Call about the missing photos", "Help with the pairing code", "Ask for the bank details"][i % 3], "urgent" if i % 14 == 0 else "normal", f"{i - 30} days", ts(i * 7000)))] if i % 7 == 0 else []):
            try: c.execute(q, a)
            except sqlite3.Error as e: print("  seed:", e, q[:60])
    c.commit(); c.close()


def check(what, ok, got=""):
    print(("  ok    " if ok else "  WRONG ") + what + ("" if ok else f": {got}"))
    if not ok: bad.append(what)


def journeys(pg, base, errs):
    """What people do here every day, by mouse and by keyboard."""
    data, wait = "Alpine.$data(document.body)", lambda ms=700: pg.wait_for_timeout(ms)
    go = lambda h: (pg.evaluate("h=>{location.hash=h}", h), wait())
    go("#/directory?rec=10"); vals = pg.evaluate("[...document.querySelectorAll('main form .pairs input')].map(e=>e.value)"); check("an open record's form has what is known", vals[0] == pg.inner_text("main h2") and vals[1] != "", vals)
    pg.keyboard.press("Control+k"); wait(200); pg.keyboard.type("sample@none"); wait(); check("nothing found still offers the whole search", pg.locator("#go-list [role=option]").count() == 1, pg.locator("#go-list").inner_text())
    pg.keyboard.press("Escape"); wait(200); check("Escape closes the launcher", pg.locator(".cmd").count() == 0)
    pg.locator("main").click(position={"x": 5, "y": 5}); pg.keyboard.press("/"); wait(200); pg.keyboard.type("pin d"); wait(200); pg.keyboard.press("Enter"); wait(); check("a screen in two words and Enter", "#/pindesk" in pg.url, pg.url)
    check("its area is open in the menu, the others are not", pg.locator("aside .top[aria-expanded=true]").all_inner_texts() == ["Map"], pg.locator("aside .top[aria-expanded=true]").all_inner_texts())
    pg.keyboard.press("Control+k"); wait(200); pg.keyboard.type("royal"); wait(); pg.keyboard.press("ArrowDown"); want = pg.locator("#go-list [aria-selected=true] b").inner_text(); pg.keyboard.press("Enter"); wait(900); check("a hotel by name, by keyboard", want == pg.inner_text(".modal.side h2"), want)
    pg.keyboard.press("Escape"); wait(300); go("#/hotels?q=lodge&state=Lagos"); n = pg.locator(".list>li").count(); pg.locator(".list a.info").first.click(); wait(); pg.locator(".modal.side .btn", has_text="Close").click(); wait(300); check("closing a hotel keeps the search", "q=lodge" in pg.url and "state=Lagos" in pg.url and pg.locator(".list>li").count() == n, pg.url)
    go("#/truth?state=Lagos"); pg.locator("button.line", has_text="No phone number").click(); wait(); head = pg.inner_text("#work h2"); check("a list of work opens from its number", head.startswith("No phone number, Lagos (") and pg.locator("#work a.line").count() > 0, head)
    with pg.expect_download() as f: pg.locator("#work .btn", has_text="Download").click()
    rows = open(f.value.path(), encoding="utf-8").read().splitlines(); check("and as a file with every hotel of it", len(rows) - 1 == int(head.split("(")[1].strip(")").replace(",", "")) and "234" not in rows[1], len(rows)); go("#/hotels?q=lodge&state=Lagos")
    go("#/audit"); pg.go_back(); wait(); check("Back returns to the list", "q=lodge" in pg.url, pg.url); pg.reload(); pg.wait_for_selector("header"); wait(); check("so does loading the page again", "q=lodge" in pg.url and pg.locator(".list>li").count() == n, pg.url)
    for want in ("light", "dark", ""):
        pg.locator("header button[aria-label^=Colours]").click(); wait(150); got = pg.evaluate(f"[{data}.theme,document.documentElement.dataset.theme,localStorage.getItem('hms_admin_theme')||'']"); check(f"colours: {want or 'as the device'}", got[0] == want and got[2] == want and got[1] == (want or "light"), got)
    pg.set_viewport_size({"width": 1280, "height": 700}); go("#/directory")
    seen = pg.evaluate("[...document.querySelectorAll('aside nav a,aside nav button')].filter(e=>e.checkVisibility()).map(e=>{e.scrollIntoView({block:'nearest'});const r=e.getBoundingClientRect(),n=document.querySelector('aside nav').getBoundingClientRect();return r.top>=n.top-1&&r.bottom<=n.bottom+1}).every(Boolean)"); check("every menu line can be reached at 1280 x 700", seen)
    pg.context.set_offline(True); pg.locator("header button[aria-label^=Refresh]").click(); wait(500); check("offline: said so, and what was loaded stays", "You are offline" in pg.inner_text("main") and pg.locator(".list>li").count() > 0); pg.context.set_offline(False); wait(500)
    pg.set_viewport_size({"width": 1280, "height": 800}); go("#/home"); del errs[:]


def main():
    ap = argparse.ArgumentParser(); ap.add_argument("--hms", default="./hms"); ap.add_argument("--shots", default=""); ap.add_argument("--sizes", default="390,1280"); ap.add_argument("--themes", default="light"); ap.add_argument("--only", default="")
    ap.add_argument("--listed", type=int, default=1500); ap.add_argument("--plain", action="store_true", help="only open the screens"); ap.add_argument("--roles", action="store_true"); ap.add_argument("--times", action="store_true"); ap.add_argument("--full", action="store_true"); a = ap.parse_args()
    from playwright.sync_api import sync_playwright
    tmp, port = tempfile.mkdtemp(prefix="console-"), free_port(); base = f"http://127.0.0.1:{port}"
    env = dict(os.environ, HMS_SECRET=secrets.token_hex(32), HMS_DIRECTORY="1", HMS_DIRECTORY_CLAIMS="1", HMS_ADMIN_PASSWORD=PW)
    for role in ROLES: subprocess.run([a.hms, "cloud", "-data", tmp, "-create-admin", role + "@example.com", "-role", role], env=env, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    proc = subprocess.Popen([a.hms, "cloud", "-data", tmp, "-listen", f"127.0.0.1:{port}", "-domain", "localhost", "-public-url", base, "-backup-dir", "off"], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    net = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    axe = open(os.environ["HMS_AXE"]).read() if os.getenv("HMS_AXE") else ""
    try:
        for _ in range(100):
            try: net.open(base + "/find", timeout=5).read(); break
            except OSError: time.sleep(.2)
        proc.terminate(); proc.wait(); seed(tmp, a.listed) # seeded while it's off, so its first look counts them
        proc = subprocess.Popen(proc.args, env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        for _ in range(100):
            try: net.open(base + "/find", timeout=5).read(); break
            except OSError: time.sleep(.2)
        with sync_playwright() as p:
            b = p.chromium.launch()
            for role in ROLES if a.roles else ["super"]:
                ctx = b.new_context(viewport={"width": 1280, "height": 800}); pg = ctx.new_page(); errs = []
                pg.on("pageerror", lambda e: errs.append(str(e))); pg.on("console", lambda m: errs.append(m.text) if m.type == "error" and "ERR_" not in m.text else None)
                pg.goto(base + "/admin/"); pg.fill("input[type=email]", role + "@example.com"); pg.fill("input[type=password]", PW); pg.press("input[type=password]", "Enter"); pg.wait_for_selector("aside")
                token = pg.evaluate("sessionStorage.getItem('hms_admin')"); ctx.add_init_script(f"sessionStorage.setItem('hms_admin',{json.dumps(token)})")
                tabs = pg.evaluate("MENU.flatMap(g=>g[1]).filter(s=>Alpine.$data(document.body).can(s[4])).map(s=>s[0])")
                if role == "super" and not a.plain: journeys(pg, base, errs)
                if a.only: tabs = [t for t in tabs if t in a.only.split(",")]
                print(role, len(tabs), "screens")
                for theme in a.themes.split(","):
                    pg.emulate_media(color_scheme=theme)
                    for w in map(int, a.sizes.split(",")):
                        pg.set_viewport_size({"width": w, "height": HEIGHT.get(w, 800)}); pg.goto(base + "/admin/"); pg.wait_for_selector("header")
                        for t in tabs:
                            del errs[:]; start = time.time()
                            pg.evaluate("t=>{location.hash='#/'+t}", t); pg.wait_for_function("t=>Alpine.$data(document.body).tab===t", arg=t)
                            try: pg.wait_for_function("()=>!document.querySelector('main .skel')||![...document.querySelectorAll('main .skel')].some(e=>e.offsetParent)", timeout=8000)
                            except Exception: bad.append(f"{role} {t} {w}: still loading")
                            took = time.time() - start; pg.wait_for_timeout(120); at = f"{role} {t} {w} {theme}"
                            if errs: bad.append(f"{at}: {errs[0][:200]}")
                            over = pg.evaluate("document.documentElement.scrollWidth-innerWidth")
                            if over > 0: bad.append(f"{at}: {over}px too wide")
                            noname = pg.evaluate("[...document.querySelectorAll('button,a[href],input:not([type=hidden]),select,textarea')].filter(e=>e.checkVisibility()&&!(e.innerText||e.getAttribute('aria-label')||e.title||e.placeholder||(e.labels&&e.labels.length&&e.labels[0].innerText)||'').trim()).slice(0,3).map(e=>e.outerHTML.slice(0,90))")
                            if noname: bad.append(f"{at}: no name: {noname}")
                            if w < 500:
                                small = pg.evaluate("[...document.querySelectorAll('.btn,header button,.bar a,.pg,nav a')].filter(e=>e.offsetParent&&e.getBoundingClientRect().height<43).length")
                                if small: bad.append(f"{at}: {small} small buttons")
                            if axe:
                                pg.evaluate(axe); v = pg.evaluate("axe.run(document,{runOnly:['wcag2a','wcag2aa','wcag21a','wcag21aa','wcag22aa']}).then(r=>r.violations.map(v=>v.id+': '+v.nodes.slice(0,2).map(n=>n.target.join(' ')+' '+(n.any[0]||{}).message).join(' | ')))")
                                if v: bad.append(f"{at}: {str(v)[:420]}")
                            if a.times: print(f"  {at:40} {took * 1000:6.0f} ms")
                            if a.shots:
                                os.makedirs(a.shots, exist_ok=True); pg.screenshot(path=os.path.join(a.shots, f"{t}-{w}-{theme}.png"), full_page=a.full)
                ctx.close()
            b.close()
    finally:
        proc.terminate(); proc.wait(); shutil.rmtree(tmp, ignore_errors=True)
    for x in bad: print("  WRONG", x)
    print(f"{len(bad)} wrong"); sys.exit(bool(bad))


main()
