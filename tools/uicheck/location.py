#!/usr/bin/env python3
"""Every way "Use my location" can go, in a real browser (T109).

    pip install playwright && playwright install chromium
    HMS_DIRECTORY=1 HMS_SECRET=$(openssl rand -hex 32) ./hms cloud -data ./data-cloud -listen :8080 -domain localhost
    python3 tools/uicheck/location.py http://localhost:8080

The device's answers and the list of hotels are made up here, so any local
server will do. Never point it at the live site. Exit code 1 if a check fails.
"""
import json
import sys
from urllib.parse import parse_qs, urlparse

from playwright.sync_api import sync_playwright

URL = (sys.argv[1] if len(sys.argv) > 1 else "http://localhost:8080").rstrip("/")
if urlparse(URL).hostname not in ("localhost", "127.0.0.1"):
    sys.exit("only a local server")
ANDROID = "Mozilla/5.0 (Linux; Android 14; Pixel 7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Mobile Safari/537.36"
IPHONE = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"

# A device that answers as told: low, high and recent are [ok|err|never, metres or error code, after ms].
DEVICE = """(()=>{const S=%s;window.__calls=[];const st={state:S.perm||'prompt',onchange:null};
window.__allow=()=>{S.low=['ok',30,20];st.state='granted';st.onchange?.()};
Object.defineProperty(navigator,'permissions',{value:{query:async()=>st}});
Object.defineProperty(navigator,'geolocation',{value:{getCurrentPosition(ok,no,o){
 const k=o.maximumAge>1e6?'recent':o.enableHighAccuracy?'high':'low',[what,v,ms]=S[k]||['err',3,20];__calls.push(k);
 if(what!=='never')setTimeout(()=>what==='ok'?ok({coords:{latitude:5.5167,longitude:5.75,accuracy:v}}):no({code:v}),ms)}}})})()"""


def hotel(name, m, **more):
    return dict(name=name, where="Effurun, Warri", url="/" + name.replace(" ", "-"), lat=5.5167 + m / 1e5, lng=5.76, m=m, **more)


HOTELS = [hotel("Listed Inn", 400, id=1), hotel("Open Inn", 700, slug="a", book=True, open=True, from_price_kobo=1500000),
          hotel("Paused Inn", 900, slug="b", book=True, featured=True, from_price_kobo=900000)]
NEAR = dict(hotels=HOTELS, within=1, total=3, page=1, more=False)
failed = []


def check(name, ok, info=""):
    print("ok  " if ok else "FAIL", name, "" if ok else info)
    if not ok:
        failed.append(name)


