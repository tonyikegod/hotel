"""Offline synthetic smoke test. python tools/uicheck/trip_search.py ./hms [shots]"""
import os
import secrets
import subprocess
import sys
import tempfile
import time
import urllib.request
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import sync_playwright
from uicheck import free_port


def run(b, base, shots):
    errors = []
    for w in (320, 390, 768, 1280):
        p = b.new_page(viewport={"width": w, "height": 740 if w < 768 else 900})
        p.set_default_timeout(12000)
        p.on("pageerror", lambda e: errors.append(str(e)))
        p.add_init_script("""window.geoCalls=0;
          navigator.geolocation.getCurrentPosition=(ok,no)=>{geoCalls++;no({code:1})}""")
        p.route("**/*", lambda r: r.continue_() if r.request.url.startswith(base + "/") else r.abort())

        def shot(name):
            if shots:
                p.screenshot(path=shots / f"{w}-{name}.png")
            assert p.evaluate('document.documentElement.scrollWidth<=innerWidth')
            assert not errors, errors

        p.goto(base + "/")
        p.wait_for_selector("form.trip-ready")
        p.wait_for_timeout(800)
        shot("home")
        assert p.evaluate("geoCalls") == 0
        p.click("#near")
        p.wait_for_selector(".n-help")
        assert p.locator("input[name=q]").count() == 1
        p.get_by_text("Type a place", exact=True).click()
        p.fill("input[name=q]", "Ikeja")
        p.click(".trip-more")
        p.get_by_text("Tomorrow", exact=True).click()
        assert p.get_by_role("button", name="Remove a night").is_disabled()
        p.get_by_role("button", name="Add a night").click()
        assert p.inner_text(".stay-length strong") == "2"
        p.get_by_role("button", name="Increase rooms").click()
        p.click(".stay-done")
        assert "at least one adult" in p.inner_text(".stay-error")
        p.get_by_role("button", name="Decrease rooms").click()
        p.get_by_role("button", name="Increase adults").click()
        p.get_by_role("button", name="Increase children").click()
        assert p.locator('[aria-label="Decrease rooms"]').is_disabled()
        shot("dates")
        assert p.evaluate("""[...document.querySelectorAll('dialog button')].filter(e=>e.offsetWidth)
          .every(e=>e.offsetHeight>=44 && e.getBoundingClientRect().right<=innerWidth)""")
        p.get_by_text("Done", exact=True).click()
        p.click(".trip-more")
        p.get_by_text("Clear dates", exact=True).click()
        p.keyboard.press("Escape")
        p.wait_for_selector('.trip-more[aria-expanded="false"]')
        assert p.input_value("[name=check_in]")
        p.click('form.trip > button:not([type])')
        p.wait_for_selector("form.sbar.trip-ready")
        q = parse_qs(urlsplit(p.url).query)
        assert q["adults"] == ["2"] and q["children"] == ["1"] and q["check_in"] < q["check_out"]
        shot("results")
        p.click(".sbar-more")
        p.fill('input[name=adults]', '21')
        p.click(".stay-done")
        assert p.inner_text(".stay-error")
        p.fill('input[name=adults]', '2')
        p.click(".stay-done")
        p.locator(".stay-filters button").first.click()
        p.wait_for_url("**/*has=power*")
        assert p.locator(".stay-filters button").first.get_attribute("aria-pressed") == "true"
        p.goto(base + "/find?q=Hotels+in+Enugu+with+a+pool+under+50k+tonight")
        data = parse_qs(urlsplit(p.url).query)
        assert data["has"] == ["pool"] and data["max"] == ["49999"] and data["q"] == ["Enugu"]
        shot("budget")
        p.click(".stay-retry")
        p.wait_for_selector("form.trip-ready")
        retry = parse_qs(urlsplit(p.url).query)
        assert not ({"max", "has"} & retry.keys())
        assert all(retry[k] == data[k] for k in ("q", "check_in", "check_out"))
        # A town choice by keyboard must preserve the exact state and trip.
        p.route("**/api/suggest?*", lambda r: r.fulfill(json=[
            {"name": "Ikeja", "url": "/directory/Lagos/Ikeja", "kind": "town", "where": "Lagos"}]))
        p.fill("input[name=q]", "Ike")
        p.wait_for_selector(".sug a")
        p.keyboard.press("ArrowDown")
        p.keyboard.press("Enter")
        p.wait_for_url("**/*city=Ikeja*")
        chosen = parse_qs(urlsplit(p.url).query)
        assert chosen["state"] == ["Lagos"] and chosen["check_in"] == data["check_in"]
        p.wait_for_selector(".stay-place")
        shot("selected")
        p.get_by_role("button", name="Change place").click()
        assert p.evaluate("document.activeElement.name") == "q"
        assert not p.input_value("[name=city]") and not p.input_value("[name=state]")
        assert p.input_value("[name=check_in]") == data["check_in"][0]
        p.fill("input[name=q]", "Enugu")
        p.keyboard.press("Enter")
        p.wait_for_url("**/*q=Enugu*")
        assert "city" not in parse_qs(urlsplit(p.url).query)
        p.goto(base + "/find?q=Ikeja&adults=1&rooms=2")
        p.click(".edit-guests")
        assert p.locator(".stay-picker").is_visible()
        p.get_by_role("button", name="Increase adults").click()
        p.click(".stay-done")
        assert "2 adults" in p.inner_text(".sbar-more")
        p.close()
        print(w, "passed", flush=True)
    p = b.new_page(java_script_enabled=False)
    for suffix in ("/", "/find"):
        p.goto(base + suffix)
        assert p.locator("input[name=check_in]").is_visible()
        assert p.locator("input[name=rooms]").is_visible()
    p.close()
    print("No-JavaScript fallback passed")


if __name__ == "__main__":
    shots = Path(sys.argv[2]) if len(sys.argv) > 2 else None
    if shots:
        shots.mkdir(exist_ok=True, parents=True)
    port = free_port()
    base = f"http://127.0.0.1:{port}"
    with tempfile.TemporaryDirectory() as d:
        server = subprocess.Popen([sys.argv[1], "cloud", "-data", d, "-listen", f"127.0.0.1:{port}",
                                   "-domain", "localhost", "-public-url", base, "-backup-dir", "off"],
                                  env=dict(os.environ, HMS_SECRET=secrets.token_hex(32), HMS_DIRECTORY="1"),
                                  stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            net = urllib.request.build_opener(urllib.request.ProxyHandler({}))
            for _ in range(100):
                try:
                    net.open(base + "/", timeout=3).close()
                    break
                except OSError:
                    time.sleep(.15)
            with sync_playwright() as pw:
                browser = pw.chromium.launch(executable_path=os.getenv("CHROMIUM"))
                run(browser, base, shots)
                browser.close()
        finally:
            server.terminate()
            server.wait()
