#!/usr/bin/env python3
"""Room power, used by an admin, a front desk person and a cleaner, on a phone
and on a computer (#272).

It runs a hotel server of its own with pretend switches (tools/uicheck/fakepower)
and never sends anything to real hardware. Build both first:

    go build -o /tmp/hms ./cmd/hms && go build -o /tmp/fakepower ./tools/uicheck/fakepower
    python3 tools/uicheck/power_governance.py --hms /tmp/hms --fake /tmp/fakepower [--axe axe.min.js] [--shots DIR]
"""
import argparse
import os
import re
import subprocess
import tempfile
import time
import urllib.request

from playwright.sync_api import sync_playwright, expect
from uicheck import free_port
from workday import API, Person, PW

ap = argparse.ArgumentParser()
ap.add_argument("--hms", required=True)
ap.add_argument("--fake", required=True)
ap.add_argument("--axe")
ap.add_argument("--shots")
a = ap.parse_args()
WIDTHS = (1280, 768, 390, 360, 320)
KEY = "0123456789abcdef"

fake = subprocess.Popen([os.path.abspath(a.fake), "-n", "5"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
assert fake.stdout.readline().strip() == "ready"


def switch(what, n):
    fake.stdin.write(f"{what} {n}\n")
    fake.stdin.flush()
    assert fake.stdout.readline().strip() == "done"


def person(browser, base, user, width):
    """Signed in, and told to open the power screen without reloading anything."""
    p = Person(browser, base, user, None, width)
    p.go("power")
    return p


def tile(pg, name):
    return pg.locator(".pw-tile").filter(has=pg.locator("b", has_text=name))


def button(pg, name, exact=True):
    return pg.get_by_role("button", name=name, exact=exact)


def fits(pg, where):
    """Nothing pushes the page sideways, and every button is big enough to tap."""
    assert pg.evaluate("document.documentElement.scrollWidth <= innerWidth + 1"), f"{where}: wider than the screen"
    small = pg.evaluate("[...document.querySelectorAll('.pw button,.pw summary,.pw-opts label')].filter(b=>b.offsetParent&&b.getBoundingClientRect().height<43.5).map(b=>b.textContent.trim())")
    assert not small, f"{where}: too small to tap: {small}"
    if a.axe:
        pg.evaluate(open(a.axe).read())
        bad = pg.evaluate("axe.run(document,{runOnly:['wcag2a','wcag2aa','wcag21aa']}).then(r=>r.violations.map(v=>[v.id,v.nodes.length,v.nodes[0].html.slice(0,200)]))")
        assert not bad, f"{where}: {bad}"
    if a.shots:
        os.makedirs(a.shots, exist_ok=True)
        pg.screenshot(path=f"{a.shots}/{where.replace(' ', '-')}.png", full_page=True)


def check_admin(pg, api, ids, width):
    """A reason is needed, the switch itself confirms, and it can be undone."""
    expect(tile(pg, "101")).to_contain_text("Off")
    fits(pg, f"{width} rooms")
    tile(pg, "101").click()
    expect(pg.get_by_role("dialog", name="Room 101")).to_be_visible()
    button(pg, "Turn on Room 101 AC").click()
    confirm = button(pg, "Turn on now")
    expect(confirm).to_be_disabled()
    pg.get_by_text("Something else", exact=True).click()
    expect(confirm).to_be_disabled()
    pg.get_by_label("Reason (required)").fill("   ")
    expect(confirm).to_be_disabled()
    pg.get_by_label("Reason (required)").fill("Maintenance")
    expect(confirm).to_be_enabled()
    fits(pg, f"{width} why")
    button(pg, "Cancel").click()
    assert next(d for d in api("admin", "GET", "/power") if d["id"] == ids[0])["state"] == "off", "Cancel switched it"
    button(pg, "Turn on Room 101 AC").click()
    pg.get_by_text("Repair work", exact=True).click()
    pg.get_by_text("15 minutes", exact=True).click()
    button(pg, "Turn on now").click()
    expect(pg.get_by_text("Done. The switch says it is on.")).to_be_visible(timeout=10000)
    button(pg, "Done").click()
    expect(pg.get_by_role("dialog", name="Room 101")).to_contain_text("Somebody switched it by hand")
    button(pg, "Let it follow the guest again").click()
    expect(pg.get_by_role("dialog", name="Room 101")).to_contain_text("Power is off", timeout=10000)
    pg.keyboard.press("Escape")
    expect(pg.get_by_role("dialog")).to_have_count(0)
    # Off is never offered for what must stay on.
    tile(pg, "Freezer").click()
    expect(pg.get_by_role("dialog")).to_contain_text("Always stays on")
    expect(button(pg, "Turn off", exact=False)).to_have_count(0)
    pg.keyboard.press("Escape")
    # One that doesn't answer is never called done.
    switch("stop", 3)
    button(pg, "Choose several").click()
    tile(pg, "102").click()
    tile(pg, "103").click()
    fits(pg, f"{width} several")
    button(pg, "Turn on").click()
    pg.get_by_text("Checking the room", exact=True).click()
    button(pg, "Turn on now").click()
    said = pg.get_by_role("dialog")
    expect(said).to_contain_text("1 switch is on. 1 did not confirm", timeout=40000)
    expect(said).to_contain_text("Room 103 AC")
    fits(pg, f"{width} not confirmed")
    switch("start", 3)
    button(pg, "Try again").click()
    expect(said).to_contain_text("Done. The switch says it is on.", timeout=40000)
    button(pg, "Done").click()
    for i in ids[1:3]:
        api("admin", "POST", f"/power/{i}/automatic", {})


def check_roles(pg, width):
    """The permission can be found and given under Roles & permissions."""
    if width <= 600:
        pg.locator(".pick select:visible").select_option(label="Roles & permissions")
    else:
        button(pg, "Roles & permissions").click()
    button(pg, "+ New role").click()
    pg.get_by_label("Find a privilege").locator("visible=true").fill("manual")
    expect(pg.get_by_text("Manually override power (reason required; reported to owner)", exact=True)).to_be_visible()
    assert pg.locator(".drawer input[value='power.override']").is_visible()
    assert not pg.locator(".drawer input[value='booking.manage']").is_visible()
    pg.locator(".drawer").get_by_role("button", name="Close", exact=True).click()


def check_manager(manager, second, api, staff_id, defaults, ids):
    """Given: the control is there after a reload and in a tab that is already
    open. Taken away: it is gone from both, and the server refuses it."""
    give = lambda perms: api("admin", "POST", f"/staff/{staff_id}/permissions", {"perms": perms})
    def controls(pg, n):
        expect(pg.get_by_role("dialog", name="Room 101")).to_be_visible(timeout=20000)
        if n:
            expect(button(pg, "Turn on Room 101 AC")).to_be_visible(timeout=20000)
        else:
            # Power for cleaning is its own permission and stays.
            expect(pg.get_by_role("button", name=re.compile("^Turn (on|off|all on|all off)(?! for cleaning)"))).to_have_count(0, timeout=20000)
            expect(button(pg, "Choose several")).to_have_count(0)
            expect(pg.get_by_text("ask an admin to give you that permission")).to_be_visible()
    def refused():
        for path, body in ((f"/power/{ids[0]}/switch", {"on": True, "reason": "x"}), ("/power/bulk", {"ids": ids, "on": True, "reason": "x"}), (f"/power/{ids[0]}/automatic", {})):
            try:
                api("manager", "POST", path, body)
            except Exception as e:
                assert "permission" in str(e) or "403" in str(e), e
                continue
            raise AssertionError(f"{path} was allowed")
    pg = manager.pg
    for x in (pg, second.pg):
        expect(tile(x, "101")).to_be_visible()
        tile(x, "101").click()
        controls(x, 0)
    refused()
    give(defaults + ["power.override"])
    pg.reload()
    expect(tile(pg, "101")).to_be_visible()  # a reload stays on this screen
    tile(pg, "101").click()
    controls(pg, 1)
    controls(second.pg, 1)  # nobody touched this tab
    give(None)
    pg.reload()
    expect(tile(pg, "101")).to_be_visible()
    tile(pg, "101").click()
    controls(pg, 0)
    controls(second.pg, 0)
    refused()


def check_cleaner(pg, width):
    tile(pg, "102").click()
    expect(button(pg, "Turn off", exact=False)).to_have_count(0)
    button(pg, "Turn on for cleaning").click()
    expect(button(pg, "I have finished")).to_be_visible(timeout=10000)
    expect(pg.get_by_role("dialog")).to_contain_text("is cleaning. The power goes off by itself at")
    fits(pg, f"{width} cleaning")
    button(pg, "More time").click()
    expect(button(pg, "More time")).to_be_enabled(timeout=10000)
    button(pg, "I have finished").click()
    expect(button(pg, "Turn on for cleaning")).to_be_visible(timeout=10000)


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
            ids = []
            for n, number in enumerate(("101", "102", "103"), 1):
                r = api("admin", "POST", "/rooms", {"number": number, "room_type_id": rt["id"], "active": True})
                ids.append(api("admin", "POST", "/power", {"name": f"Room {number} AC", "room_id": r["id"], "device_id": f"fake{n}",
                    "local_key": KEY, "ip": f"127.0.1.{n}", "version": "3.5", "auto": True})["id"])
            switch("on", 4)
            freezer = api("admin", "POST", "/power", {"name": "Freezer", "device_id": "fake4", "local_key": KEY, "ip": "127.0.1.4", "version": "3.5"})
            people = {}
            for user, name, role in (("manager", "Power Manager", "frontdesk"), ("bisi", "Bisi Ade", "housekeeping")):
                people[user] = api("admin", "POST", "/staff", {"username": user, "full_name": name, "password": "first-" + PW, "role": role})["id"]
                api.t[user] = api("", "POST", "/auth/login", {"username": user, "password": "first-" + PW})["token"]
                api(user, "POST", "/auth/password", {"current": "first-" + PW, "new": PW})
                api.login(user)
            staff_id = people["manager"]
            defaults = api("admin", "GET", "/permissions")["defaults"]["frontdesk"]
            with sync_playwright() as p:
                browser = p.chromium.launch()
                for width in WIDTHS:
                    api("admin", "POST", f"/staff/{staff_id}/permissions", {"perms": None})
                    for i in ids + [freezer["id"]]:
                        api("admin", "POST", f"/power/{i}/check", {})
                    team = [person(browser, base, u, width) for u in ("admin", "manager", "manager", "bisi")]
                    admin, manager, second, cleaner = team
                    try:
                        check_admin(admin.pg, api, ids, width)
                        admin.go("setup")
                        check_roles(admin.pg, width)
                        check_manager(manager, second, api, staff_id, defaults, ids)
                        check_cleaner(cleaner.pg, width)
                        for x in team:
                            fits(x.pg, f"{width} {x.user} at the end")
                            assert not x.errs, (x.user, x.errs)
                        print(f"Power governance browser: {width}px passed", flush=True)
                    finally:
                        for x in team:
                            x.pg.context.close()
                browser.close()
        finally:
            srv.terminate()
            srv.wait(timeout=10)
            fake.kill()
