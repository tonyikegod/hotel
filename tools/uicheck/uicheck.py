#!/usr/bin/env python3
"""uicheck: look at every staff screen the way staff will (T53, dev only).

It starts a demo hotel server (hms edge) in a temporary folder, fills it with
demo data through the staff API, signs in as admin, frontdesk, cashier,
housekeeping, pos, kitchen and store, and opens every screen each person can see at
320/360/390/768/1024/1280/1920 px wide, in light and dark mode. It fails on:

  * errors in the browser console,
  * sideways scrolling,
  * text that overlaps other text,
  * tap targets smaller than 44 px,
  * text smaller than 14 px,
  * text contrast under 4.5:1 (3:1 for large text), from the real colours,
  * a button or field left hidden behind a fixed or sticky bar, even when
    the page is scrolled as far as it goes,
  * an empty list with no message saying so,
  * layout shift over 0.1 while a screen loads,
  * raw values: ISO dates, 24-hour times, internal codes, kobo amounts and
    "(s)" plurals.

Once per person it also checks that every menu item can be reached on a
1280 px wide screen 700, 800 and 900 px tall, that Home shows a dash and a
message (never 0 or "No shift open") when the room board or cash shift fails
to load, and that the app shows "Can't reach the hotel computer" (not Sign
in) when the hotel PC stops answering.
Screenshots go to tools/uicheck/out/ (not committed).

Needs Python 3, Playwright (pip install playwright) and Chrome or Chromium:

  go build -o hms ./cmd/hms
  python3 tools/uicheck/uicheck.py --hms ./hms
  python3 tools/uicheck/uicheck.py --hms ./hms --users admin --widths 360,1280 --themes light --views home,today

Never point it at a real hotel: it creates staff and bookings.
"""
import argparse, datetime, json, os, pathlib, shutil, socket, subprocess, sys, tempfile, time, urllib.error, urllib.request

HERE = pathlib.Path(__file__).resolve().parent
VIEWS = ["home", "today", "new", "bookings", "calendar", "groups", "guests", "register", "parking", "rooms", "hk", "maintenance",
         "power", "pos", "kitchen", "stock", "shifts", "bills", "receipts", "invoices", "expenses", "close", "reports", "accounts", "audit", "setup", "computer"]
USERS = {"admin": "admin-password", "amaka": "pass-amaka-12", "bisi": "pass-bisi-12", "tunde": "pass-tunde-12",
         "kemi": "pass-kemi-12", "musa": "pass-musa-12", "chika": "pass-chika-12"}
ROLE = {"admin": "admin", "amaka": "frontdesk", "bisi": "housekeeping", "tunde": "pos", "kemi": "kitchen", "musa": "store", "chika": "cashier"}
CASHIER = ["booking.view", "folio.post", "invoice.manage", "shift.own", "maintenance.report", "stock.request"]  # as roles.js newRole('cashier')


