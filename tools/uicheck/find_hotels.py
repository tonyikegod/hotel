#!/usr/bin/env python3
"""find_hotels: searches ghms.ng's pages as a guest does (T187), with a
made-up directory in a temporary folder. Never the real one (dev only).

  python3 tools/uicheck/find_hotels.py --hms ./hms [--shots DIR]
"""
import argparse, os, secrets, shutil, sqlite3, subprocess, sys, tempfile, time, urllib.request
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from uicheck import free_port

HOTELS = [  # name, state, town, address, facilities, thin
    ("Eko Hotel", "Lagos", "Victoria Island", "1415 Adetokunbo Ademola Street, Victoria Island", 0b1111, 1),
    ("Eko Premier Hotel", "Ogun", "Abeokuta", "Oju Iroko-Idiriko, Ipokia", 0, 5),
    ("Carlcon Hotels Limited", "Cross River", "Calabar", "Plot 57 Army Jetty Road, Ekorinim", 0, 3),
    ("Aba Crystal Park Hotel", "Abia", "Aba", "Crystal Park Avenue, 156 Port Harcourt Road", 0b0100, 3),
    ("Binez Hotels", "Abia", "Aba", "5 / 11 Nwogu Street, Umungasi", 0b0011, 4),
    ("Abats Lodge", "Benue", "Makurdi", "Behind Madugu Street, Ankpa Quarters G.R.A", 0, 2),
    ("Blue Ribbon Suites Ltd", "Rivers", "Port Harcourt", "304 Aba Road, Rumuokwurusi", 0b1001, 2),
    ("Dannic Hotels Enugu", "Enugu", "Enugu", "3 Edem Close, New Haven", 0b1010, 2),
    ("Bayview Resorts and Hotels", "Enugu", "Enugu", "3 Ezillo Street, Independence Layout", 0b0001, 2),
    ("Easton Hill Continental", "Enugu", "Enugu", "18 Umuoji Street, Independence Layout", 0b1010, 3),
    ("Royal Hotel", "Oyo", "Ibadan", "2 Bashorun Road", 0b0101, 2), ("Royal Hotels", "Kano", "Kano", "8 Zoo Road", 0, 4), ("Royal Hotel Annex", "Abia", "Umuahia", "Aba Road", 0, 6),
    ("River Idah Hotel", "Kogi", "Idah", "1 Ega Road", 0, 4), ("Quiet Corner Lodge", "Edo", "Idah", "7 Market Road", 0, 4),
    ("A Very Long Name International Luxury Hotel, Apartments and Event Centre Limited", "Lagos", "Ikeja", "Block 12b, Plot 7, Oluwaseun Adebayo-Ogunlesi Crescent, off Allen Avenue", 0b111111111, 1),
]
bad = []


def check(what, ok, got=""):
    print(("  ok    " if ok else "  WRONG ") + what + ("" if ok else f": {got}"))
    if not ok: bad.append(what)


