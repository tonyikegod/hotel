# ==== register a hotel ====
g = phone()
def nxt():
    g.locator("#wizard .go button:not([name=back])").last.click(); g.wait_for_load_state(); g.wait_for_timeout(400)
NEXT = "#wizard .go button:not([name=back])"
g.goto(U + "/signup"); g.fill("[name=phone]", "0803 123 4567"); g.check("[name=consent]"); shot(g, "reg-phone", NEXT, 520); nxt()
g.fill("[name=code]", sms()); shot(g, "reg-code", NEXT, 480); nxt()
g.fill("[name=name]", "Palmview Hotel"); g.wait_for_timeout(900); shot(g, "reg-name", ".yourpage", 800); nxt()
g.fill("[name=owner]", "Ngozi Adeyemi"); g.fill("[name=password]", PASS); nxt()
g.check("[value=cloud]"); shot(g, "reg-plan", None, 680); nxt()
g.fill("[name=address]", "14 Sample Road"); g.fill("[name=area]", "Ikeja GRA"); g.fill("[name=city]", "Ikeja"); g.select_option("[name=state]", "Lagos"); nxt()
shot(g, "reg-pin", "#gps", 560, hide=["#place-say"])
g.evaluate("document.querySelector('.exact').open=true"); g.fill("#lat", "6.5839"); g.fill("#lng", "3.3589"); nxt()
g.set_input_files("#photo-file", [str(pics["front"]), str(pics["blue"])]); g.wait_for_timeout(1500)
if g.locator("#photo-send").is_visible(): g.click("#photo-send"); g.wait_for_timeout(1500)
shot(g, "reg-photo", NEXT, 844); nxt()
shot(g, "reg-review", NEXT, 844); nxt()
shot(g, "reg-done", g.get_by_role("link", name="Go to your dashboard"), 560)

# ==== first set-up ====
STAFF = U + "/h/palmviewhotel/staff/"
def signin(g, user, word, keep=None):
    g.goto(STAFF); g.wait_for_timeout(900); g.locator("input:visible").nth(0).fill(user); g.locator("input:visible").nth(1).fill(word)
    if keep: shot(g, keep, g.get_by_role("button", name="Log in"), 800, top=0, y0=400)
    g.get_by_role("button", name="Log in").click(); g.wait_for_timeout(2200)
def staff(g, view, wait=1300):
    g.goto(STAFF + "#/" + view); g.wait_for_timeout(wait)
def by(g, words, tag="button"): return g.locator(tag + ":visible", has_text=words).first
def center(loc): loc.evaluate("e=>e.scrollIntoView({block:'center'})"); return loc
signin(g, "admin", PASS, "set-login")
staff(g, "setup")
g.fill("input[x-model='rt.name']", "Standard"); g.fill("input[x-model='rt.rate']", "25000"); g.locator("input[x-model='rt.capacity']").fill("2")
shot(g, "set-type", "input[x-model='rt.rate']", 700, top="input[x-model='rt.name']")
uicheck.seed(U + "/h/palmviewhotel/staff")
g.reload(); g.wait_for_timeout(1500); staff(g, "setup"); g.locator(".pick select:visible").select_option("rooms"); g.wait_for_timeout(500); by(g, "Add a room").click()
g.fill("input[x-model='rm.number']", "109"); shot(g, "set-room", "form:visible button.btn", 700, top="input[x-model='rm.number']")
g.locator(".pick select:visible").select_option("staff"); g.wait_for_timeout(600); by(g, "Add a person").click()
g.fill("input[x-model='sf.username']", "blessing"); g.fill("input[x-model='sf.full_name']", "Blessing John"); g.fill("input[x-model='sf.password']", "a-new-password")
shot(g, "set-staff", g.locator("select[x-model='sf.role']"), 640, top="input[x-model='sf.username']")

# ==== the owner's dashboard ====
o = phone(); o.goto(U + "/owner/"); o.wait_for_timeout(900); o.locator("input:visible").nth(0).fill("0803 123 4567"); o.locator("input:visible").nth(1).fill(PASS)
o.get_by_role("button", name="Log in").click(); o.wait_for_timeout(1800)
def desk(tab, wait=1500): o.goto(U + "/owner/?desk=" + tab); o.wait_for_timeout(wait)
desk("page"); inp = o.locator("input[type=file]"); 
inp.nth(2).set_input_files(str(pics["blue"])); o.wait_for_timeout(1800); inp.nth(3).set_input_files(str(pics["gold"])); o.wait_for_timeout(1800); o.wait_for_timeout(4000)
r = o.locator("label:visible", has_text="Add photos").nth(1); center(r); shot(o, "set-photos", r, 700)
desk("transfers"); f = o.locator("input:visible"); f.nth(0).fill("Sample Bank"); f.nth(1).fill("0000000000"); f.nth(2).fill("Palmview Hotel Ltd")
o.get_by_text("Add your bank account").first.evaluate("e=>scrollTo(0,e.getBoundingClientRect().top+scrollY-110)"); shot(o, "set-bank", None, 640)
desk("listing"); shot(o, "set-listing", o.get_by_text("Listed in the directory").first, 480)