def seed(BASE):
    """Fill a fresh hotel PC with demo data through the staff API."""
    B = BASE + "/api/v1"
    op = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    fails = []
    def call(m, p, body=None, tok=None, quiet=False):
        r = urllib.request.Request(B + p, method=m, data=json.dumps(body).encode() if body is not None else None,
            headers={"Content-Type": "application/json", **({"Authorization": "Bearer " + tok} if tok else {})})
        try:
            return json.loads(op.open(r).read() or b"null")
        except urllib.error.HTTPError as e:
            if not quiet: fails.append(f"{m} {p}: {e.code} {e.read()[:160]!r}")
            return None
    adm = call("POST", "/auth/login", {"username": "admin", "password": "admin-password"})["token"]
    me = call("GET", "/me", None, adm); today = me["today"]
    D = lambda n: (datetime.date.fromisoformat(today) + datetime.timedelta(days=n)).isoformat()
    STAFF = [("amaka", "Amaka Eze", "frontdesk"), ("bisi", "Bisi Ade", "housekeeping"), ("tunde", "Tunde Bello", "pos"),
             ("kemi", "Kemi Lawal", "kitchen"), ("musa", "Musa Garba", "store")]
    for u, f, r in STAFF:
        call("POST", "/staff", {"username": u, "full_name": f, "password": "pass-" + u + "-12", "role": r}, adm)
    tok = {u: (call("POST", "/auth/login", {"username": u, "password": "pass-" + u + "-12"}) or {}).get("token") for u, _, _ in STAFF}
    # the cashier: a role the hotel makes for itself in Setup
    role = call("POST", "/roles", {"id": 0, "name": "Cashier", "base": "frontdesk", "perms": CASHIER}, adm) or {}
    call("POST", "/staff", {"username": "chika", "full_name": "Chika Obi", "password": "pass-chika-12", "role": role.get("code", "")}, adm)
    cash = (call("POST", "/auth/login", {"username": "chika", "password": "pass-chika-12"}) or {}).get("token")
    std = call("POST", "/room-types", {"name": "Standard", "rate_kobo": 2500000, "sell_online": True, "capacity": 2}, adm)
    dlx = call("POST", "/room-types", {"name": "Deluxe", "rate_kobo": 4500000, "sell_online": True, "capacity": 3}, adm)
    rooms = {}
    for n in ["101", "102", "103", "104", "105", "106", "107", "108"]:
        rooms[n] = call("POST", "/rooms", {"number": n, "room_type_id": std["id"], "active": True}, adm)["id"]
    for n in ["201", "202", "203", "204"]:
        rooms[n] = call("POST", "/rooms", {"number": n, "room_type_id": dlx["id"], "active": True}, adm)["id"]
    G = [("Ada Obi", "+2348031112233"), ("Chinedu Okafor", "+2348052223344"), ("Fatima Bello", "+2348093334455"),
         ("Emeka Nwosu", "+2348064445566"), ("Ngozi Adeyemi", "+2347015556677"), ("Ibrahim Musa", "+2348126667788"),
         ("Kelechi Uche", "+2348137778899"), ("Tolu Bakare", "+2348148889900")]
    def book(room, gi, cin, cout, now=False, dep=0):
        return call("POST", "/bookings", {"room_id": rooms[room], "check_in": cin, "check_out": cout,
            "guest": {"name": G[gi][0], "phone": G[gi][1]}, "check_in_now": now, "deposit_kobo": dep, "deposit_method": "cash"}, adm)
    inh = [book("101", 0, today, D(2), True, 2000000), book("102", 1, today, D(1), True), book("201", 2, today, D(3), True, 9000000),
           book("103", 3, today, D(1), True, 2500000)]
    book("104", 4, today, D(2)); book("202", 5, today, D(1)); book("105", 6, D(1), D(3))
    # a guest who is here, waiting for room 106 to be cleaned (T102)
    call("POST", "/bookings", {"room_id": rooms["106"], "check_in": today, "check_out": D(1), "arrived": True,
        "guest": {"name": "Halima Sani", "phone": "+2348159990011"}}, adm)
    # a guest who came yesterday and leaves today, still owing (for the check-out job)
    lv = call("POST", "/bookings", {"room_id": rooms["204"], "check_in": D(-1), "check_out": today, "guest": {"name": G[7][0], "phone": G[7][1]},
        "registration": {"id_type": "nin", "id_number": "12345678901", "nationality": "Nigerian", "address": "4 Isaac John St, Ikeja", "adults": 1}}, adm)
    if lv: call("POST", "/bookings/" + lv["ref"] + "/check-in", {}, adm)
    b0 = inh[0] or {}
    if b0.get("ref"):
        call("POST", f"/bookings/{b0['ref']}/folio", {"kind": "charge", "amount_kobo": 450000, "description": "Laundry"}, adm)
        call("POST", f"/bookings/{b0['ref']}/folio", {"kind": "payment", "amount_kobo": 1500000, "method": "pos", "description": "Card"}, adm)
    call("POST", "/shifts", {"float_kobo": 2000000}, cash)
    if inh[1]:
        call("POST", f"/bookings/{inh[1]['ref']}/folio", {"kind": "payment", "amount_kobo": 1500000, "method": "cash"}, cash)
        call("POST", f"/bookings/{inh[1]['ref']}/folio", {"kind": "payment", "amount_kobo": 800000, "method": "pos", "reference": "POS-4471"}, cash)
    call("POST", f"/rooms/{rooms['106']}/housekeeping", {"status": "dirty"}, adm)
    call("POST", f"/rooms/{rooms['107']}/housekeeping", {"status": "dirty"}, adm)
    call("POST", f"/rooms/{rooms['204']}/housekeeping", {"status": "out_of_order", "note": "AC repair"}, adm)
    call("POST", f"/rooms/{rooms['102']}/dnd", {"dnd": True}, adm, quiet=True)
    # Bar, restaurant, kitchen
    rest = call("POST", "/outlets", {"name": "Restaurant", "active": True}, adm)
    bar = call("POST", "/outlets", {"name": "Pool bar", "active": True}, adm)
    items = {}
    for out, cat, n, k, kit in [(rest, "Mains", "Jollof rice & chicken", 450000, True), (rest, "Mains", "Pepper soup", 300000, True),
                                (rest, "Mains", "Grilled fish", 700000, True), (rest, "Sides", "Fried plantain", 100000, True),
                                (rest, "Drinks", "Chapman", 180000, False), (bar, "Beer", "Star lager", 100000, False),
                                (bar, "Beer", "Gulder", 110000, False), (bar, "Soft drinks", "Coke", 50000, False)]:
        items[n] = call("POST", "/menu", {"outlet_id": out["id"], "name": n, "category": cat, "price_kobo": k, "kitchen": kit, "active": True}, adm)
    for t in ["T1", "T2", "T3", "T4", "T5", "T6"]:
        call("POST", "/tables", {"outlet_id": rest["id"], "name": t, "seats": 4, "active": True}, adm, quiet=True)
    tables = call("GET", f"/tables?outlet_id={rest['id']}", None, adm, quiet=True) or []
    tt = tok.get("tunde") or adm
    call("POST", "/shifts", {"float_kobo": 2000000}, tt, quiet=True)
    def order(out, label, lines, table=None):
        body = {"outlet_id": out["id"], "label": label}
        if table: body["table_id"] = table
        o = call("POST", "/orders", body, tt)
        for n, q in lines:
            if o: o = call("POST", f"/orders/{o['ref']}/items", {"menu_item_id": items[n]["id"], "qty": q}, tt) or o
        return o
    o1 = order(rest, "", [("Jollof rice & chicken", 2), ("Chapman", 2)], tables[0]["id"] if tables else None)
    o2 = order(rest, "", [("Grilled fish", 1), ("Fried plantain", 2)], tables[2]["id"] if len(tables) > 2 else None)
    o3 = order(bar, "Pool", [("Star lager", 4), ("Coke", 1)])
    o4 = order(rest, "Room 201", [("Pepper soup", 1)])
    paid = order(bar, "Walk-in", [("Gulder", 2)])
    if paid: call("POST", f"/orders/{paid['ref']}/pay", {"method": "cash"}, tt)
    if o2:
        ln = o2["lines"][0]["id"]
        call("POST", f"/kitchen/lines/{ln}", {"status": "preparing"}, tok.get("kemi") or adm, quiet=True)
    # Stock
    stock = {}
    for n, u, cost, qty, re in [("Star lager", "bottle", 60000, 48, 24), ("Rice (50kg)", "bag", 6500000, 1, 2),
                                ("Soap", "pcs", 20000, 30, 20), ("Toilet roll", "roll", 35000, 8, 20), ("Diesel", "litre", 120000, 150, 100)]:
        s = call("POST", "/stock", {"name": n, "unit": u, "cost_kobo": cost, "reorder_level": re, "active": True}, adm)
        if s:
            stock[n] = s; call("POST", f"/stock/{s['id']}/move", {"kind": "receive", "qty": qty}, adm)
    if "Soap" in stock:
        call("POST", "/departments", {"kind": "request", "item": stock["Soap"]["id"], "from": 1, "to": 2, "qty": 10, "note": "For housekeeping"},
             tok.get("bisi") or adm, quiet=True)
    # Housekeeping, maintenance, parking
    st = {s["name"]: s["id"] for s in (call("GET", "/hk/staff", None, adm) or [])}
    call("POST", "/hk/assign", {"room_ids": [rooms["106"], rooms["107"], rooms["108"]], "staff_id": st.get("Bisi Ade", 0)}, adm)
    tasks = call("GET", "/hk/tasks", None, tok.get("bisi") or adm) or []
    if tasks: call("POST", f"/hk/tasks/{tasks[0]['id']}/start", {}, tok.get("bisi") or adm)
    call("POST", "/maintenance", {"room_id": rooms["204"], "title": "AC not cooling", "priority": "high"}, adm)
    call("POST", "/maintenance", {"area": "Kitchen", "title": "Gas cooker knob broken", "priority": "normal"}, adm)
    if b0.get("ref"):
        call("POST", "/parking", {"plate": "LND 482 KJ", "vehicle": "Silver Toyota Corolla", "ref": b0["ref"]}, adm, quiet=True)
    call("POST", "/expenses", {"category": "Fuel", "amount_kobo": 4500000, "method": "cash", "description": "Diesel for generator", "date": today}, adm, quiet=True)
    return fails


