# Generates docs/design/mock/*.html (design proposal only; not served by the app).
import pathlib
OUT = pathlib.Path(__file__).resolve().parent  # run: python3 docs/design/mock/mockgen.py
I = {  # 24px stroke icons, drawn for this project
 "home": '<path d="M3 11 12 4l9 7"/><path d="M5 10v10h14V10"/><path d="M10 20v-6h4v6"/>',
 "checkin": '<path d="M14 4h4a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-4"/><path d="M3 12h11"/><path d="m10 8 4 4-4 4"/>',
 "checkout": '<path d="M10 4H6a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h4"/><path d="M9 12h12"/><path d="m17 8 4 4-4 4"/>',
 "plus": '<path d="M12 5v14M5 12h14"/>',
 "cash": '<rect x="2.5" y="6" width="19" height="12" rx="2"/><circle cx="12" cy="12" r="2.5"/><path d="M6 9.5v5M18 9.5v5"/>',
 "rooms": '<rect x="3" y="3" width="7.5" height="7.5" rx="1.5"/><rect x="13.5" y="3" width="7.5" height="7.5" rx="1.5"/><rect x="3" y="13.5" width="7.5" height="7.5" rx="1.5"/><rect x="13.5" y="13.5" width="7.5" height="7.5" rx="1.5"/>',
 "car": '<path d="M5 16.5V12l2-5h10l2 5v4.5"/><path d="M3 12h18v4.5H3z"/><circle cx="7.5" cy="16.5" r="1.8"/><circle cx="16.5" cy="16.5" r="1.8"/>',
 "search": '<circle cx="11" cy="11" r="6.5"/><path d="m20 20-4.2-4.2"/>',
 "bell": '<path d="M6 9a6 6 0 0 1 12 0c0 6 2.5 8 2.5 8h-17S6 15 6 9"/><path d="M10.3 20.5a2 2 0 0 0 3.4 0"/>',
 "menu": '<path d="M4 7h16M4 12h16M4 17h16"/>',
 "broom": '<path d="M14 4 9.5 13"/><path d="M6.5 12.5 13 15.5l-2 5.5H4.5z"/><path d="M8 21l1.2-3M11 21l.8-2"/>',
 "food": '<path d="M7 3v8M4.5 3v5a2.5 2.5 0 0 0 5 0V3"/><path d="M7 11v10"/><path d="M17 3c-2 1.5-3 4-3 7h3v11"/>',
 "fire": '<path d="M12 21c4 0 7-2.7 7-6.5 0-4-3.5-6-4.5-10-2 1.5-3 3.5-3 5.5-1-1-1.6-2-1.8-3C7.5 9 5 11.5 5 14.5 5 18.3 8 21 12 21Z"/>',
 "box": '<path d="m3.5 7.5 8.5-4.5 8.5 4.5v9L12 21l-8.5-4.5z"/><path d="m3.5 7.5 8.5 4.5 8.5-4.5M12 12v9"/>',
 "money": '<path d="M4 7h16v12H4z"/><path d="M4 7l2-3h12l2 3"/><path d="M12 10v6M10 11.5h3a1.2 1.2 0 0 1 0 2.5h-2a1.2 1.2 0 0 0 0 2.5h3"/>',
 "chart": '<path d="M4 20V4M4 20h16"/><path d="M8 16v-5M12 16V8M16 16v-3"/>',
 "gear": '<circle cx="12" cy="12" r="3"/><path d="M12 2.5v3M12 18.5v3M21.5 12h-3M5.5 12h-3M18.7 5.3l-2.1 2.1M7.4 16.6l-2.1 2.1M18.7 18.7l-2.1-2.1M7.4 7.4 5.3 5.3"/>',
 "check": '<path d="m5 12.5 4.5 4.5L19 7.5"/>',
 "clock": '<circle cx="12" cy="12" r="8.5"/><path d="M12 7.5V12l3 2"/>',
 "alert": '<path d="M12 4 2.5 20h19z"/><path d="M12 10v4.5M12 17.5v.01"/>',
 "wrench": '<path d="M14.5 6.5a4 4 0 0 0 5 5L12 19a2.1 2.1 0 0 1-3-3l7.5-7.5a4 4 0 0 1-2-2Z"/>',
 "user": '<circle cx="12" cy="8" r="4"/><path d="M4 21c1.2-4 4.3-6 8-6s6.8 2 8 6"/>',
 "bed": '<path d="M3 18V7M3 14h18v4M21 14v-2a3 3 0 0 0-3-3h-7v5"/><circle cx="7" cy="11" r="2"/>',
 "arrow": '<path d="M5 12h14M13 6l6 6-6 6"/>',
 "back": '<path d="M19 12H5M11 6l-6 6 6 6"/>',
 "phone": '<path d="M5 4h4l2 5-2.5 1.5a11 11 0 0 0 5 5L15 13l5 2v4a2 2 0 0 1-2 2A16 16 0 0 1 3 6a2 2 0 0 1 2-2Z"/>',
 "chev": '<path d="m9 6 6 6-6 6"/>',
}
SPRITE = '<svg width="0" height="0" style="position:absolute" aria-hidden="true">' + "".join(
    f'<symbol id="{k}" viewBox="0 0 24 24">{v}</symbol>' for k, v in I.items()) + "</svg>"