def main():
    with sync_playwright() as pw:
        b = pw.chromium.launch()

        def visit(path="/", ua=ANDROID, answer=NEAR, **device):
            c = b.new_context(viewport={"width": 390, "height": 844}, user_agent=ua, service_workers="block")
            p = c.new_page()
            p.errors = []
            p.on("pageerror", lambda e: p.errors.append(str(e)))
            p.add_init_script(DEVICE % json.dumps(device))
            p.route("**/api/nearest", lambda r: r.fulfill(json=answer) if answer else r.abort())
            p.route("**tile.openstreetmap**", lambda r: r.abort())
            p.goto(URL + path)
            return p

        def tap(name, want, calls=None, **more):
            p = visit(**more)
            p.click("#near")
            try:
                p.wait_for_function("t=>document.querySelector('main').innerText.includes(t)", arg=want, timeout=6000)
                found = True
            except Exception:
                found = False
            check(name, found, p.inner_text("#hint"))
            if calls:
                check(name + ": asks " + ", ".join(calls), p.evaluate("__calls") == calls, p.evaluate("__calls"))
            check(name + ": no script errors", not p.errors, p.errors)
            return p

        near = "Nearest hotel to you"
        p = tap("a good answer", near, ["low"], low=["ok", 40, 100])
        rows = [p.inner_text(".n-name")] + [x.inner_text() for x in p.locator(".n-more h2").all()]
        check("closest first, whoever pays", rows == [h["name"] for h in HOTELS], rows)
        check("only the open hotel offers a booking", p.inner_text("#nearest").count("Check availability") == 1)
        slides = p.locator(".n-slides .n-cap").all_inner_texts()
        check("the big picture slides through the same hotels, with distances", len(slides) == 3 and all(h["name"] in x and " away · " in x for x, h in zip(slides, HOTELS)), slides)
        check("the address says nothing of the place", "lat" not in p.url and p.evaluate("sessionStorage.length") == 0)
        tap("rough, then satellites", near, ["low", "high"], low=["ok", 1800, 50], high=["ok", 15, 300])
        tap("rough only: says so", "shared only a rough position", ["low", "high"], low=["ok", 1800, 50], high=["err", 3, 100])
        tap("no network position", near, ["low", "high"], low=["err", 2, 50], high=["ok", 12, 100])
        tap("the place of a moment ago", near, ["low", "high", "recent"], recent=["ok", 80, 50])
        p = tap("refused on Android", "Tap the icon beside the web address", ["low"], low=["err", 1, 50])
        p.evaluate("__allow()")
        p.wait_for_selector(".n-more li", timeout=5000)
        check("carries on once allowed", True)
        tap("refused on an iPhone", "Location Services", ua=IPHONE, low=["err", 1, 50])
        tap("location switched off", "Check that Location is switched on", low=["err", 2, 20], high=["err", 2, 20], recent=["err", 2, 20])
        tap("too slow", "took too long")
        tap("inside another app", "inside another app", ua=ANDROID + " [FBAN/FB4A]", low=["err", 1, 20])
        tap("the hotels don't load", "We found you, but the hotels didn’t load", answer=None, low=["ok", 30, 20])
        for name, device, want in [("my location to WhatsApp", dict(low=["ok", 20, 20]), "I am here:\nhttps://www.google.com/maps/search/?api=1&query=5.516700,5.750000"),
                                   ("a rough location says so", dict(low=["ok", 2500, 20], high=["err", 3, 20]), "I am roughly here, within about 2.5 km:"),
                                   ("refused: nothing is sent", dict(low=["err", 1, 20]), None)]:
            p = visit(**device)
            sent = []
            p.route("https://wa.me/**", lambda r: (sent.append(parse_qs(urlparse(r.request.url).query)["text"][0]), r.fulfill(body="WhatsApp")))
            p.click(".n-send")
            p.wait_for_timeout(1200)
            check(name, sent[0].startswith(want) if want and sent else not want and not sent and p.is_visible(".n-help"), sent)
        p = tap("sharing a hotel", near, low=["ok", 40, 20])
        links = [parse_qs(urlparse(x.get_attribute("href")).query)["text"][0] for x in p.locator(".n-share, .n-more a.n-show").all()]
        check("each hotel has its own place and page", len(links) == 3 and all(t.startswith("*" + h["name"] + "*") and "Map: https://" in t and "More: http" in t for t, h in zip(links, HOTELS)), links)
        for path in ("/find", "/directory"):
            tap(path + " shows the same answer", near, path=path, low=["ok", 30, 20])
        for name, device in {"first visit": {}, "refused before": dict(perm="denied")}.items():
            p = visit(**device)
            p.wait_for_timeout(600)
            check(name + ": nobody is asked", p.evaluate("__calls.length") == 0 and not p.is_visible("#nearest"))
        p = visit(perm="granted", low=["ok", 30, 20])
        p.wait_for_selector(".n-more li", timeout=5000)
        check("allowed before: by itself", True)
        p = visit(perm="granted")  # every try fails, and nobody tapped
        p.wait_for_timeout(1500)
        check("a failure nobody asked about is silent", "We use your location once" in p.inner_text("#hint") and not p.is_visible(".n-help"))
        b.close()
    print("FAILED: %d" % len(failed) if failed else "all good")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