MEASURE = r"""() => {
  const W = document.documentElement.clientWidth, out = {sideways: document.documentElement.scrollWidth > W + 1, small: [], small44: 0, tiny: 0, tinyAt: [], overlap: [], lowContrast: [], emptyList: []};
  // ---- contrast, from the real colours: the text colour over the first solid background behind it ----
  const rgba = c => {
    let m = /rgba?\(([\d.]+),\s*([\d.]+),\s*([\d.]+)(?:,\s*([\d.]+))?\)/.exec(c);
    if (m) return [+m[1], +m[2], +m[3], m[4] === undefined ? 1 : +m[4]];
    m = /color\(srgb ([\d.]+) ([\d.]+) ([\d.]+)(?: \/ ([\d.]+))?\)/.exec(c);
    if (m) return [m[1] * 255, m[2] * 255, m[3] * 255, m[4] === undefined ? 1 : +m[4]];
    return null;
  };
  const over = (top, under) => { const a = top[3]; return [0, 1, 2].map(i => top[i] * a + under[i] * (1 - a)).concat(1); };
  const lum = c => { const f = v => { v /= 255; return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); }; return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]); };
  const contrast = (el, cs) => {
    let fg = rgba(cs.color); if (!fg) return null;
    let alpha = 1, layers = [];
    for (let p = el; p; p = p.parentElement) {
      const pcs = getComputedStyle(p);
      if (pcs.backgroundImage !== 'none' || (pcs.maskImage && pcs.maskImage !== 'none') || (pcs.webkitMaskImage && pcs.webkitMaskImage !== 'none')) return null; // a picture, gradient or fade: can't tell
      alpha *= +pcs.opacity;
      const bg = rgba(pcs.backgroundColor);
      if (bg && bg[3] > 0) { layers.push(bg); if (bg[3] >= 1) break; }
    }
    let bg = [255, 255, 255, 1];
    for (let i = layers.length - 1; i >= 0; i--) bg = over(layers[i], bg);
    fg = over([fg[0], fg[1], fg[2], fg[3] * alpha], bg);
    const a = lum(fg), b = lum(bg), ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
    const size = parseFloat(cs.fontSize), large = size >= 24 || (size >= 18.66 && +cs.fontWeight >= 700);
    return { ratio, need: large ? 3 : 4.5 };
  };
  const vis = el => { const r = el.getBoundingClientRect(), cs = getComputedStyle(el);
    return r.width > 0 && r.height > 0 && cs.visibility !== 'hidden' && cs.opacity !== '0' ? r : null; };
  // inside a closed fold (Chrome still reports a size for it), apart from the fold's own header
  const folded = el => !!el.closest('details:not([open])') && !el.closest('details:not([open]) > summary');
  for (const el of document.querySelectorAll('button, a[href], input:not([type=hidden]):not([type=checkbox]):not([type=radio]), select, textarea, summary')) {
    if (el.closest('.printonly, .print-doc, .chart') || folded(el) || window.notThis?.('control', el)) continue; // notThis: guest_pages.py
    const r = vis(el); if (!r) continue;
    // a link inside running text is fine; a control on its own must be big enough to tap
    if (el.tagName === 'A' && getComputedStyle(el).display === 'inline' && el.parentElement && el.parentElement.innerText.trim() !== el.innerText.trim()) continue;
    if (r.height < 44 || r.width < 44) {
      out.small44 = (out.small44 || 0) + 1;
      out.small.push((el.innerText || el.getAttribute('aria-label') || el.placeholder || el.tagName).trim().slice(0, 30) + ' ' + Math.round(r.width) + 'x' + Math.round(r.height));
    }
  }
  const texts = [];
  for (const el of document.querySelectorAll('body *')) {
    if (el.closest('.printonly, .print-doc, svg, .chart, select, datalist, template')) continue;
    if (![...el.childNodes].some(n => n.nodeType === 3 && n.textContent.trim())) continue;
    const r = vis(el); if (!r || r.width <= 1 || r.height <= 1) continue; // screen-reader-only text
    if (!el.innerText.trim()) continue; // inside a closed fold: not drawn
    const ecs = getComputedStyle(el); if (window.notThis?.('text', el)) continue;
    if (parseFloat(ecs.fontSize) < 14) { out.tiny++; if (out.tinyAt.length < 6) out.tinyAt.push(el.innerText.trim().slice(0, 24) + ' ' + ecs.fontSize); }
    const cr = contrast(el, ecs);
    if (cr && cr.ratio < cr.need && out.lowContrast.length < 8) out.lowContrast.push(el.innerText.trim().slice(0, 24) + ' ' + cr.ratio.toFixed(2) + ':1');
    // what can be seen: cut by every scrolling or clipping box around it
    let clip = {left: 0, top: 0, right: innerWidth, bottom: innerHeight}, pinned = '';
    for (let p = el; p && p !== document.body; p = p.parentElement) {
      const cs = getComputedStyle(p);
      if (!pinned && (cs.position === 'fixed' || cs.position === 'sticky')) pinned = cs.position; // fixed bars cover the page; that is not overlap
      if (p !== el && (cs.overflowX !== 'visible' || cs.overflowY !== 'visible' || cs.clip !== 'auto')) {
        const pr = p.getBoundingClientRect();
        clip = {left: Math.max(clip.left, pr.left), top: Math.max(clip.top, pr.top), right: Math.min(clip.right, pr.right), bottom: Math.min(clip.bottom, pr.bottom)};
      }
    }
    const range = document.createRange(); range.selectNodeContents(el);
    for (const q0 of range.getClientRects()) {
      const q = {left: Math.max(q0.left, clip.left), top: Math.max(q0.top, clip.top), right: Math.min(q0.right, clip.right), bottom: Math.min(q0.bottom, clip.bottom)};
      if (q.right - q.left > 2 && q.bottom - q.top > 2) texts.push({el, q, pinned});
    }
  }
  for (let i = 0; i < texts.length && out.overlap.length < 5; i++) for (let j = i + 1; j < texts.length; j++) {
    const a = texts[i], b = texts[j];
    if (a.el === b.el || a.el.contains(b.el) || b.el.contains(a.el) || a.pinned !== b.pinned || a.pinned === 'sticky') continue;
    const x = Math.min(a.q.right, b.q.right) - Math.max(a.q.left, b.q.left), y = Math.min(a.q.bottom, b.q.bottom) - Math.max(a.q.top, b.q.top);
    if (x > 4 && y > 4) {
      // something drawn on top (a dialog, the bell, a menu) is not overlapping text
      const top = document.elementFromPoint(Math.max(a.q.left, b.q.left) + x / 2, Math.max(a.q.top, b.q.top) + y / 2);
      if (top && (top === a.el || top === b.el || a.el.contains(top) || b.el.contains(top)))
        { out.overlap.push(a.el.innerText.trim().slice(0, 20) + ' / ' + b.el.innerText.trim().slice(0, 20)); break; }
    }
  }
  // raw values people should never see: ISO dates, 24-hour times, internal codes, kobo
  out.raw = [];
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  const pats = [['date', /\b20\d\d-\d\d-\d\d(T[\d:.]+Z?)?\b/], ['24h time', /(?<![\d:])([01]?\d|2[0-3]):[0-5]\d(?!\s?(am|pm|AM|PM))(?![\d:])/],
                ['code', /\b[a-z]+_[a-z_]+\b/], ['kobo', /\bkobo\b|(?<![+\d-])\d{5,}(?!\d)/], ['plural', /\w\(s\)/]];
  for (let n; (n = walker.nextNode()) && out.raw.length < 12;) {
    const t = n.textContent.trim(); if (!t || t.includes('://')) continue;
    const el = n.parentElement; if (!el || el.closest('script, style, svg, .printonly, .print-doc, datalist, template, select, textarea, code, pre')) continue;
    const r = vis(el); if (!r || !el.innerText.trim()) continue;
    for (const [k, re] of pats) { const m = re.exec(t); if (m && !(k === 'kobo' && /(\+?234|\b0[789]\d{9}|BK-|ACCT|#)/.test(t))) out.raw.push(k + ': ' + t.slice(Math.max(0, m.index - 12), m.index + 24)); }
  }
  // ---- an empty list must say so ----
  for (const list of document.querySelectorAll('.items, table')) {
    if (list.closest('.printonly, .print-doc, .chart') || !list.parentElement || !vis(list.parentElement)) continue; // the list's own place is hidden
    const rows = list.tagName === 'TABLE' ? [...list.querySelectorAll('tr')].filter(tr => !tr.querySelector('th')).length : list.querySelectorAll('.item').length;
    if (rows) continue;
    if (list.tagName === 'TABLE' && !vis(list)) continue; // a table hidden while empty: its card speaks for it
    const box = list.closest('.card, section') || list.parentElement;
    const said = [...box.querySelectorAll('.empty, [role=status]')].some(e => vis(e) && e.innerText.trim());
    if (!said && vis(box)) out.emptyList.push((box.querySelector('h2, h1') || {innerText: list.className || list.tagName}).innerText.trim().slice(0, 40));
  }
  out.small = out.small.slice(0, 8).concat(out.small.length > 8 ? ['… ' + (out.small.length - 8) + ' more'] : []);
  return out;
}"""