def ic(n, extra=""): return f'<svg class="i" aria-hidden="true"{extra}><use href="#{n}"/></svg>'

FRONT_DESK_MENU = [("", [("Home", "home", "today")]),
            ("Front desk", [("Today's guests", "checkin", "desk"), ("Rooms", "rooms", "rooms"), ("Bookings", "bed", "bookings"),
                            ("New booking", "plus", "new"), ("Guests", "user", "guests"), ("Parking", "car", "parking")]),
            ("Rooms & cleaning", [("Housekeeping", "broom", "hk"), ("Maintenance", "wrench", "maint")]),
            ("Bar & kitchen", [("Bar & restaurant", "food", "pos"), ("Kitchen", "fire", "kitchen")]),
            ("Store", [("Stock", "box", "stock")]),
            ("Money", [("Cash shift", "cash", "shift"), ("Close the day", "money", "close")]),
            ("Reports", [("Reports", "chart", "reports")]),
            ("Setup", [("Setup", "gear", "setup")])]
COOK_MENU = [("Bar & kitchen", [("Kitchen", "fire", "kitchen")]),
             ("Rooms & cleaning", [("Report a fault", "wrench", "maint")]),
             ("Store", [("Ask the store", "box", "stock")])]
def nav(current, secs=None):
    secs = secs or FRONT_DESK_MENU
    h = ""
    for title, links in secs:
        if title: h += f'<div class="navsec">{title}</div>'
        for label, icon, key in links:
            cur = ' aria-current="page"' if key == current else ""
            h += f'<a href="#"{cur}>{ic(icon)}<span>{label}</span></a>'
    return h

def page(title, current, body, theme="light", bottom=None, sticky="", menu=None):
    bottom = bottom or [("Home", "home", "today"), ("Check in", "checkin", "desk"), ("Rooms", "rooms", "rooms"), ("Bookings", "bed", "bookings")]
    bb = "".join(f'<a href="#"{" aria-current=page" if k == current else ""}>{ic(i)}<span>{l}</span></a>' for l, i, k in bottom)
    return f'''<!DOCTYPE html>
<html lang="en" data-theme="{theme}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{title} · mock</title><link rel="stylesheet" href="mock.css"></head><body>
{SPRITE}
<div class="shell">
  <aside class="side" aria-label="Menu">
    <div class="brand"><div class="logo">PV</div><div><b>Palm View Hotel</b><small>Amaka · Front desk</small></div></div>
    <nav class="nav">{nav(current, menu)}</nav>
  </aside>
  <div class="main">
    <header class="top">
      <span class="hotel hide-desk">Palm View Hotel</span>
      <label class="search">{ic("search")}<input placeholder="Find a guest, room or booking code" aria-label="Find a guest, room or booking code"></label>
      <div class="end">
        <span class="link hide-phone"><i></i>Online</span>
        <button class="iconbtn phonesearch" aria-label="Find a guest, room or booking code">{ic("search")}</button>
        <button class="iconbtn" aria-label="Notifications, 2 unread">{ic("bell")}<span class="dot">2</span></button>
        <span class="avatar hide-phone" aria-label="Amaka, your account">A</span>
      </div>
    </header>
    <main class="page">{body}</main>
  </div>
</div>
{sticky}
<nav class="bottombar" aria-label="Shortcuts">{bb}<a href="#">{ic("menu")}<span>Menu</span></a></nav>
</body></html>'''

