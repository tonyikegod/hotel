#!/usr/bin/env python3
"""guest_doors: nothing moves while a page loads, and the five buttons at the
foot of a phone, less data and stored pages do what they say (T238).

  HMS_MAPSPEED=20000 HMS_MAPSERVE=localhost:8090 go test -timeout 1h -run TestMapSpeed ./internal/cloud &
  python3 tools/uicheck/guest_doors.py http://localhost:8090 [shots]

Made-up hotels only, never ghms.ng (dev only).
"""
import os, sys
from playwright.sync_api import sync_playwright

base, out = sys.argv[1].rstrip("/"), sys.argv[2] if len(sys.argv) > 2 else ""
bad = []


def check(what, ok, got=""):
    print(("  ok    " if ok else "  WRONG ") + what + (f": {got}" if got != "" else ""))
    if not ok: bad.append(what)


SHIFTS = """window.moved=[];new PerformanceObserver(l=>{for(const e of l.getEntries())moved.push([e.value,
 e.sources.map(s=>s.node&&(s.node.id||s.node.className||s.node.nodeName)).slice(0,3)])}).observe({type:'layout-shift',buffered:true})"""


def still(b):
    """A slow line and a slow phone: how far things jump. The target is 0.05."""
    for w, h in ((360, 740), (412, 823), (1280, 900)):
        for u in ("/", "/find", "/find?q=hotels+in+lagos", "/find?q=lagos&check_in=2030-02-01&check_out=2030-02-03&adults=2", "/directory", "/directory/Lagos", "/directory/hotel/5/x", "/saved"):
            c = b.new_context(viewport={"width": w, "height": h}, is_mobile=w < 800, has_touch=w < 800); g = c.new_page()
            cd = c.new_cdp_session(g)
            cd.send("Network.emulateNetworkConditions", {"offline": False, "latency": 150, "downloadThroughput": 200000, "uploadThroughput": 90000})
            cd.send("Emulation.setCPUThrottlingRate", {"rate": 4})
            g.add_init_script(SHIFTS); g.goto(base + u, wait_until="load"); g.wait_for_timeout(700)
            got = g.evaluate("moved"); total = sum(x[0] for x in got)
            check(f"{w} px {u[:32]} stays still", total < .05, f"{total:.3f}" + (f" {got}" if total >= .05 else "")); c.close()


def taps(b):
    c = b.new_context(viewport={"width": 360, "height": 740}, is_mobile=True, has_touch=True, device_scale_factor=2); g = c.new_page(); errs = []
    g.on("pageerror", lambda e: errs.append(str(e)))
    here = lambda: g.evaluate("[...document.querySelectorAll('.tabs [aria-current]')].map(a=>a.textContent)")
    shot = lambda n: out and g.screenshot(path=os.path.join(out, n + ".png"))
    g.goto(base + "/"); check("Home is marked", here() == ["Home"])
    g.tap("#map-tab"); g.wait_for_selector("#map .leaflet-marker-icon"); check("Map opens the map and is marked", here() == ["Map"])
    z = g.locator(".leaflet-control-zoom-in").bounding_box(); check("the map's buttons fit a thumb", z["width"] >= 44 and z["height"] >= 44)
    g.wait_for_timeout(500); shot("map")
    g.tap(".tabs a:has-text('Explore')"); g.wait_for_url("**/find"); check("Explore is marked", here() == ["Explore"])
    g.tap("#more-tab"); check("Account opens the menu", g.locator(".menu-panel").is_visible()); g.wait_for_timeout(200); shot("account"); g.keyboard.press("Escape")
    g.fill("input[name=q]", "lagos"); g.keyboard.press("Enter"); g.wait_for_url("**/find?*"); g.wait_for_timeout(500); shot("find")
    g.tap(".sbar-more"); g.tap("text=Tonight"); g.tap(".stay-done"); check("the line of dates follows", "Any dates" not in g.inner_text(".sbar-more"))
    g.locator("[data-has=wifi]").tap(); g.wait_for_url("**has=wifi**"); check("a quick filter stays pressed", g.locator("[data-has=wifi]").get_attribute("aria-pressed") == "true")
    g.goto(base + "/directory/Lagos"); g.wait_for_timeout(800)
    g.evaluate("localStorage.setItem('saved',JSON.stringify([{title:'My hotel',path:'/directory/hotel/5/x',where:'Ilorin'}]))")
    g.goto(base + "/saved"); g.wait_for_timeout(900); g.locator("#device").scroll_into_view_if_needed(); shot("saved")
    check("the panel can be read", g.evaluate("getComputedStyle(el('device')).backgroundColor") == "rgb(255, 255, 255)")
    check("says what is kept", "No pages" not in g.inner_text("#device-kept"), g.inner_text("#device-kept"))
    g.locator("#device-clear").tap(); g.wait_for_selector("text=Cleared."); check("clears it", "No pages" in g.inner_text("#device-kept"))
    check("but not the saved hotels", "My hotel" in g.evaluate("localStorage.getItem('saved')"))
    g.locator("#lite").tap(); g.wait_for_selector("text=now use less data")
    g.goto(base + "/directory/hotel/5/x"); g.wait_for_timeout(600); check("less data: the map waits", g.evaluate("!window.L") and not g.locator("#map").is_visible())
    g.locator(".map-ask").tap(); g.wait_for_selector("#map .leaflet-marker-icon"); check("and comes when asked", g.locator("#map").is_visible())
    g.goto(base + "/"); check("less data: no big pictures", g.locator(".dest img").count() == 0)
    g.goto(base + "/saved"); g.locator("#lite").tap(); g.wait_for_selector("text=again."); g.goto(base + "/"); check("and back", g.locator(".dest img").count() > 0)
    g.goto(base + "/hotels/nowhere"); g.fill("input[name=q]", "palm"); g.keyboard.press("Enter"); g.wait_for_url("**/find?q=palm"); check("Page not found has a search that works", True)
    check("no script errors", not errs, errs or ""); c.close()
    c = b.new_context(viewport={"width": 360, "height": 740}); g = c.new_page(); g.route("**/near.js", lambda r: r.abort()); g.goto(base + "/find?q=lagos")
    g.locator(".sbar-more").click(); g.locator("#f input[name=check_in]").fill("2030-03-01"); check("a lost script file: dates can still be typed", g.locator("#f input[name=check_out]").is_visible()); c.close()
    c = b.new_context(viewport={"width": 360, "height": 740}, java_script_enabled=False); g = c.new_page(); g.goto(base + "/find?q=lagos")
    check("no JavaScript: every field shows", g.locator("#f input[name=check_in]").is_visible() and g.locator("#f input[name=rooms]").is_visible() and not g.locator(".sbar-more").is_visible()); c.close()


with sync_playwright() as p:
    b = p.chromium.launch(); still(b); taps(b); b.close()
print(f"\n{len(bad)} wrong"); sys.exit(bool(bad))