# ==== a hotel posts a job ====
desk("overview"); o.locator("nav button:visible", has_text="More").last.click(); o.wait_for_timeout(600); shot(o, "hire-menu", o.locator("a:visible", has_text=re.compile(r"^\s*Jobs")).last, 844)
desk("jobs"); shot(o, "hire-start", o.get_by_role("button", name="Post a job"), 460)
o.get_by_role("button", name="Post a job").click(); o.wait_for_timeout(500)
o.fill("input[x-model='jbForm.title']", "Receptionist"); o.select_option("select[x-model='jbForm.role']", "front_desk")
shot(o, "hire-form", None, 760)
o.fill("input[x-model='jbForm.pay_min']", "90000"); o.fill("input[x-model='jbForm.pay_max']", "120000")
o.fill("textarea[x-model='jbForm.details']", "Morning and evening shifts. Welcome guests, answer the phone and take payments. Computer skills help. Start in January.")
center(o.get_by_role("button", name="Post the job")); o.evaluate("scrollBy(0,130)"); shot(o, "hire-send", o.get_by_role("button", name="Post the job"), 760)
o.get_by_role("button", name="Post the job").click(); o.wait_for_timeout(1500)

# ==== the guest ====
v = phone(); v.goto(U + "/"); shot(v, "book-search", "form.trip", 580)
v.goto(U + "/find?q=Ikeja"); shot(v, "book-list", v.get_by_role("link", name="Check availability").first, 775)
v.goto(U + "/h/palmviewhotel/"); v.wait_for_timeout(700)
r = v.get_by_text("Book this room").first; center(r); shot(v, "book-room", r, 520)
r.click(); v.wait_for_timeout(600); v.locator("[name=name]:visible").first.fill("Chinedu Okafor"); v.locator("[name=phone]:visible").first.fill("0803 123 4567")
send = v.locator("form[action$=book] button:visible").first; v.locator("details[open] .review-cost").first.evaluate("e=>e.scrollIntoView({block:'start'})"); shot(v, "book-form", send, 814)
send.click(); v.wait_for_timeout(1800); shot(v, "book-done", None, 740)
v.goto(U + "/directory/Lagos"); v.wait_for_timeout(500); v.get_by_text("Palm Court Hotel").first.click(); v.wait_for_timeout(900)
shot(v, "book-call", v.locator("a:visible", has_text=re.compile("^Call")).last, 780)

# ==== looking for work ====
w = phone(); w.goto(U + "/jobs"); w.select_option("[name=role]", "front_desk"); w.select_option("[name=state]", "Lagos"); shot(w, "job-find", w.get_by_role("button", name="Find jobs"), 640)
w.get_by_role("button", name="Find jobs").click(); w.wait_for_timeout(900); ap_ = w.locator(".jx-apply").first; center(ap_); shot(w, "job-list", ap_, 760)
ap_.click(); w.wait_for_timeout(900); w.fill("#apply [name=name]", "Blessing John"); w.fill("#apply [name=phone]", "0803 123 4568"); w.fill("#apply [name=town]", "Agege")
if w.locator("#apply [name=note]").count(): w.fill("#apply [name=note]", "Two years on the front desk of a guest house. I can start in January.")
bt = w.locator("#apply button:visible").last; shot(w, "job-apply", bt, 740, top="#apply"); bt.click(); w.wait_for_timeout(1000); shot(w, "job-sent", None, 460, top="#apply")
w.goto(U + "/jobs/post"); w.fill("[name=name]", "Blessing John"); w.fill("[name=phone]", "0803 123 4568"); w.select_option(".contact-form [name=role]", "front_desk"); w.select_option(".contact-form [name=state]", "Lagos"); w.fill(".contact-form [name=town]", "Agege")
w.fill("[name=details]", "Two years at a guest house. I can start at once."); w.check("[name=agree]")
bt = w.get_by_role("button", name="Text me a code"); center(bt); w.evaluate("scrollBy(0,-130)"); shot(w, "job-post", bt, 760)
bt.click(); w.wait_for_timeout(900); w.fill("[name=code]", sms()); shot(w, "job-code", w.get_by_role("button", name="Post it"), 520)
w.get_by_role("button", name="Post it").click(); w.wait_for_timeout(1000);

# ==== the hotel hears back ====
desk("jobs"); shot(o, "hire-live", None, 600)
o.locator("button:visible", has_text=re.compile("^Applications")).first.click(); o.wait_for_timeout(900); shot(o, "hire-apps", o.locator("a:visible", has_text=re.compile("^Call")).first, 520)
o.get_by_role("tab", name="Find staff").click(); o.wait_for_timeout(900); r = o.locator("a:visible", has_text=re.compile("^Call")).first; center(r); shot(o, "hire-people", r, 760)

# ==== the front desk ====
d = phone(); signin(d, "amaka", "pass-amaka-12")
shot(d, "desk-home", None, 740)
staff(d, "today"); shot(d, "desk-in", by(d, "Check in"), 740)
staff(d, "new"); shot(d, "desk-new", None, 660)
staff(d, "bills"); shot(d, "desk-pay", by(d, "Take payment", "a"), 740)
by(d, "Take payment", "a").click(); d.wait_for_timeout(1500); r = by(d, "Take ₦"); center(r); shot(d, "desk-take", r, 700)
r.click(); d.wait_for_timeout(2000); d.evaluate("scrollTo(0,0)"); shot(d, "desk-out", by(d, "Check out"), 640)
