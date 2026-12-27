#!/usr/bin/env python3
"""handbook: take the pictures of the help pages (T157, dev only).

It starts ghms.ng with invented hotels (TestHandbookServer), walks through it on
a phone the way a person does, and saves each picture, with a ring around what
to tap, as internal/cloud/platform_web/help/<name>.webp. Run it again when a
screen changes:

  python3 tools/uicheck/handbook.py            # add --tags devsqlite where needed
  python3 tools/uicheck/handbook.py --out /tmp/shots

Needs Go, Python 3, Pillow, Playwright and Chromium. Nothing leaves the machine.
"""
import argparse, base64, io, json, pathlib, re, subprocess, sys, tempfile, time, urllib.request
from PIL import Image
from playwright.sync_api import sync_playwright

ROOT = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/uicheck"))
import uicheck

ap = argparse.ArgumentParser()
ap.add_argument("--tags", default="")
ap.add_argument("--out", default=str(ROOT / "internal/cloud/platform_web/help"))
a = ap.parse_args()
OUT = pathlib.Path(a.out); OUT.mkdir(parents=True, exist_ok=True)
TMP = pathlib.Path(tempfile.mkdtemp())
srv = subprocess.Popen(["go", "test", *(["-tags", a.tags] if a.tags else []), "-count=1", "-timeout", "30m", "-run", "TestHandbookServer", "./internal/cloud"],
                       cwd=ROOT, env={**__import__("os").environ, "HMS_SHOTS": str(TMP)}, stdout=open(TMP / "log", "w"), stderr=subprocess.STDOUT)
while not ((TMP / "address").exists() and (TMP / "address").read_text()):
    if srv.poll() is not None: sys.exit((TMP / "log").read_text()[-2000:])
    time.sleep(.3)
U = (TMP / "address").read_text()
PASS = "admin-password"


def call(path, body=None, tok="", method="POST", kind="application/json"):
    data = body if isinstance(body, (bytes, type(None))) else json.dumps(body).encode()
    r = urllib.request.Request(U + path, method=method, data=data, headers={"Content-Type": kind, "Origin": U, **({"Authorization": "Bearer " + tok} if tok else {})})
    try:
        out = urllib.request.build_opener(urllib.request.ProxyHandler({})).open(r).read()
        return json.loads(out or b"null") if out[:1] in b"[{n" else out
    except urllib.error.HTTPError as e:
        print("!!", method, path, e.code, e.read()[:200]); return None


def sms():
    time.sleep(.6)
    return re.search(r"\b\d{6}\b", (TMP / "sms").read_text())[0]


with sync_playwright() as p:
    b = p.chromium.launch(args=["--lang=en-GB"], env={**__import__("os").environ, "LANGUAGE": "en_GB"})
    # ---- invented photos ----
    pics = {}
    g = b.new_page(viewport={"width": 1200, "height": 675})
    img = ROOT / "internal/cloud/platform_web/images"
    room = (ROOT / "tools/uicheck/room.svg").read_text()
    for name, svg in {"front": (img / "hotel.svg").read_text(), "night": (img / "hotel-night.svg").read_text(),
                      "blue": room.replace("WALL", "#eef3fb").replace("CURT", "#3b5ea8").replace("HEAD", "#23407f").replace("THROW", "#4f7ad6"),
                      "gold": room.replace("WALL", "#faf3e7").replace("CURT", "#b5763e").replace("HEAD", "#7a4a26").replace("THROW", "#d9a05b")}.items():
        g.set_content('<body style="margin:0;background:#132a57"><img style="width:1200px;height:675px;object-fit:cover;object-position:50% 80%" src="data:image/svg+xml;base64,' + base64.b64encode(svg.encode()).decode() + '">')
        g.wait_for_timeout(150); pics[name] = TMP / (name + ".jpg"); g.screenshot(path=pics[name], type="jpeg", quality=90)
    g.close()

    def phone():
        cx = b.new_context(viewport={"width": 390, "height": 844}, device_scale_factor=2, locale="en-GB", timezone_id="Africa/Lagos", reduced_motion="reduce",
                           geolocation={"latitude": 6.6018, "longitude": 3.3515, "accuracy": 8}, permissions=["geolocation"])
        cx.route("**/*", lambda r: r.continue_() if r.request.url.startswith((U, "data:", "blob:")) else r.abort())
        g = cx.new_page(); g.set_default_timeout(8000)
        g.on("pageerror", lambda e: print("!! page error", e))
        return g

    def shot(g, name, ring=None, h=720, top=None, hide=(), wait=500, y0=0):
        """One picture: ring is what to tap, h how much of the screen, top what to scroll to first."""
        g.wait_for_timeout(wait)
        if top is not None:
            g.evaluate("([s,o])=>{const e=typeof s==='string'?document.querySelector(s):null;window.scrollTo(0,e?e.getBoundingClientRect().top+scrollY-o:s)}", [top, 90] if isinstance(top, str) else [top, 0]); g.wait_for_timeout(300)
        for s in hide: g.evaluate("s=>document.querySelectorAll(s).forEach(e=>e.style.visibility='hidden')", s)
        # the addresses as they are on the real site
        g.evaluate("""u=>{const w=document.createTreeWalker(document.body,4);let n;const h=u.slice(7);while(n=w.nextNode())if(n.data.includes(h)||n.data.includes('0803111'))n.data=n.data.replaceAll(u+'/h/palmviewhotel','https://palmviewhotel.ghms.ng').replaceAll(h+'/h/palmviewhotel','palmviewhotel.ghms.ng').replaceAll(u,'https://ghms.ng').replace(/0803111\\d{4}/g,'0800 000 0000');document.activeElement&&document.activeElement.blur()}""", U)
        if ring is not None:
            loc = ring if not isinstance(ring, str) else g.locator(ring).locator("visible=true").first
            box = loc.bounding_box()
            g.evaluate("""b=>{const d=document.createElement('div');d.id='ring';d.style.cssText=`position:fixed;z-index:2147483647;pointer-events:none;left:${Math.max(3,b.x-6)}px;top:${b.y-6}px;width:${Math.min(b.width+12,384-Math.max(3,b.x-6))}px;height:${b.height+12}px;border:4px solid #f59e0b;border-radius:16px;box-shadow:0 0 0 3px #fff,0 6px 22px rgba(245,158,11,.45)`;document.body.append(d)}""", box)
            if box["y"] + box["height"] > h or box["y"] < y0: print("!! ring outside", name, box, h)
        im = Image.open(io.BytesIO(g.screenshot(clip={"x": 0, "y": y0, "width": 390, "height": h - y0}))).convert("RGB")
        im.save(OUT / (name + ".webp"), quality=80, method=6)
        g.evaluate("document.getElementById('ring')?.remove()")
        for s in hide: g.evaluate("s=>document.querySelectorAll(s).forEach(e=>e.style.visibility='')", s)
        print(name)

    # Each part goes on where another failed, so one changed button is one line to mend.
    env, bad = globals(), 0
    for part in re.split(r"(?m)^# ==== ", (ROOT / "tools/uicheck/handbook_steps.py").read_text())[1:]:
        try: exec("# " + part, env)
        except Exception as e: bad += 1; print("!!", part.split("\n")[0], "::", str(e).split("\n")[0], [f.lineno for f in __import__("traceback").extract_tb(e.__traceback__) if f.filename == "<string>"])
    b.close()
(TMP / "stop").touch()
srv.wait(20)
sys.exit(1 if bad else 0)