# Layout shift: counted from the start of each screen (reset before it opens).
CLS = """window.__cls = 0; try { new PerformanceObserver(l => { for (const e of l.getEntries()) if (!e.hadRecentInput) window.__cls += e.value; })
  .observe({type: 'layout-shift', buffered: true}); } catch (e) {}"""

# A button or field the person needs, covered by a fixed or sticky bar (the
# bottom bar, a sticky action bar, the top bar) at this scroll position.
# Checked at the top of the page for bars at the top of the screen, and
# scrolled to the very bottom for bars at the bottom: a control still
# covered there can never be uncovered by scrolling.
COVERED = r"""(edge) => {
  const out = [];
  for (const el of document.querySelectorAll('button, a[href], input:not([type=hidden]), select, textarea, summary, [role=radio]')) {
    if (el.closest('.printonly, .print-doc, .toasts, .menu-pop, .side')) continue;
    const d = el.closest('details:not([open])'); if (d && !el.closest('details:not([open]) > summary')) continue; // inside a closed fold
    const r = el.getBoundingClientRect(); if (r.width < 2 || r.height < 2) continue;
    const cs = getComputedStyle(el); if (cs.visibility === 'hidden' || +cs.opacity === 0 || r.right < 0 || r.bottom < 0) continue;
    const x = r.left + r.width / 2, y = r.top + r.height / 2;
    if (y < 0 || y > innerHeight || x < 0 || x > innerWidth) continue;
    const top = document.elementFromPoint(x, y);
    if (!top || top === el || el.contains(top) || top.contains(el)) continue;
    let pin = null;
    for (let p = top; p && p !== document.body; p = p.parentElement) { const cs = getComputedStyle(p); if (cs.position === 'fixed' || cs.position === 'sticky') { pin = p; break; } }
    if (!pin || pin.contains(el) || pin.closest('.toasts')) continue;
    const pr = pin.getBoundingClientRect(), atTop = pr.top + pr.height / 2 < innerHeight / 2;
    if ((edge === 'top') !== atTop) continue;
    out.push((el.innerText || el.getAttribute('aria-label') || el.placeholder || el.tagName).replace(/\s+/g, ' ').trim().slice(0, 30) + ' under ' + (pin.className || pin.tagName).toString().split(' ')[0]);
  }
  return out;
}"""

