#!/usr/bin/env python3
"""Every way "Use my location" can go, in a real browser (T109).

    pip install playwright && playwright install chromium
    HMS_DIRECTORY=1 HMS_SECRET=$(openssl rand -hex 32) ./hms cloud -data ./data-cloud -listen :8080 -domain localhost
    python3 tools/uicheck/location.py http://localhost:8080

The device's answers and the list of hotels are made up here, so any local
server will do. Never point it at the live site. Exit code 1 if a check fails.
"""
import json
import os
import sys
from urllib.parse import parse_qs, urlparse

from playwright.sync_api import sync_playwright

URL = (sys.argv[1] if len(sys.argv) > 1 else "http://localhost:8080").rstrip("/")
if urlparse(URL).hostname not in ("localhost", "127.0.0.1"):
    sys.exit("only a local server")
ANDROID = "Mozilla/5.0 (Linux; Android 14; Pixel 7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Mobile Safari/537.36"
IPHONE = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"

# A device that answers as told: low, high and again (the quick way a second
# time) are [ok|err|never, metres or error code, after ms].
DEVICE = """(()=>{const S=%s;window.__calls=[];const st={state:S.perm||'prompt',onchange:null};
window.__allow=()=>{S.low=S.again=['ok',30,20];st.state='granted';st.onchange?.()};
Object.defineProperty(navigator,'permissions',{value:{query:async()=>st}});
Object.defineProperty(navigator,'geolocation',{value:{getCurrentPosition(ok,no,o){
 const k=o.enableHighAccuracy?'high':__calls.includes('low')?'again':'low',[what,v,ms]=S[k]||k==='again'&&S.low||['err',3,20];__calls.push(k);
 if(what!=='never')setTimeout(()=>what==='ok'?ok({coords:{latitude:5.5167,longitude:5.75,accuracy:v},timestamp:Date.now()+(S.clock||0)}):no({code:v}),ms)}}})})()"""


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
        b = pw.chromium.launch(executable_path=os.getenv("CHROMIUM"))

        def visit(path="/", ua=ANDROID, answer=NEAR, **device):
            c = b.new_context(viewport={"width": 390, "height": 844}, user_agent=ua, service_workers="block")
            p = c.new_page()
            p.errors = []
            p.on("pageerror", lambda e: p.errors.append(str(e)))
            p.add_init_script(DEVICE % json.dumps(device))
            p.route("**/*", lambda r: r.continue_() if r.request.url.startswith(URL + "/") else r.abort())
            p.route("**/api/nearest", lambda r: r.fulfill(json=answer) if answer else r.abort())
            p.route("**tile.openstreetmap**", lambda r: r.abort())
            p.goto(URL + path)
            return p

        def tap(name, want, calls=None, **more):
            p = visit(**more)
            p.click("#near")
            try:
                p.locator("main").get_by_text(want).first.wait_for(state="visible", timeout=8000)
                found = True
            except Exception:
                found = False
            check(name, found, p.inner_text("#hint"))
            if calls:
                # After a fix rougher than 20 m, nearer results can arrive
                # asynchronously from up to three extra satellite readings.
                actual = p.evaluate("__calls")
                extra = actual[len(calls):]
                fixes = [more[k][1] for k in calls if k in more and more[k][0] == "ok"]
                retries = fixes and min(fixes) > 20 and len(extra) <= 3 and all(k == "high" for k in extra)
                check(name + ": asks " + ", ".join(calls), actual[:len(calls)] == calls and (not extra or retries), actual)
            check(name + ": no script errors", not p.errors, p.errors)
            return p

        near, about = "Nearest hotel to you", "Hotels near you"
        # what our server answers to a reading too rough to rank hotels by
        rough = dict(hotels=[], page=1, more=False, total=0, within=0, area_aware=True, location_uncertain=True)
        tap("a sharp answer", near, ["low"], low=["ok", 15, 100])
        p = tap("a good answer", about, ["low"], low=["ok", 40, 100])
        rows = [p.inner_text(".n-name")] + [x.inner_text() for x in p.locator(".n-more h2").all()]
        check("closest first, whoever pays", rows == [h["name"] for h in HOTELS], rows)
        check("only the open hotel offers a booking", p.inner_text("#nearest").count("Check availability") == 1)
        slides = p.locator(".n-slides .n-cap").all_inner_texts()
        check("the big picture slides through the same hotels, with distances", len(slides) == 3 and all(h["name"] in x and " away · " in x for x, h in zip(slides, HOTELS)), slides)
        check("the address says nothing of the place", "lat" not in p.url and p.evaluate("!!sessionStorage.getItem('nearby') && !localStorage.getItem('nearby')"))
        tap("rough, then satellites", near, ["low", "high"], low=["ok", 1800, 50], high=["ok", 15, 300])
        p = tap("indoors, right to 1.8 km: still the hotels", about, ["low", "high"], low=["ok", 1800, 50], high=["err", 3, 100])
        text = p.inner_text("#nearest")
        check("no exact distance is claimed", "ess than 2.2 km" in text and "about 400 m" not in text and "can’t say which hotel is closest" in text, text[:400])
        for name, clock in (("ten minutes slow", 600000), ("ten minutes fast", -600000), ("from 2001", -978307200000)):
            ages = []
            p = visit("/", low=["ok", 15, 50], clock=clock)
            p.route("**/api/nearest", lambda r: (ages.append(int(parse_qs(r.request.post_data)["age_ms"][0])), r.fulfill(json=NEAR)))
            p.click("#near")
            p.wait_for_selector("#nearest .n-more li", timeout=8000)
            check("a phone whose clock is %s: its fresh position isn't called old" % name, bool(ages) and max(ages) <= 70000, ages)
        town = dict(rough, around=dict(name="Warri", total=158, url="/directory/Delta?q=warri", hotels=[hotel("Addressed Inn", 0, id=9)]))
        p = tap("right to 8 km: the town's hotels, no distance", "Hotels around Warri", answer=town, low=["ok", 8000, 50], high=["err", 3, 100])
        check("they have no distance", " away" not in p.inner_text(".n-around") and "158 hotels" in p.inner_text(".n-around"), p.inner_text("#nearest")[:300])
        p = tap("rough only: says so", "only knows roughly where you are", ["low", "high"], answer=rough, low=["ok", 1800, 50], high=["err", 3, 100])
        check("rough only: no hotel, and a way on", not p.is_visible("#nearest") and p.is_visible(".n-help button") and p.locator(".n-slides").count() == 0)
        p = tap("rough, but surely in one state", "You are in Delta", answer=dict(rough, **{"in": dict(name="Delta", url="/directory/Delta", n=212)}), low=["ok", 9000, 50], high=["err", 3, 100])
        check("the state's hotels are one tap away", p.locator("#hint a").get_attribute("href") == "/directory/Delta")
        tap("no network position", near, ["low", "high"], low=["err", 2, 50], high=["ok", 12, 100])
        tap("the quick way a second time", about, ["low", "high", "again"], again=["ok", 80, 50])
        p = tap("refused on Android", "Location is off. Enter a hotel or town", ["low"], low=["err", 1, 50])
        p.evaluate("__allow()")
        p.wait_for_selector(".n-more li", timeout=5000)
        check("carries on once allowed", True)
        tap("refused on an iPhone", "Location is off. Enter a hotel or town", ua=IPHONE, low=["err", 1, 50])
        tap("location switched off", "Check that Location is switched on", low=["err", 2, 20], high=["err", 2, 20], again=["err", 2, 20])
        tap("too slow", "took too long")
        tap("inside another app", "Location is off. Enter a hotel or town", ua=ANDROID + " [FBAN/FB4A]", low=["err", 1, 20])
        tap("the hotels don't load", "We found you, but the hotels didn’t load", answer=None, low=["ok", 30, 20])
        for name, device, want in [("my location to WhatsApp", dict(low=["ok", 20, 20]), "I am here:\nhttps://www.google.com/maps/search/?api=1&query=5.516700,5.750000"),
                                   ("a rough location says so", dict(low=["ok", 2500, 20], high=["err", 3, 20]), "I am roughly here, within about 2.5 km:")]:
            p = visit(**device)
            sent = []
            p.route("https://wa.me/**", lambda r: (sent.append(parse_qs(urlparse(r.request.url).query)["text"][0]), r.fulfill(body="WhatsApp")))
            p.click("#near")  # the button is beside the hotels found
            p.wait_for_selector(".n-send", state="visible", timeout=8000)
            p.click(".n-send")
            p.wait_for_timeout(1200)
            check(name, bool(sent) and sent[0].startswith(want), sent)
        p = tap("sharing a hotel", about, low=["ok", 40, 20])
        links = [parse_qs(urlparse(x.get_attribute("href")).query)["text"][0] for x in p.locator(".n-share, .n-more a.n-show").all()]
        check("each hotel has its own place and page", len(links) == 3 and all(t.startswith("*" + h["name"] + "*") and "Map: https://" in t and "More: http" in t for t, h in zip(links, HOTELS)), links)
        for path in ("/find", "/directory"):
            tap(path + " shows the same answer", near, path=path, low=["ok", 30, 20])
        # What was asked for besides being near (#278)
        asked = []
        p = visit("/find?q=hotel+near+me&has=pool&max=29999", low=["ok", 15, 20])
        p.route("**/api/nearest", lambda r: (asked.append(parse_qs(r.request.post_data)), r.fulfill(json=NEAR)))
        p.click("#near")
        p.wait_for_selector(".n-has button", state="visible", timeout=8000)
        check("the pool and the price come along", bool(asked) and asked[0].get("has") == ["pool"] and asked[0].get("max") == ["29999"], asked)
        check("both show as chosen", p.locator('.n-has [aria-pressed="true"]').all_inner_texts() == ["Swimming pool", "Under ₦30,000"], p.locator(".n-has").inner_text())
        check("neither is in the address with a position", "lat" not in p.url)
        p.click('.n-has [data-has="pool"]')
        p.wait_for_timeout(400)
        check("a tap takes the pool off", len(asked) > 1 and "has" not in asked[-1] and asked[-1].get("max") == ["29999"], asked)
        p.click('.n-has [data-has="wifi"]')
        p.wait_for_timeout(400)
        check("another puts Wi-Fi on", asked[-1].get("has") == ["wifi"], asked)
        none = dict(hotels=[], page=1, more=False, total=0, within=100, area_aware=True, **{"in": dict(name="Delta", url="/directory/Delta", n=212)})
        p.unroute("**/api/nearest")
        p.route("**/api/nearest", lambda r: r.fulfill(json=none))
        p.click('.n-has [data-has="gym"]') if p.locator('.n-has [data-has="gym"]').count() else p.click('.n-has [data-has="parking"]')
        p.wait_for_timeout(400)
        check("nothing like that near: said, and the filters stay", "No hotel near you says it has" in p.inner_text("#nearest") and p.is_visible(".n-has") and p.locator("#nearest .g-card").count() == 0, p.inner_text("#nearest")[:200])
        for w in (320, 360, 390, 768, 1280):
            p.set_viewport_size(dict(width=w, height=844))
            check("%d px: nothing sticks out, chips are big enough" % w, p.evaluate("document.documentElement.scrollWidth<=innerWidth&&[...document.querySelectorAll('.n-has button')].every(b=>b.offsetHeight>=40)"))
        for name, device in {"first visit": {}, "refused before": dict(perm="denied")}.items():
            p = visit(**device)
            p.wait_for_timeout(600)
            check(name + ": nobody is asked", p.evaluate("__calls.length") == 0 and not p.is_visible("#nearest"))
        p = visit(perm="granted", low=["ok", 30, 20])
        p.wait_for_timeout(1500)
        check("permission alone does not request a position", p.evaluate("__calls.length") == 0 and not p.is_visible("#nearest"))
        b.close()
    print("FAILED: %d" % len(failed) if failed else "all good")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