# ---------- 1. Today (front desk home) ----------
today = f'''
<div class="pagehead">
  <div><h1>Good afternoon, Amaka</h1><p class="sub">Sunday 13 December · 4 guests in, 8 rooms free <span class="help" aria-label="Help for this screen">?</span></p></div>
</div>
<section aria-labelledby="todo"><h2 id="todo" style="margin-bottom:12px">What do you want to do?</h2>
<div class="tiles">
  <a class="tile first" href="#"><span class="ic">{ic("checkin")}</span><b>Check in</b><span class="n"><strong>2</strong>arriving today</span></a>
  <a class="tile" href="#"><span class="ic">{ic("plus")}</span><b>Walk-in / New booking</b><span class="n"><strong>8</strong>rooms free tonight</span></a>
  <a class="tile" href="#"><span class="ic">{ic("cash")}</span><b>Take payment</b><span class="n"><strong>3</strong>guests owe ₦64,500</span></a>
  <a class="tile" href="#"><span class="ic">{ic("checkout")}</span><b>Check out</b><span class="n"><strong>1</strong>leaving today</span></a>
  <a class="tile" href="#"><span class="ic">{ic("rooms")}</span><b>Rooms</b><span class="n"><strong>3</strong>need cleaning</span></a>
  <a class="tile" href="#"><span class="ic">{ic("car")}</span><b>Parking</b><span class="n"><strong>4</strong>cars in</span></a>
</div></section>
<div class="alert" role="status">{ic("alert")}<span><b>2 stock items are running low:</b> toilet rolls and rice.</span><a href="#">See stock</a></div>
<div class="cols">
  <section class="card" aria-labelledby="arr">
    <div class="cardhead"><h2 id="arr">Arriving today</h2><span class="chip plain">2 guests</span></div>
    <div class="list">
      <div class="item"><span class="roomno">104</span><div class="who"><b>Ngozi Adeyemi</b><span>Standard · 2 nights · pays at hotel</span></div><a class="btn" href="#">Check in</a></div>
      <div class="item"><span class="roomno">202</span><div class="who"><b>Ibrahim Musa</b><span>Deluxe · 1 night · paid online ₦45,000</span></div><a class="btn" href="#">Check in</a></div>
    </div>
  </section>
  <section class="card" aria-labelledby="dep">
    <div class="cardhead"><h2 id="dep">Leaving today</h2><span class="chip plain">1 guest</span></div>
    <div class="list">
      <div class="item"><span class="roomno">102</span><div class="who"><b>Chinedu Okafor</b><span>Leaves by 12:00 pm · owes ₦25,000</span></div>
        <span class="chip warn">{ic("cash")}Owes</span></div>
      <div class="item"><span class="roomno">103</span><div class="who"><b>Emeka Nwosu</b><span>Left at 10:42 am</span></div>
        <span class="chip good">{ic("check")}Paid, out</span></div>
    </div>
  </section>
</div>'''
(OUT / "today.html").write_text(page("Home", "today", today))

