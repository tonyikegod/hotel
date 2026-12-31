#!/usr/bin/env python3
"""The guests' hotel map in a real browser: how fast it answers and what it says (T232).

    HMS_MAPSPEED=20000 HMS_MAPSERVE=localhost:8090 go test -timeout 1h -run TestMapSpeed ./internal/cloud &
    python3 tools/uicheck/map_view.py http://localhost:8090 [folder for pictures] [--times]

The hotels are made up by the test. Never point it at the live site. Times are
on a slowed line (150 ms there and back, 1.6 Mbit/s for files
that the web server packs to a third, which it doesn't here) with a slow phone's
processor. --times only measures, which also works for an older version.
"""
import json
import os
import statistics
import sys
from pathlib import Path
from urllib.parse import urlparse

from playwright.sync_api import sync_playwright

args = [a for a in sys.argv[1:] if not a.startswith("--")]
URL = (args[0] if args else "http://localhost:8090").rstrip("/")
SHOTS = Path(args[1]) if len(args) > 1 else None
if urlparse(URL).hostname not in ("localhost", "127.0.0.1"):
    sys.exit("only a local server")
failed = []


def check(name, ok, info=""):
    print("ok  " if ok else "FAIL", name, "" if ok else info)
    if not ok:
        failed.append(name)


