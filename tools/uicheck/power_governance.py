#!/usr/bin/env python3
"""Test actual GHMS staff privilege and power screens on desktop and phone.

Uses a disposable edge server and never sends a switch command to hardware.
"""
import argparse
import os
import subprocess
import tempfile
import time
import urllib.request

from playwright.sync_api import sync_playwright, expect
from uicheck import free_port
from workday import API, Person, PW

ap = argparse.ArgumentParser()
ap.add_argument("--hms", required=True)
a = ap.parse_args()

with tempfile.TemporaryDirectory() as directory:
    port = free_port()
    base = f"http://127.0.0.1:{port}"
    with open(os.path.join(directory, "server.log"), "w") as log:
        srv = subprocess.Popen(
            [os.path.abspath(a.hms), "edge", "-data", directory,
             "-listen", f"127.0.0.1:{port}", "-admin-password", PW],
            stdout=log, stderr=subprocess.STDOUT,
        )
        try:
            for _ in range(150):
                try:
                    urllib.request.build_opener(urllib.request.ProxyHandler({})).open(base + "/", timeout=1)
                    break
                except Exception:
                    time.sleep(.1)
            api = API(base)
            api.login("admin")
            rt = api("admin", "POST", "/room-types", {"name": "Standard", "rate_kobo": 2500000})
            r = api("admin", "POST", "/rooms", {"number": "101", "room_type_id": rt["id"], "active": True})
            api("admin", "POST", "/power", {"name": "Room 101 AC", "room_id": r["id"], "device_id": "demo-switch",
                "local_key": "0123456789abcdef", "ip": "127.0.0.1", "version": "3.5", "auto": False})
            staff = api("admin", "POST", "/staff", {"username": "manager", "full_name": "Power Manager", "password": "first-" + PW, "role": "frontdesk"})
            api.t["manager"] = api("", "POST", "/auth/login", {"username": "manager", "password": "first-" + PW})["token"]
            api("manager", "POST", "/auth/password", {"current": "first-" + PW, "new": PW})
            api.login("manager")
            staff_id = staff["id"]
            defaults = api("admin", "GET", "/permissions")["defaults"]["frontdesk"]
            with sync_playwright() as p:
                browser = p.chromium.launch()
                for width in (1280, 390):
                    api("admin", "POST", f"/staff/{staff_id}/permissions", {"perms": None})
                    admin = Person(browser, base, "admin", None, width)
                    manager = Person(browser, base, "manager", None, width)
                    try:
                        admin.go("power")
                        expect(admin.pg.get_by_role("button", name="On", exact=True)).to_be_visible()
                        admin.pg.get_by_role("button", name="On", exact=True).click()
                        expect(admin.pg.get_by_role("button", name="Confirm switch")).to_be_disabled()
                        admin.pg.get_by_label("Reason (required)").fill("Maintenance")
                        expect(admin.pg.get_by_role("button", name="Confirm switch")).to_be_enabled()
                        admin.pg.get_by_role("button", name="Cancel", exact=True).click()
                        admin.go("setup")
                        if width <= 600:
                            admin.pg.locator(".pick select:visible").select_option(label="Roles & permissions")
                        else:
                            admin.pg.get_by_role("button", name="Roles & permissions", exact=True).click()
                        admin.pg.get_by_role("button", name="+ New role", exact=True).click()
                        admin.pg.get_by_label("Find a privilege").locator("visible=true").fill("manual")
                        expect(admin.pg.get_by_text("Manually override power (reason required; reported to owner)", exact=True)).to_be_visible()
                        assert admin.pg.locator(".drawer input[value='power.override']").is_visible()
                        assert not admin.pg.locator(".drawer input[value='booking.manage']").is_visible()
                        admin.pg.locator(".drawer").get_by_role("button", name="Close", exact=True).click()
                        manager.go("power")
                        expect(manager.pg.locator("td.title span:visible").filter(has_text="Room 101 AC")).to_be_visible()
                        expect(manager.pg.get_by_role("button", name="On", exact=True)).to_have_count(0)
                        api("admin", "POST", f"/staff/{staff_id}/permissions", {"perms": defaults + ["power.override"]})
                        manager.pg.reload()
                        expect(manager.pg.get_by_role("button", name="On", exact=True)).to_be_visible()
                        api("admin", "POST", f"/staff/{staff_id}/permissions", {"perms": None})
                        manager.pg.reload()
                        expect(manager.pg.locator("td.title span:visible").filter(has_text="Room 101 AC")).to_be_visible()
                        expect(manager.pg.get_by_role("button", name="On", exact=True)).to_have_count(0)
                        for page in (admin.pg, manager.pg):
                            assert page.evaluate("document.documentElement.scrollWidth <= innerWidth + 1")
                        assert not admin.errs and not manager.errs, (admin.errs, manager.errs)
                        print(f"Power governance browser: {width}px passed")
                    finally:
                        admin.pg.context.close()
                        manager.pg.context.close()
                browser.close()
        finally:
            srv.terminate()
            srv.wait(timeout=10)