# ---------- 2. New booking, step 2 of 4 ----------
newb = f'''
<div class="pagehead"><div><h1>New booking <span class="help" aria-label="Help for this screen">?</span></h1><p class="sub">Walk-in guest, checking in now</p></div></div>
<p class="hide-desk" style="font-weight:600">Step 2 of 4: Guest</p>
<ol class="steps" aria-label="Steps">
  <li class="done"><span>1. Room and nights</span></li><li aria-current="step"><span>2. Guest</span></li><li><span>3. Payment</span></li><li><span>4. Check and save</span></li>
</ol>
<div class="split">
  <section class="card stack" aria-labelledby="who">
    <h2 id="who">Who is staying?</h2>
    <div class="field"><label for="n">Guest's full name</label><input class="input" id="n" value="Kelechi Uche"></div>
    <div class="field"><label for="p">Phone number</label>
      <div class="input err"><span class="pre">+234</span><input id="p" value="813 777 88" style="border:0;background:transparent;font:inherit;color:inherit;flex:1;min-width:0;outline:none" aria-describedby="perr"></div>
      <span class="errmsg" id="perr">{ic("alert", ' style="width:16px;height:16px"')}This number is too short. It should have 10 digits after +234.</span></div>
    <div class="field"><label>How many guests?</label>
      <div class="choice" role="radiogroup" aria-label="Guests">
        <div class="opt" role="radio" aria-checked="true" tabindex="0"><b>1 adult</b><span>Usual</span></div>
        <div class="opt" role="radio" aria-checked="false" tabindex="-1"><b>2 adults</b><span>Room sleeps 2</span></div>
        <div class="opt hide-phone" role="radio" aria-checked="false" tabindex="-1"><b>Adults + children</b><span>Choose numbers</span></div>
        <div class="opt hide-phone" role="radio" aria-checked="false" tabindex="-1"><b>Returning guest</b><span>Find by phone</span></div>
      </div></div>
    <details class="more"><summary>{ic("chev")} ID, address and the police register (can be added later)</summary></details>
    <div class="actionbar hide-phone"><a class="btn quiet" href="#">{ic("back")}Back</a><a class="btn main big" href="#">Next: payment {ic("arrow")}</a></div>
  </section>
  <aside class="card summary" aria-labelledby="sum">
    <div class="cardhead"><h2 id="sum">This booking</h2><a class="btn quiet" href="#">Change</a></div>
    <dl>
      <dt>Room</dt><dd>105 · Standard</dd>
      <dt>Room ready</dt><dd><span class="chip good">{ic("check")}Clean</span></dd>
      <dt>Arrives</dt><dd>Sun 13 Dec, now</dd>
      <dt>Leaves</dt><dd>Mon 14 Dec, by 12:00 pm</dd>
      <dt>Nights</dt><dd>1</dd>
      <dt>Price per night</dt><dd>₦25,000</dd>
    </dl>
    <div class="total"><span>To pay</span><span class="num">₦25,000</span></div>
  </aside>
</div>'''
sticky = f'<div class="sticky hide-desk"><a class="btn" href="#">{ic("back")}Back</a><a class="btn main" href="#">Next: payment</a></div>'
(OUT / "new-booking.html").write_text(page("New booking", "new", newb, sticky=sticky))

# ---------- 3. Kitchen (dark) ----------
def line(qty, name, state, note=""):
    btn = {"new": '<button class="btn strong">Start</button>', "cooking": '<button class="btn strong">Ready</button>',
           "ready": f'<span class="chip good">{ic("check")}Ready</span>'}[state]
    n = f'<span class="note">{note}</span>' if note else ""
    return f'<div class="tl"><div class="what"><b>{qty} × {name}</b>{n}</div>{btn}</div>'
def ticket(table, who, mins, lines, late=False):
    badge = f'<span class="chip warn">{ic("clock")}{mins} min</span>' if late else f'<span class="chip plain">{ic("clock")}{mins} min</span>'
    return f'''<article class="ticket{' late' if late else ''}" aria-label="{table}"><div class="th"><div><b>{table}</b><div class="meta">{who}</div></div>{badge}</div>{"".join(lines)}</article>'''
kitchen = f'''
<div class="pagehead">
  <div><h1>Kitchen <span class="help" aria-label="Help for this screen">?</span></h1><p class="sub">Newest at the end · tap a dish when you start it and when it is ready</p></div>
  <div class="seg" role="group" aria-label="Show"><button aria-pressed="true">To cook<span class="c">5</span></button><button aria-pressed="false">Ready<span class="c">2</span></button><button aria-pressed="false" class="hide-phone">Served</button></div>
</div>
<div class="tickets">
  {ticket("Table 3", "Restaurant · Tunde", 18, [line(1, "Grilled fish", "cooking", "No pepper, please"), line(2, "Fried plantain", "new")], late=True)}
  {ticket("Table 1", "Restaurant · Tunde", 7, [line(2, "Jollof rice &amp; chicken", "new"), line(1, "Pepper soup", "ready")])}
  {ticket("Room 201", "Room service · Fatima Bello", 3, [line(1, "Pepper soup", "new")])}
  {ticket("Pool", "Pool bar · Grace", 1, [line(3, "Suya", "new")])}
</div>'''
kb = [("To cook", "fire", "kitchen"), ("Ready", "check", "ready"), ("Faults", "wrench", "maint"), ("Store", "box", "stock")]
(OUT / "kitchen.html").write_text(page("Kitchen", "kitchen", kitchen, theme="dark", bottom=kb, menu=COOK_MENU).replace("Amaka · Front desk", "Kemi · Kitchen").replace("Good afternoon, Amaka", "").replace('aria-label="Amaka, your account">A<', 'aria-label="Kemi, your account">K<'))
print("written")
