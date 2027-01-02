#!/usr/bin/env python3
"""Draws the pictures of GHMS-Setup.exe from side.html and the logo (T253).

  python3 deploy/windows/art/draw.py      needs playwright and Chromium

side-N.png fill the left of the first and last page; top-N.png is the mark on
the pages between. Each is made for screens at 100, 150 and 250%.
"""
import os, pathlib
from playwright.sync_api import sync_playwright
here = pathlib.Path(__file__).parent
with sync_playwright() as p:
    chrome = "/usr/bin/google-chrome"
    b = p.chromium.launch(**({"executable_path": chrome} if os.path.exists(chrome) else {}))
    for n, wide in (("100", 202), ("150", 336), ("250", 534)):
        pg = b.new_page(viewport={"width": 267, "height": 511}, device_scale_factor=wide / 267)
        pg.goto((here / "side.html").as_uri()); pg.evaluate("document.fonts.ready")
        pg.wait_for_timeout(200); pg.screenshot(path=here / f"side-{n}.png"); pg.close()
    logo = (here / "../../../internal/cloud/platform_web/logo.svg").resolve().read_text()
    for n, wide in (("100", 58), ("150", 97), ("250", 159)):
        pg = b.new_page(viewport={"width": wide, "height": wide})
        pg.set_content(f"<style>*{{margin:0}}svg{{display:block;width:{wide}px;height:{wide}px;box-sizing:border-box;padding:6%}}</style>{logo}")
        pg.screenshot(path=here / f"top-{n}.png", omit_background=True); pg.close()
    b.close()