def main():
    with sync_playwright() as pw:
        b = pw.chromium.launch(executable_path=os.getenv("CHROMIUM"))

        def visit(path, w=390, h=844, slow=False, js=True):
            c = b.new_context(viewport={"width": w, "height": h}, service_workers="block", java_script_enabled=js, has_touch=w < 700)
            p = c.new_page()
            p.errors, p.asked = [], []
            p.on("pageerror", lambda e: p.errors.append(str(e)))
            p.on("request", lambda r: p.asked.append(r.url) if "/api/directory/" in r.url else None)
            p.route("**/*", lambda r: r.continue_() if r.request.url.startswith(URL + "/") else r.abort())
            p.goto(URL + path)
            p.wait_for_load_state("networkidle")
            if slow:
                d = c.new_cdp_session(p)
                d.send("Network.enable")
                d.send("Network.emulateNetworkConditions", dict(offline=False, latency=150, downloadThroughput=6e5, uploadThroughput=1e5))
                d.send("Emulation.setCPUThrottlingRate", dict(rate=4))
            return p

        settled = "async()=>{let was,same=0;while(same<6){const n=[...document.querySelectorAll('#map .leaflet-marker-icon')].map(e=>e.title).join();same=n===was?same+1:0;was=n;await new Promise(f=>setTimeout(f,50))}}"
        # from the tap to the first hotel on the map
        opens, small, big = [], [], []
        for _ in range(5):
            p = visit("/directory/Lagos", slow=True)
            opens.append(p.evaluate("""async()=>{const b=document.getElementById('g-map'),t=performance.now();
              b.dispatchEvent(new PointerEvent('pointerdown'));await new Promise(f=>setTimeout(f,80));b.click();
              while(!document.querySelector('#map .leaflet-marker-icon'))await new Promise(f=>requestAnimationFrame(f));return performance.now()-t}"""))
            p.evaluate(settled)
            p.asked.clear()
            for _ in range(3):  # small moves, as a thumb makes them
                p.evaluate("map.panBy([30,-20],{animate:false})")
                p.evaluate(settled)
            small.append(len(p.asked))
            # to a view one step closer: until its own marks are there
            big.append(p.evaluate("""async()=>{const old=[...document.querySelectorAll('#map .leaflet-marker-icon')];const t=performance.now();map.setZoom(map.getZoom()+1);
              while([...document.querySelectorAll('#map .leaflet-marker-icon')].every(e=>old.includes(e)))await new Promise(f=>requestAnimationFrame(f));return performance.now()-t}"""))
            check("no errors", not p.errors, p.errors)
            p.context.close()
        print(json.dumps(dict(open_ms=round(statistics.median(opens)), closer_ms=round(statistics.median(big)), questions_for_3_small_moves=statistics.median(small))))
        if "--times" in sys.argv:
            return

        for w, h in ((320, 640), (390, 844), (768, 1024), (1280, 860)):
            p = visit("/directory/Lagos", w, h)
            p.click("#g-map")
            p.wait_for_selector("#map .leaflet-marker-icon")
            p.evaluate(settled)
            view = [u for u in p.asked if "/view?" in u]
            check(f"{w}: one question opens the map", len(view) == 1, p.asked)
            check(f"{w}: no sideways scroll", p.evaluate("document.documentElement.scrollWidth<=innerWidth"))
            check(f"{w}: a scale in metres", p.locator(".leaflet-control-scale-line").count() == 1)
            if SHOTS:
                p.screenshot(path=SHOTS / f"{w}-map.png", full_page=False)
                p.locator("#g-maps").screenshot(path=SHOTS / f"{w}-map-box.png")
            # an open pin stays open when the map moves a little
            p.evaluate("map.setView([6.6,3.34],15,{animate:false})")
            p.evaluate(settled)
            opened = p.evaluate("""async()=>{const m=[];map.eachLayer(l=>{if(l.getPopup?.()&&l.options.icon?.options.iconUrl)m.push(l)});if(!m[0])return 'no pin';
              m[0].openPopup();await new Promise(f=>setTimeout(f,300));map.panBy([15,10],{animate:false});await new Promise(f=>setTimeout(f,500));return document.querySelector('.leaflet-popup-content')?.innerText||'closed'}""")
            check(f"{w}: an open hotel stays open", "Hotel" in opened, opened)
            streets = p.locator("img.g-street")
            check(f"{w}: street-only pins look different", streets.count() > 0)
            said = p.evaluate("""()=>{let s='';map.eachLayer(l=>{if(!s&&l.options.icon?.options.className==='g-street'){l.openPopup();s=[...document.querySelectorAll('.leaflet-popup-content')].pop().innerText}});return s}""")
            check(f"{w}: and say so", "not the exact building" in said, said)
            # going back to a view asks nothing
            z = p.evaluate("map.getZoom()")
            p.evaluate("z=>map.setView([6.7,3.5],z-2,{animate:false})", z)
            p.evaluate(settled)
            p.asked.clear()
            p.evaluate("z=>map.setView([6.6,3.34],z,{animate:false})", z)
            p.evaluate(settled)
            check(f"{w}: a view seen before asks nothing", not p.asked, p.asked)
            # the hotels closest to a place
            p.fill("#g-place", "palm mark")
            p.wait_for_selector("#g-places button")
            if SHOTS:
                p.locator("#g-maps").screenshot(path=SHOTS / f"{w}-find.png")
            check(f"{w}: places to tap are big enough", p.evaluate("[...document.querySelectorAll('#g-places button,#g-find button')].every(e=>e.offsetHeight>=44)"))
            p.locator("#g-places button").first.click()
            p.wait_for_selector("#g-closest ol li")
            p.evaluate(settled)
            far = p.evaluate("[...document.querySelectorAll('#g-closest span')].map(e=>{const t=e.textContent.replace('about ','');return parseFloat(t)*(t.endsWith('km')?1000:1)})")
            check(f"{w}: the closest first", len(far) > 1 and far == sorted(far), far)
            check(f"{w}: no sideways scroll after", p.evaluate("document.documentElement.scrollWidth<=innerWidth"))
            if SHOTS:
                p.locator("#g-maps").screenshot(path=SHOTS / f"{w}-closest.png")
            p.fill("#g-place", "zzqx nowhere")
            p.locator('#g-places', has_text='don’t know').wait_for()
            # a broken line says so, and the marks that are there stay
            p.route("**/api/directory/**", lambda r: r.abort())
            p.evaluate("map.setView([9.05,7.49],12,{animate:false})")
            p.locator('#hint', has_text='couldn’t load').wait_for()
            p.unroute("**/api/directory/**")
            p.evaluate("map.setView([9.06,7.49],13,{animate:false})")
            p.locator('#hint:empty').wait_for(state='attached')
            check(f"{w}: no errors", not p.errors, p.errors)
            p.context.close()
        p = visit("/directory/Lagos", js=False)
        check("without scripts the list is there and the map box is not", p.locator(".g-card").count() > 5 and not p.locator("#g-maps").is_visible())
        b.close()
    if failed:
        sys.exit(f"{len(failed)} failed")


main()