# Every menu item on a computer screen: scrolled to, it must be the thing
# under the pointer (not the name card, not off the bottom).
MENU = r"""() => {
  const nav = document.querySelector('#staff-menu .nav'), hidden = [];
  if (!nav || !nav.offsetParent) return hidden;
  for (const a of nav.querySelectorAll('a')) {
    if (!a.offsetParent) continue;
    a.scrollIntoView({block: 'nearest'});
    const r = a.getBoundingClientRect(), top = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
    if (!(top && (top === a || a.contains(top))) || r.bottom > innerHeight + 1) hidden.push(a.innerText.trim());
  }
  nav.scrollTop = 0;
  return hidden;
}"""


def check_menu(browser, base, user):
    """Menu items that can't be reached on a 1280 px screen 700, 800 and 900 px tall."""
    ctx = browser.new_context(viewport={"width": 1280, "height": 800}); pg = ctx.new_page()
    login(pg, base, user)
    bad = []
    for h in (700, 800, 900):
        pg.set_viewport_size({"width": 1280, "height": h}); pg.wait_for_timeout(300)
        bad += [f"{t} (at {h} px)" for t in pg.evaluate(MENU)]
    ctx.close()
    return bad


def check_unreachable(browser, base, user):
    """The hotel PC stops answering: the app must say so (not show Sign in),
    keep the person signed in, and go back to the same screen when it answers."""
    ctx = browser.new_context(viewport={"width": 390, "height": 800}); pg = ctx.new_page()
    login(pg, base, user)
    pg.goto(base + "/#/rooms"); pg.wait_for_timeout(600)
    pg.route("**/api/v1/**", lambda r: r.abort())
    pg.reload(wait_until="domcontentloaded"); pg.wait_for_timeout(2000)
    bad = []
    if pg.locator("input[type=password]").count() and pg.locator("input[type=password]").first.is_visible():
        bad.append("shows Sign in when the hotel PC can't be reached")
    if not pg.locator("text=Can't reach").count():
        bad.append("doesn't say it can't reach the hotel computer")
    if not pg.locator("button:has-text('Try again')").count():
        bad.append("no Try again button")
    pg.unroute("**/api/v1/**")
    if pg.locator("button:has-text('Try again')").count():
        pg.locator("button:has-text('Try again')").locator("visible=true").first.click(); pg.wait_for_timeout(1200)
    if not pg.url.endswith("#/rooms") or not pg.evaluate("() => !!document.body._x_dataStack[0].me"):
        bad.append("doesn't go back to the same screen, signed in, when the hotel PC answers")
    ctx.close()
    return bad