def main():
    ap = argparse.ArgumentParser(); ap.add_argument("--hms", default="./hms"); ap.add_argument("--shots", default=""); a = ap.parse_args()
    from playwright.sync_api import sync_playwright
    tmp, port = tempfile.mkdtemp(prefix="find-"), free_port(); base = f"http://127.0.0.1:{port}"
    env = dict(os.environ, HMS_SECRET=secrets.token_hex(32), HMS_DIRECTORY="1")
    proc = subprocess.Popen([a.hms, "cloud", "-data", tmp, "-listen", f"127.0.0.1:{port}", "-domain", "localhost", "-public-url", base, "-backup-dir", "off"], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    net = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    try:
        for _ in range(100):
            try: net.open(base + "/find", timeout=5).read(); break
            except OSError: time.sleep(.2)
        db = sqlite3.connect(os.path.join(tmp, "guide", "guide.db"), timeout=10)
        for i, (name, state, town, addr, has, thin) in enumerate(HOTELS, 1):
            key = " ".join("".join(c if c.isalnum() else " " for c in name.lower()).split())
            db.execute("INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,facilities,thin,phone,created_at,updated_at) VALUES(?,'t',?,?,?,?,?,?,1,'',0,'published',?,?,?,'x','x')", (i, str(i), name, key, state, town, addr, has, thin, "+2348030000%03d" % i))
        db.execute("UPDATE meta SET v=v+1 WHERE k='rev'"); db.commit(); db.close()
        with sync_playwright() as p:
            b = p.chromium.launch()
            def page(w, js=True):
                c = b.new_context(viewport={"width": w, "height": 900 if w > 500 else 800}, java_script_enabled=js); x = c.new_page(); x.errors = []
                x.on("pageerror", lambda e: x.errors.append(str(e))); return x
            names = lambda x: [t.strip() for t in x.locator(".guide .g-card h2").all_inner_texts()]
            pg = page(1280)
            def ask(q, extra=""):
                pg.goto(base + "/find"); pg.fill("#f input[name=q]", q); pg.press("#f input[name=q]", "Enter"); pg.wait_for_load_state()
                return names(pg)
            def shot(n, x=None):
                if a.shots: os.makedirs(a.shots, exist_ok=True); (x or pg).screenshot(path=os.path.join(a.shots, n + ".png"))
            got = ask("hotels in Aba"); check("Aba is Aba, not Aba Road or Abats", sorted(got) == ["Aba Crystal Park Hotel", "Binez Hotels"], got)
            check("the page says how it was read", "Hotels in Aba, Abia" in pg.inner_text("#results")); shot("place-1280")
            got = ask("Eko Hotel"); check("the exact name first, no Ekorinim", got == ["Eko Hotel", "Eko Premier Hotel"], got)
            got = ask("hotels with swimming pool in Enugu"); check("a facility in words", sorted(got) == ["Dannic Hotels Enugu", "Easton Hill Continental"], got)
            check("and how many don't say", "1 more hotel here doesn’t say" in pg.inner_text("#results")); shot("facility-1280")
            got = ask("royal hotel"); check("a shared name", got[:2] == ["Royal Hotel", "Royal Hotels"], got)
            check("offers the places", "Which one?" in pg.inner_text(".which"), ""); shot("shared-1280")
            pg.locator(".which a", has_text="Kano").click(); pg.wait_for_load_state(); check("choosing one", names(pg) == ["Royal Hotels"], names(pg))
            ask("hotels in idah"); check("two towns, one name", pg.locator(".which a").count() == 2, pg.locator(".which a").count())
            ask("hotels in lagos kano"); check("two places: asked, nothing guessed", pg.locator(".which a").count() == 2 and not names(pg) and "Check the spelling" not in pg.inner_text("#results"), pg.inner_text("#results"))
            pg.goto(base + "/find?q=hotels+in+aba&state=Kano"); check("the filter is never overruled", "Two different places" in pg.inner_text("#results") and not names(pg)); shot("clash-1280")
            pg.locator("a", has_text="Search Aba").click(); pg.wait_for_load_state(); check("one tap puts it right", len(names(pg)) == 2, names(pg))
            ask("hotels in port harcort"); check("a slip in a town", "port harcourt" in pg.inner_text("#results") and names(pg) == ["Blue Ribbon Suites Ltd"], names(pg))
            ask("eko hotel kano"); check("not there: said so", "Nothing for “eko” in Kano State" in pg.inner_text("#results"), pg.inner_text("#results")[:200])
            ask("hotels near me"); check("near me points at the button", "tap “Use my location”" in pg.inner_text("#results"), pg.inner_text("#results")[:200])
            ask("zzqqxx"); check("nothing: the old advice", "Check the spelling" in pg.inner_text("#results"))
            # a whole sentence (T210)
            ask("abeg hotel wey get pool for enugu this weekend for 2 under 30k"); u = pg.url
            check("a sentence fills in the form", all(k in u for k in ("max=29999", "adults=2", "check_in=", "check_out=")) and pg.input_value("#f input[name=check_in]") != "", u)
            check("no price known: said so, hotels still shown", "We don’t know these hotels’ prices" in pg.inner_text("#results") and len(names(pg)) == 2, names(pg)); check("each says why", "Said to have a swimming pool" in pg.locator(".why").first.inner_text(), pg.locator(".why").count()); shot("sentence-1280")
            pg.locator(".ons a", has_text="Under ₦30,000").click(); pg.wait_for_load_state(); check("a part can be taken off again, the rest stays", "max=" not in pg.url and "adults=2" in pg.url, pg.url)
            pg.go_back(); check("Back brings it back", "max=29999" in pg.url and pg.input_value("input[name=max]") == "29999", pg.url)
            ask("hotels in aba for 3 nights"); check("no day said: none made up", "check_in=20" not in pg.url and "You said 3 nights" in pg.inner_text("#results"), pg.url)
            check("the words typed stay in the box", pg.input_value("#f input[name=q]") == "hotels in aba for 3 nights", pg.input_value("#f input[name=q]"))
            ask("idah lagos"); check("a town in the wrong state is put right", "Which one?" in pg.inner_text("#results") or "is in" in pg.inner_text("#results"), pg.inner_text("#results")[:200])
            ask("bendel state hotels"); check("an old state", "now two states" in pg.inner_text("#results")); ask("hotels in aba with spa"); check("nobody recorded a spa", "don’t say whether they have a spa" in pg.inner_text("#results") and len(names(pg)) == 2, names(pg))
            ask("ikeja"); check("no rating or price filter while no hotel has one", pg.locator("[name=rating]").count() == 0 and pg.locator("[name=max]").count() == 0)
            # T224: a map of the place, plain words, something to do next
            ask("hotels in enugu"); pg.click("#g-map"); pg.wait_for_selector(".g-maps .leaflet-marker-icon"); check("a map of the place", pg.inner_text("#g-map") == "Hide map"); shot("map-1280")
            check("plain words", "Directory listing" not in pg.inner_text("#results") and "Call to book" in pg.inner_text("#results"))
            ask("dannic hotels enugu"); pg.click(".guide .g-card h2 a"); pg.wait_for_load_state(); check("a hotel says how to book it", "Call to ask for a room" in pg.inner_text("aside[aria-label='Contact this hotel']")); pg.errors.clear()
            # suggestions, by keyboard
            pg.goto(base + "/"); pg.locator("input[name=q]").first.click(); pg.keyboard.type("eko h", delay=40); pg.wait_for_selector(".sug a")
            pg.keyboard.press("ArrowDown"); check("suggestions by keyboard", pg.locator(".sug [aria-selected=true]").inner_text().startswith("Eko Hotel")); shot("suggest-1280")
            pg.keyboard.press("Escape"); check("Escape closes them", pg.locator(".sug").count() == 0)
            pg.keyboard.press("Control+a"); pg.keyboard.type("port harcort", delay=30); pg.wait_for_selector(".sug a"); check("a slip is offered right", "Port Harcourt" in pg.locator(".sug").inner_text(), pg.locator(".sug").inner_text())
            check("no script errors", not pg.errors, pg.errors)
            # T248: on a phone a hotel's page has one row of buttons at the bottom,
            # not two, and a Back button that stays and goes back to the list.
            db = sqlite3.connect(os.path.join(tmp, "guide", "guide.db"), timeout=10)
            db.execute("UPDATE hotels SET phone='' WHERE name='Binez Hotels'"); db.execute("UPDATE hotels SET phone='+2348031234567' WHERE name='Aba Crystal Park Hotel'"); db.execute("UPDATE meta SET v=v+1 WHERE k='rev'"); db.commit(); db.close()
            for w, h in ((390, 740), (360, 640), (320, 568), (740, 360)):
                for name, label in (("Binez Hotels", "Contact the hotel"), ("Aba Crystal Park Hotel", "Call 08031234567")):
                    m = page(w); m.set_viewport_size({"width": w, "height": h}); t = f"{w}x{h} {label}: "
                    m.goto(base + "/directory/Abia/Aba"); m.evaluate("scrollTo(0, 120)"); m.locator(".g-card h2 a", has_text=name).click(); m.wait_for_selector(".stick"); m.wait_for_load_state()
                    shot(f"hotel-{w}-{label.split()[0]}", m)
                    m.evaluate("scrollTo(0, 400)"); m.wait_for_timeout(150)
                    check(t + "no footer tabs, top bar scrolled away", not m.locator(".tabs").is_visible() and m.evaluate("document.querySelector('header').getBoundingClientRect().bottom<=0"))
                    bar = m.locator(".stick").bounding_box(); check(t + "one slim row at the bottom", bar["height"] <= 72 and abs(bar["y"] + bar["height"] - h) < 2, bar)
                    check(t + "the words", label in m.inner_text(".stick"), m.inner_text(".stick"))
                    check(t + "nothing cut off", m.evaluate("[...document.querySelectorAll('.stick .btn')].every(b=>b.scrollWidth<=b.clientWidth&&b.getBoundingClientRect().height>=44)&&document.documentElement.scrollWidth<=innerWidth"))
                    if name == "Binez Hotels": check(t + "opens Google Maps", m.locator(".stick .btn").last.get_attribute("href").startswith("https://www.google.com/maps/search/"))
                    k = m.locator(".g-back").bounding_box(); check(t + "Back stays, big enough", k["y"] >= 0 and k["y"] < 30 and k["width"] >= 44, k); shot(f"hotel-{w}-{label.split()[0]}-down", m)
                    m.locator(".stick .btn").first.click(); m.wait_for_timeout(200); m.locator(".g-back").click(); m.wait_for_url("**/directory/Abia/Aba", timeout=5000)
                    check(t + "Back leaves the page at once, also after a step inside it", names(m) != [] and m.locator(".tabs").is_visible()); check(t + "no script errors", not m.errors, m.errors)
                    m.context.close()
            m = page(390, js=False); m.goto(base + "/directory/Abia/Aba"); m.locator(".g-card h2 a", has_text="Binez").click(); m.wait_for_selector(".g-back"); m.locator(".g-back").click(); m.wait_for_load_state(); check("Back without scripts goes to the list of the place", m.url.endswith("/directory/Abia"), m.url)
            m = page(1280); m.goto(base + "/directory/Abia/Aba"); m.locator(".g-card h2 a", has_text="Binez").click(); m.wait_for_selector(".hotel"); check("a computer is as it was", not m.locator(".g-back").is_visible() and not m.locator(".stick").is_visible() and m.locator("header").is_visible()); shot("hotel-1280", m)
            # widths, and without scripts
            for w in (320, 360, 390, 412, 768, 1280, 1920):
                x = page(w)
                for n, u in (("place", "/find?q=hotels+with+pool+in+enugu"), ("shared", "/find?q=royal+hotel"), ("clash", "/find?q=hotels+in+aba&state=Kano"), ("long", "/find?q=ikeja"), ("dir", "/directory?q=royal+hotel"), ("sentence", "/find?q=hotels+with+pool+in+enugu+this+weekend+for+2+under+30k"), ("odd", "/find?q=hotels+in+aba+with+spa+for+3+nights+under+20")):
                    x.goto(base + u); over = x.evaluate("document.documentElement.scrollWidth-innerWidth")
                    small = x.evaluate("[...document.querySelectorAll('.which a,.none .btn')].filter(e=>e.offsetParent&&e.getBoundingClientRect().height<43).length")
                    if over > 0 or small: check(f"{n} at {w}px", False, (over, small))
                    if w == 390: shot(f"{n}-390", x)
                x.context.close()
            axe = os.getenv("HMS_AXE") # the WCAG 2.2 A and AA rules a program can check, and text twice the size
            for u in ("/find?q=hotels+with+pool+in+enugu+this+weekend+for+2+under+30k", "/find?q=hotels+in+aba+with+spa+for+3+nights+under+20", "/find?q=royal+hotel"):
                for w in (390, 1280) if axe else ():
                    x = page(w); x.goto(base + u); x.evaluate(open(axe).read())
                    v = x.evaluate("axe.run(document,{runOnly:['wcag2a','wcag2aa','wcag21a','wcag21aa','wcag22aa']}).then(r=>r.violations.map(v=>v.id+': '+v.nodes.slice(0,3).map(n=>n.target.join(' ')).join(', ')))")
                    check(f"access rules, {u[8:30]} at {w}", not v, v); x.context.close()
                x = page(320); x.goto(base + u); x.add_style_tag(content="html{font-size:200%!important}body,p,a,b,span,label,input,button,h2,h3,li{font-size:max(1em,28px)!important;line-height:1.3!important}")
                over = x.evaluate("document.documentElement.scrollWidth-innerWidth"); check(f"text twice the size at 320, {u[8:30]}", over <= 0, over); x.context.close()
            check("no sideways scroll, no small buttons, 320 to 1920 px", not any("px" in v for v in bad))
            x = page(390); x.goto(base + "/find?q=hotels+in+aba"); top = x.locator(".guide .g-card").first.bounding_box()["y"]
            check("a phone shows the first hotel without scrolling", top < 560, top); check("dates are one tap away", not x.locator("#f input[name=check_in]").is_visible())
            check("and well above the middle (T224)", top < 420, top); check("buttons and quick filters share one row", x.locator(".tools .stay-filters button").count() == 5)
            x.locator(".sbar-more").click(); check("and open", x.locator("#f input[name=check_in]").is_visible() and x.locator(".sbar-more").get_attribute("aria-expanded") == "true"); x.context.close()
            x = page(390, js=False); x.goto(base + "/find?q=hotels+in+aba"); check("all fields without JavaScript", x.locator("#f input[name=check_in]").is_visible())
            x = page(390, js=False); x.goto(base + "/find?q=royal+hotel"); check("without JavaScript", x.locator(".which a").count() == 3 and len(names(x)) == 3, names(x))
            b.close()
    finally:
        proc.terminate(); proc.wait(); shutil.rmtree(tmp, ignore_errors=True)
    print(f"\n{len(bad)} wrong"); sys.exit(bool(bad))


main()