def check_failed_parts(browser, base, user):
    """Part of Home fails to load (room board, cash shift): it must say so and
    show a dash, never a zero or "No shift open" that may be false (T92)."""
    ctx = browser.new_context(viewport={"width": 390, "height": 800}); pg = ctx.new_page()
    for path in ("/api/v1/board", "/api/v1/shifts/current"):
        pg.route("**" + path + "*", lambda r: r.fulfill(status=503, content_type="application/json", body='{"error":"busy"}'))
    login(pg, base, user)
    pg.goto(base + "/#/home"); pg.wait_for_timeout(1200)
    bad = []
    kpis = pg.evaluate("() => [...document.querySelectorAll('.kpi')].filter(k => k.offsetParent).map(k => k.innerText.split('\\n').map(x => x.trim()))")
    for k in kpis:
        if k and k[0] in ("Rooms ready", "Out of order") and len(k) > 1 and k[1] != "\u2014":
            bad.append(f"'{k[0]}' shows {k[1]} though room status did not load")
        if "No shift open" in k:
            bad.append("says 'No shift open' though the shift could not be checked")
    if kpis and not pg.locator(".alert.bad:has-text('Could not load')").count():
        bad.append("no message saying part of the page did not load")
    ctx.close()
    return bad


def login(pg, base, user):
    pg.goto(base + "/")
    pg.fill("input[autocomplete=username]", user); pg.fill("input[type=password]", USERS[user])
    pg.click("form button"); pg.wait_for_timeout(1000)


# ---- tap counts: everyday jobs, done the way a person would on a phone ----
class Counter:
    """Wraps a page and counts taps and typed fields. A drop-down counts as
    two taps (open it, pick). Tapping into a field to type is not counted:
    the typed field is."""
    def __init__(self, pg): self.pg, self.taps, self.fields = pg, 0, 0
    def visible(self, sel):
        loc = self.pg.locator(sel)
        for i in range(loc.count()):
            if loc.nth(i).is_visible(): return loc.nth(i)
        return None
    def tap(self, sel):
        el = self.visible(sel)
        if not el: raise RuntimeError("nothing to tap: " + sel)
        el.click(); self.taps += 1; self.pg.wait_for_timeout(450)
    def type(self, sel, text):
        el = self.visible(sel)
        if not el: raise RuntimeError("no field: " + sel)
        el.fill(text); self.fields += 1; self.pg.wait_for_timeout(450)
    def pick(self, sel, index=1):
        el = self.visible(sel); el.select_option(index=index); self.taps += 2; self.pg.wait_for_timeout(450)
    def screen(self, name):
        """Get to a screen from wherever the person is: a home tile, the
        phone's bottom bar, or the menu."""
        for sel in [f".job:has-text('{name}')", f".qbtn:has-text('{name}')", f".bottombar a:has-text('{name}')", f"#staff-menu .nav a:text-is('{name}')"]:
            if self.visible(sel): return self.tap(sel)
        self.tap(".bottombar button:has-text('More')")
        self.tap(f"#staff-menu .nav a:has-text('{name}')")
    def booking(self, guest):
        """Open a guest's booking: the search box if there is one, else Bookings."""
        if self.pg.locator("#find-q").count():
            if not self.pg.locator("#find-q").is_visible(): self.tap("button[aria-label=Search]")
            self.type("#find-q", guest.split()[0]); self.pg.wait_for_timeout(600)
            return self.tap(f".hit:has-text('{guest}'):has-text('Booking code')")
        self.screen("Bookings")
        self.type("input[placeholder^='Name, phone']", guest.split()[0])
        self.tap("button:has-text('Show')")
        self.tap(f"a:has-text('{guest}'), tr.click:has-text('{guest}')")
    def data(self, expr):
        return self.pg.evaluate("() => { const d = document.body._x_dataStack[0]; return " + expr + "; }")


def job_walkin(c):
    c.screen("New walk-in")
    if c.visible(".choice button[role=radio]"): c.tap(".choice button[role=radio]")  # room cards (T53 Phase 2)
    else: c.pick("select[x-model='nb.room_id']")
    c.type("input[x-model='nb.name']", "Walk In Guest"); c.type("input[x-model='nb.phone']", "+2348011112222")
    c.type("input[x-model='nb.deposit']", "25000")
    c.tap("form button:has-text('Create booking'), form button:has-text('Book room')")
    c.pg.wait_for_timeout(600)
    if "#/booking/" not in c.pg.url: raise RuntimeError("no booking was made")

def job_payment(c):
    c.booking("Ada Obi")
    c.type("input[x-model='line.amount']", "5000"); c.tap("button:text-is('Post'), form button:has-text('Take ₦')")

def job_checkout(c):
    """A guest leaving today who still owes: take the payment, then check out.
    The amount is already filled in with what is owed on both old and new screens."""
    c.booking("Tolu Bakare")
    if c.visible("button:has-text('and check out')"):
        c.tap("button:has-text('and check out')")
    else:
        c.tap("button:text-is('Post')"); c.tap("button:text-is('Check out')")
    if c.visible(".dialog button:has-text('Check out')"): c.tap(".dialog button:has-text('Check out')")
    c.pg.wait_for_timeout(600)
    if c.data("d.folio ? d.folio.booking.status : ''") != "checked_out": raise RuntimeError("the guest was not checked out")

def job_clean(c):
    c.tap(".lines button:text-is('Done')")  # on the housekeeper's first screen
    c.tap("button:has-text('Room is clean')")

def job_order(c):
    if not c.pg.url.endswith("#/pos"): c.screen("Bar & restaurant") if not c.visible(".job:has-text('New order')") else c.tap(".job:has-text('New order')")
    if not c.visible(".table-btn.free"): c.tap("button.btn:text-is('Restaurant')")  # the first outlet is the bar
    c.tap(".table-btn.free"); c.tap(".menu-btn:has-text('Jollof')"); c.tap(".menu-btn:has-text('Chapman')")

def job_cashier(c):
    """A guest comes to the cash desk to pay what they owe."""
    c.tap(".qbtn:has-text('Take payment')"); c.tap(".lines a:has-text('Take payment')"); c.tap("form button:has-text('Take ₦')")
    if not c.data("d.paidNow"): raise RuntimeError("no payment was recorded")

def job_shift(c):
    c.screen("Cash shift") if not c.visible(".bottombar a:has-text('Shift')") else c.tap(".bottombar a:has-text('Shift')")
    c.type("input[x-model='sClose.cash']", str(c.data("d.shift.expected_cash_kobo") // 100))
    c.tap("button:has-text('Close shift')")

JOBS = [("Walk-in check-in", "amaka", job_walkin), ("Take a payment", "amaka", job_payment), ("Cashier takes a payment", "chika", job_cashier),
        ("Check-out (guest owes)", "amaka", job_checkout), ("Mark a room clean", "bisi", job_clean),
        ("Waiter order to a table", "tunde", job_order), ("Close a cash shift", "tunde", job_shift)]


def count_taps(browser, base, width=360):
    rows = []
    for name, user, fn in JOBS:
        ctx = browser.new_context(viewport={"width": width, "height": 800}); pg = ctx.new_page()
        pg.goto(base + "/")
        pg.fill("input[autocomplete=username]", user); pg.fill("input[type=password]", USERS[user])
        pg.click("form button"); pg.wait_for_timeout(1200)
        c = Counter(pg)
        try: fn(c); ok = ""
        except Exception as e: ok = " (could not finish: " + str(e).split("\n")[0][:80] + ")"
        rows.append((name, c.taps, c.fields, ok)); ctx.close()
    return rows


def accounts_page(pg, name):
    """Open a page of Accounts the way a person does: its group, then the page."""
    groups = {"Overview": "Overview", "Statements": "Results", "Departments": "Results", "Budget": "Results", "Companies": "Owing", "Suppliers": "Owing", "Bank": "Bank and pay",
              "Salaries": "Bank and pay", "Stock value": "Stock and equipment", "Equipment": "Stock and equipment"}
    group = groups.get(name, "The books")
    pg.locator(".ac-tabs button", has_text=group).first.click(); pg.wait_for_timeout(300)
    sub = pg.locator(".ac-sub button:visible", has_text=name)
    if sub.count(): sub.first.click()
    pg.wait_for_timeout(500)


def free_port():
    s = socket.socket(); s.bind(("127.0.0.1", 0)); p = s.getsockname()[1]; s.close(); return p


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--hms", default="./hms", help="the hms program to run (default ./hms)")
    ap.add_argument("--base", help="use a server that is already running and seeded instead of starting one")
    ap.add_argument("--users", default=",".join(USERS))
    ap.add_argument("--widths", default="320,360,390,768,1024,1280,1920")
    ap.add_argument("--themes", default="light,dark")
    ap.add_argument("--views", default=",".join(VIEWS))
    ap.add_argument("--out", default=str(HERE / "out"))
    ap.add_argument("--chrome", default=shutil.which("google-chrome") or shutil.which("chromium") or "")
    ap.add_argument("--browser", choices=["chromium", "firefox", "webkit"], default="chromium", help="webkit is the engine inside Safari (T241)")
    ap.add_argument("--no-shots", action="store_true", help="check only, save no screenshots")
    ap.add_argument("--no-once", action="store_true", help="skip the once-per-person checks (menu heights, hotel PC unreachable)")
    ap.add_argument("--taps", action="store_true", help="only count taps for the everyday jobs (on a 360 px phone)")
    a = ap.parse_args()
    from playwright.sync_api import sync_playwright

    proc, tmp = None, None
    base = a.base
    if not base:
        tmp = tempfile.mkdtemp(prefix="uicheck-")
        port = free_port(); base = f"http://127.0.0.1:{port}"
        proc = subprocess.Popen([a.hms, "edge", "-data", tmp, "-listen", f"127.0.0.1:{port}", "-admin-password", USERS["admin"]],
                                stdout=open(os.path.join(tmp, "hms.log"), "w"), stderr=subprocess.STDOUT)
        for _ in range(100):
            try: urllib.request.build_opener(urllib.request.ProxyHandler({})).open(base + "/", timeout=1); break
            except Exception: time.sleep(0.1)
        fails = seed(base)
        print(f"demo hotel at {base}; seed problems: {len(fails)}")
        for f in fails: print("   ", f)
    out = pathlib.Path(a.out); out.mkdir(parents=True, exist_ok=True)
    widths = [int(w) for w in a.widths.split(",")]
    problems, seen, tiny_total, small44 = [], 0, 0, 0
    try:
        with sync_playwright() as p:
            kw = {}
            if a.browser == "chromium":
                kw = {"args": ["--no-proxy-server"]}
                if a.chrome: kw["executable_path"] = a.chrome
            browser = getattr(p, a.browser).launch(**kw)
            if a.browser != "chromium":
                # With the app's service worker on, the test tool can't stop requests in
                # these two, and in Firefox it misses that a page has loaded (the page
                # itself was complete each time, 25 of 25). Chromium checks the worker.
                real = browser.new_context
                browser.new_context = lambda **k: real(**{"service_workers": "block", **k})
            if a.taps:
                print(f"\n{'Job':28} Taps  Fields typed")
                for name, taps, fields, note in count_taps(browser, base):
                    print(f"{name:28} {taps:4}  {fields:4}{note}")
                browser.close(); return
            for user in a.users.split(","):
                for theme in a.themes.split(","):
                    for w in widths:
                        ctx = browser.new_context(viewport={"width": w, "height": 860 if w >= 1024 else 800}, color_scheme=theme)
                        ctx.add_init_script(CLS)
                        pg = ctx.new_page(); errs = []
                        # name the failing request instead of the browser's "Failed to load resource"
                        pg.on("console", lambda m: errs.append(m.text) if m.type == "error" and not m.text.startswith("Failed to load resource") else None)
                        pg.on("response", lambda r: errs.append(f"{r.status} {r.request.method} {r.url.split('/api/v1')[-1]}") if r.status >= 400 and "/api/v1" in r.url else None)
                        pg.on("pageerror", lambda e: errs.append(str(e)))
                        pg.goto(base + "/")
                        pg.fill("input[autocomplete=username]", user); pg.fill("input[type=password]", USERS[user])
                        pg.click("form button"); pg.wait_for_timeout(1000)
                        start = pg.url.split("#/")[-1]
                        menu = pg.evaluate("() => [...document.querySelectorAll('#staff-menu .nav a[href^=\"#/\"]')].filter(x => !x.closest('[style*=\"display: none\"]')).map(x => x.getAttribute('href').slice(2))")
                        for v in [v for v in a.views.split(",") if v in menu or v == start]:
                            errs.clear()
                            pg.evaluate("window.__cls = 0")
                            pg.goto(base + "/#/" + v); pg.wait_for_timeout(700)
                            cls = pg.evaluate("window.__cls || 0")
                            m = pg.evaluate(MEASURE); seen += 1; tiny_total += m["tiny"]; small44 += 1 if m["small44"] else 0
                            pg.evaluate("window.scrollTo(0, 0)"); pg.wait_for_timeout(100)
                            covered = pg.evaluate(COVERED, "top")
                            pg.evaluate("window.scrollTo(0, document.documentElement.scrollHeight)"); pg.wait_for_timeout(150)
                            covered = list(dict.fromkeys(covered + pg.evaluate(COVERED, "bottom")))
                            pg.evaluate("window.scrollTo(0, 0)")
                            where = f"{ROLE[user]:12} {theme:5} {w:4} {v}"
                            for kind, bad in [("console error", errs[:3]), ("sideways scroll", ["page wider than the screen"] if m["sideways"] else []),
                                              ("overlapping text", m["overlap"]), ("tap target under 44px", m["small"]),
                                              ("text under 14px", m["tinyAt"]), ("text contrast too low", m["lowContrast"]),
                                              ("hidden behind a bar", covered[:5]), ("empty list with no message", m["emptyList"]),
                                              ("layout shift over 0.1", [f"{cls:.2f}"] if cls > 0.1 else []),
                                              ("raw date, time, code, kobo or (s)", m["raw"])]:
                                if bad: problems.append((where, kind, bad))
                            if not a.no_shots:
                                pg.screenshot(path=str(out / f"{ROLE[user]}-{v}-{w}-{theme}.png"), full_page=w >= 1024)
                        ctx.close()
                if not a.no_once:
                    menu_bad = check_menu(browser, base, user)
                    if menu_bad: problems.append((f"{ROLE[user]:12} light 1280 menu", "menu item out of reach", menu_bad))
                    part_bad = check_failed_parts(browser, base, user)
                    if part_bad: problems.append((f"{ROLE[user]:12} light  390 home", "failed request shown as a figure", part_bad))
            if not a.no_once:
                bad = check_unreachable(browser, base, "admin")
                if bad: problems.append(("admin        light  390 rooms", "hotel PC unreachable", bad))
            browser.close()
    finally:
        if proc: proc.terminate(); proc.wait()
        if tmp: shutil.rmtree(tmp, ignore_errors=True)
    kinds = {}
    for where, kind, bad in problems:
        kinds.setdefault(kind, []).append((where, bad))
    print(f"\n{seen} screens checked; text under 14px: {tiny_total} pieces; screens with a control under 44px: {small44}; findings: {len(problems)}")
    for kind, rows in kinds.items():
        print(f"\n{kind}: {len(rows)} screens")
        for where, bad in rows[:40]: print(f"  {where}: {'; '.join(bad)}")
        if len(rows) > 40: print(f"  … {len(rows) - 40} more")
    json.dump([{"where": w, "kind": k, "detail": b} for w, k, b in problems], open(out / "problems.json", "w"), indent=1)
    if not a.no_shots: print(f"\nscreenshots in {out}")
    sys.exit(1 if problems else 0)


if __name__ == "__main__":
    main()
