#!/usr/bin/env python3
"""The Windows setup, tried on a real Windows machine (T240).

  python tools/setupcheck/setupcheck.py --dir FOLDER [--only 1,5]

FOLDER holds GHMS-Setup-old.exe, GHMS-Setup.exe, GHMS-Setup-broken.exe,
hms.exe (the new program) and hms-old.exe (one from before the setup existed).
It installs and removes a Windows service, so it only runs on a build machine
that is thrown away afterwards. The platform it connects to is one it starts
itself on this machine: never ghms.ng.
"""
import argparse
import base64
import ctypes
import datetime
import hashlib
import json
import os
import pathlib
import re
import shutil
import socket
import sqlite3
import subprocess
import sys
import time
import urllib.error
import urllib.request

PW = "Desk-password 1é"
KEY = r"HKLM\Software\GHMS"
APP = pathlib.Path(r"C:\Program Files\GHMS")
HOME = pathlib.Path(r"C:\ProgramData\GHMS")
OLDHOME = pathlib.Path(r"C:\HMS")
DESKTOP = pathlib.Path(r"C:\Users\Public\Desktop")
MENU = pathlib.Path(r"C:\ProgramData\Microsoft\Windows\Start Menu\Programs\GHMS")
net = urllib.request.build_opener(urllib.request.ProxyHandler({}))
rows = []


def need(ok, what):
    print(("  ok    " if ok else "  WRONG ") + what, flush=True)
    if not ok:
        raise AssertionError(what)


def run(*cmd, **kw):
    r = subprocess.run([str(c) for c in cmd], capture_output=True, text=True, errors="replace", timeout=kw.pop("timeout", 300), **kw)
    return r.returncode, r.stdout + r.stderr


def http(method, url, body=None, token="", timeout=20):
    r = urllib.request.Request(url, method=method, data=None if body is None else json.dumps(body).encode(), headers={"Content-Type": "application/json", **({"Authorization": "Bearer " + token} if token else {})})
    with net.open(r, timeout=timeout) as res:
        return json.loads(res.read() or b"null")


def until(what, fn, limit=90):
    end = time.monotonic() + limit
    last = None
    while time.monotonic() < end:
        try:
            if fn():
                return need(True, what)
        except Exception as e:  # not up yet
            last = e
        time.sleep(.5)
    need(False, f"{what} ({last})")


class Cloud:
    """A platform of our own, and hotels made straight in its database."""

    def __init__(self, exe, folder):
        self.exe, self.dir, self.proc = work / "platform.exe", folder, None  # a name of its own: tests kill hms.exe
        shutil.copy(exe, self.exe)
        with socket.socket() as s:
            s.bind(("127.0.0.1", 0))
            self.port = s.getsockname()[1]
        self.url = f"http://127.0.0.1:{self.port}"
        self.start()

    def start(self):
        env = {k: v for k, v in os.environ.items() if not k.startswith("HMS_")}
        env["HMS_SECRET"] = "s" * 40
        self.log = open(str(self.dir) + ".log", "ab")
        self.proc = subprocess.Popen([str(self.exe), "cloud", "-data", str(self.dir), "-listen", f"127.0.0.1:{self.port}", "-public-url", self.url, "-backup-dir", "off"], env=env, stdout=self.log, stderr=self.log)
        until("the test platform is up", lambda: net.open(self.url + "/healthz", timeout=2).read() == b"ok")

    def stop(self):
        self.proc.kill()
        self.proc.wait()

    def db(self, q, *a):
        c = sqlite3.connect(self.dir / "control.db", timeout=20)
        try:
            out = c.execute(q, a).fetchall()
            c.commit()
            return out
        finally:
            c.close()

    def hotel(self, slug, name=""):
        self.db("INSERT INTO tenants (slug, name, phone, city, mode, created_at) VALUES (?, ?, '+2348030000000', 'Lagos', 'edge', '2026-12-31T00:00:00Z')", slug, name or "Hotel " + slug.title())
        return slug

    def code(self, slug, hours=24):
        code = "".join("ABCDEFGHJKMNPQRSTUVWXYZ23456789"[b % 31] for b in os.urandom(8))
        code = code[:4] + "-" + code[4:]
        at = datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(hours=hours)
        self.db("INSERT INTO pairing_codes (code_hash, tenant_id, expires_at) SELECT ?, id, ? FROM tenants WHERE slug = ?", hashlib.sha256(code.encode()).hexdigest(), at.strftime("%Y-%m-%dT%H:%M:%SZ"), slug)
        return code

    def paired(self, slug):
        return self.db("SELECT COUNT(*) FROM edge_devices d JOIN tenants t ON t.id = d.tenant_id WHERE t.slug = ? AND d.revoked = 0", slug)[0][0]


class Desk:
    def __init__(self, port=8080, password=PW, user="admin"):
        self.url = f"http://127.0.0.1:{port}"
        self.token = http("POST", self.url + "/api/v1/auth/login", {"username": user, "password": password})["token"]

    def __call__(self, method, path, body=None):
        return http(method, self.url + "/api/v1" + path, body, self.token)

    def fill(self):
        """A room, a guest who paid something, and a second person."""
        t = self("POST", "/room-types", {"name": "Standard", "rate_kobo": 2500000, "sell_online": True})
        room = self("POST", "/rooms", {"number": "101", "room_type_id": t["id"], "active": True})
        day = datetime.date.fromisoformat(self("GET", "/today")["date"])
        b = self("POST", "/bookings", {"room_id": room["id"], "check_in": str(day), "check_out": str(day + datetime.timedelta(days=2)), "guest": {"name": "Ada Obi", "phone": "08030000001"}})
        self("POST", f"/bookings/{b['ref']}/folio", {"kind": "payment", "method": "cash", "amount_kobo": 1000000})
        self("POST", "/staff", {"username": "bisi", "password": "bisi-password", "role": "frontdesk", "full_name": "Bisi"})
        self.ref = b["ref"]
        self.bill = self("GET", f"/bookings/{b['ref']}")
        return self

    def same_as(self, before, staff=True):
        now = self("GET", f"/bookings/{before.ref}")
        need(now["balance_kobo"] == before.bill["balance_kobo"] and len(now["lines"]) == len(before.bill["lines"]), "the booking and its bill are all there")
        need([r["number"] for r in self("GET", "/rooms")] == ["101"], "the room is there")
        if staff:
            Desk(int(self.url.rsplit(":", 1)[1]), "bisi-password", "bisi")
            need(True, "the other person's login works")


def port_answers(port=8080):
    try:
        return http("GET", f"http://127.0.0.1:{port}/healthz", timeout=2).get("app") == "ghms"
    except Exception:
        return False


def state():
    out = run("sc.exe", "query", "hms-hotel")[1]
    m = re.search(r"STATE\s*:\s*\d+\s+(\w+)", out)
    return m.group(1) if m else "NONE"


def awake():
    """Seconds until sleep while plugged in, as Windows writes it."""
    return re.findall(r": (0x[0-9a-f]{8})", run("powercfg", "/query", "SCHEME_CURRENT", "SUB_SLEEP", "STANDBYIDLE")[1])[-2]


def reg(name):
    code, out = run("reg", "query", KEY, "/v", name, "/reg:64")
    return out.split()[-1] if code == 0 else None


def installer(exe, cloud, code="", *extra, password=PW, wait=90, limit=600):
    """Runs a setup file with no window. Returns its exit code and what it said."""
    log = work / f"setup-{time.time_ns()}.log"
    env = {k: v for k, v in os.environ.items() if not k.startswith("HMS_")}
    env.update({"HMS_SETUP_CODE": code, "HMS_SETUP_PASSWORD": password})
    t = time.monotonic()
    r = subprocess.run([str(exe), "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", f"/LOG={log}", f"/CLOUD={cloud.url if hasattr(cloud, 'url') else cloud}", f"/WAIT={wait}", *extra], env=env, timeout=limit)
    took = time.monotonic() - t
    text = log.read_text(encoding="utf-8-sig", errors="replace")
    if any(x and x in text for x in (code, password)):
        need(False, "neither the code nor the password is in the setup log")
    if "connect=19" in text:  # the platform's own limit on tries from one address
        time.sleep(61)
        return installer(exe, cloud, code, *extra, password=password, wait=wait, limit=limit)
    return r.returncode, text, took


def good(exe, cloud, code="", *extra, **kw):
    n, text, took = installer(exe, cloud, code, *extra, **kw)
    if n != 0 or "result=ok" not in text:
        tail(text)
    need(n == 0 and "GHMS: result=ok" in text, f"setup finished ({took:.0f} s)")
    return text, took


def tail(text):
    print("\n".join("        " + s[25:] for s in text.splitlines() if "GHMS:" in s or "xception" in s or "rror" in s)[-6000:])


def nothing_installed():
    need(state() == "NONE" and not APP.exists(), "nothing was installed")


def wipe():
    """This machine as it was, whatever the last test left."""
    if (APP / "unins000.exe").exists():
        run(APP / "unins000.exe", "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/DELETEDATA=1")
        for _ in range(60):  # it goes on from a copy of itself
            if not (APP / "unins000.exe").exists():
                break
            time.sleep(1)
    run("sc.exe", "stop", "hms-hotel")
    time.sleep(1)
    run("taskkill", "/F", "/IM", "hms-service.exe")
    run("sc.exe", "delete", "hms-hotel")
    for p in (APP, HOME, OLDHOME):
        run("takeown", "/F", p, "/R", "/A", "/D", "Y") if p.exists() else None
        run("icacls", p, "/grant", "*S-1-5-32-544:(OI)(CI)F", "/T", "/C", "/Q") if p.exists() else None
        shutil.rmtree(p, ignore_errors=True)
    run("reg", "delete", KEY, "/f", "/reg:64")


def uninstall(*extra):
    code, _ = run(APP / "unins000.exe", "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", *extra)
    until("the program and its service are gone", lambda: state() == "NONE" and not (APP / "hms.exe").exists() and not (APP / "unins000.exe").exists(), 60)


# ---- the twelve ----

def t1(f, cloud):
    "Clean install, sign in, add a room"
    slug = cloud.hotel("grand")
    text, took = good(f.new, cloud, cloud.code(slug).lower().replace("-", " "))
    f.took = took
    need(state() == "RUNNING", "the service is running")
    d = Desk()
    need(True, "admin signs in with the password chosen in setup")
    d.fill()
    need(True, "a room type, a room and a booking can be added")
    until("the hotel is online on the platform", lambda: d("GET", "/status")["online"])
    owner = run("icacls", HOME / "data")[1]
    need("BUILTIN\\Users" not in owner and "Authenticated Users" not in owner and "Everyone" not in owner and "SYSTEM" in owner, "only administrators and the service can open the records")
    fw = run("netsh", "advfirewall", "firewall", "show", "rule", "name=GHMS hotel system")[1]
    need("8080" in fw and "Private" in fw and "Domain" in fw and "Public" not in fw, "the firewall is open for private and domain networks only")
    need((APP / "Open hotel system.url").read_text().find("localhost:8080") > 0, "the shortcut opens the staff app")
    icon("Hotel Grand")
    v = run("powershell", "-NoProfile", "-Command", f"(Get-Item '{f.new}').VersionInfo | ForEach-Object {{ $_.ProductName + '|' + $_.CompanyName + '|' + $_.FileVersion }}")[1]
    need("GHMS hotel system" in v and "ghms.ng" in v and "101" in v, "the file says its name, publisher and version: " + v.strip())
    need(hashlib.sha256((APP / "hms.exe").read_bytes()).digest() == hashlib.sha256(f.exe.read_bytes()).digest(), "the program installed is the very file that is signed for updates")
    logs = "".join(p.read_text(errors="replace") for p in (HOME / "logs").glob("*"))
    need(PW not in logs, "no password in the program's own logs")


def icon(name):
    """One icon on the desktop and in the Start menu, called what the hotel is called."""
    there = lambda d: sorted(p.stem for p in d.glob("*.lnk") if "ghms" in p.read_bytes().replace(b"\0", b"").lower().decode("latin1"))
    need(there(DESKTOP) == [name] and there(MENU) == [name], f"the desktop and the Start menu have one icon, {name}: {there(DESKTOP)} {there(MENU)}")
    files = list(APP.glob("hotel-*.ico"))
    need(len(files) == 1 and files[0].name.lower() in (DESKTOP / f"{name}.lnk").read_bytes().replace(b"\0", b"").lower().decode("latin1"), f"its picture has a file of its own, {[p.name for p in files]}")
    ico, plain = files[0].read_bytes(), (APP / "ghms.ico").read_bytes()
    need(ico[:4] == b"\0\0\1\0" and len(ico) > 10_000, "it has a picture")
    return ico != plain


def t2(f, cloud):
    "Comes back after a crash, starts with Windows"
    good(f.new, cloud, cloud.code(cloud.hotel("crash")))
    before = Desk().fill()
    need("AUTO_START" in run("sc.exe", "qc", "hms-hotel")[1], "it is set to start with Windows")
    for what in ("the whole program", "only the part that starts it"):
        if what.startswith("the"):
            run("taskkill", "/F", "/IM", "hms.exe")
        else:
            out = run("powershell", "-NoProfile", "-Command", "$p = Get-CimInstance Win32_Process -Filter \"Name='hms.exe' or Name='hms-current.exe'\"; $p | Where-Object { $_.ParentProcessId -notin $p.ProcessId } | ForEach-Object { $_.ProcessId }")[1].split()
            need(len(out) >= 1, "found it")
            run("taskkill", "/F", "/PID", out[0])
        need(not port_answers(), f"killed {what}")
        until("it answers again by itself", port_answers, 90)
    Desk().same_as(before)


def t3(f, cloud):
    "Wrong, used and expired codes, no internet"
    slug = cloud.hotel("tries")
    used = cloud.code(slug)
    cloud.db("UPDATE pairing_codes SET used = 1 WHERE code_hash = ?", hashlib.sha256(used.encode()).hexdigest())
    for code, n, say in (("AAAA-AAAA", 10, "That code isn't right"), (used, 11, "used already"), (cloud.code(slug, -1), 12, "24 hours old")):
        c, text, _ = installer(f.new, cloud, code)
        need(c != 0 and f"connect={n}" in text and say in text, "said: " + say)
        nothing_installed()
        need(not HOME.exists(), "no records or folders were left behind")
    c, text, _ = installer(f.new, "http://127.0.0.1:9", cloud.code(slug))
    need(c != 0 and "connect=14" in text and "can't reach ghms.ng" in text, "said: can't reach ghms.ng")
    nothing_installed()
    for proto in ("UDP", "TCP"):
        run("netsh", "advfirewall", "firewall", "add", "rule", "name=no names", "dir=out", "action=block", "protocol=" + proto, "remoteport=53")
    run("ipconfig", "/flushdns")
    try:
        c, text, _ = installer(f.new, "http://platform.ghms-test.example", cloud.code(slug))
    finally:
        run("netsh", "advfirewall", "firewall", "delete", "rule", "name=no names")
    need(c != 0 and "connect=13" in text and "has no internet" in text, "said: this computer has no internet")
    nothing_installed()
    c, text, _ = installer(f.new, cloud, cloud.code(slug), password="Zq7-xy")
    need(c != 0 and "connect=17" in text, "said: the password is too short")
    good(f.new, cloud, cloud.code(slug))
    Desk()
    need(True, "a try after all of these works")


def t4(f, cloud):
    "Port 8080 is taken"
    other = subprocess.Popen([sys.executable, "-m", "http.server", "8080", "--bind", "127.0.0.1"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        time.sleep(2)
        text, _ = good(f.new, cloud, cloud.code(cloud.hotel("ports")))
        need("port=8081 busy=python" in text, "it named the other program and took 8081")
        Desk(8081)
        need(True, "the staff app answers on 8081")
        need("localhost:8081" in (APP / "Open hotel system.url").read_text(), "the shortcut has the new number")
        need("8081" in run("netsh", "advfirewall", "firewall", "show", "rule", "name=GHMS hotel system")[1], "the firewall has the new number")
        need("-listen :8081" in (APP / "hms-service.xml").read_text(), "the service has the new number")
    finally:
        other.kill()
    run("powershell", "-NoProfile", "-Command", "Get-NetConnectionProfile | Set-NetConnectionProfile -NetworkCategory Public")
    good(f.new, cloud)
    Desk(8081)
    need(True, "a repair later keeps 8081")
    kind = lambda: run("powershell", "-NoProfile", "-Command", "(Get-NetConnectionProfile).NetworkCategory")[1]
    need("Public" in kind(), "a public network is left alone without a yes")
    good(f.new, cloud, "", "/PRIVATE=1")
    need("Private" in kind() and "Public" not in kind(), "with a yes it becomes the hotel's own, on a repair too")
    rules = lambda: run("netsh", "advfirewall", "firewall", "show", "rule", "name=GHMS hotel system")[1]
    need("8081" in rules() and reg("Phones") == "0x1", "staff phones are let in")
    wipe()
    good(f.new, cloud, cloud.code(cloud.hotel("nophones")), "/PHONES=0")
    need("No rules match" in rules() and reg("Phones") == "0x0", "with a no the firewall is left alone")
    good(f.new, cloud)
    need("No rules match" in rules(), "a repair doesn't forget that")
    good(f.new, cloud, "", "/PHONES=1")
    need("8080" in rules(), "a yes later opens it")


def t5(f, cloud):
    "Update keeps everything; never an older one over a newer"
    good(f.old, cloud, cloud.code(cloud.hotel("update")))
    before = Desk().fill()
    before("POST", "/shifts", {"float_kobo": 0})
    c, text, _ = installer(f.new, cloud)
    need(c != 0 and "a cash shift is open" in text and port_answers(), "an open cash shift is not interrupted without being asked")
    text, took = good(f.new, cloud, "", "/INTERRUPT=1")
    need("connect=" not in text, "no code was asked for")
    d = Desk()
    d.same_as(before)
    need(http("GET", d.url + "/healthz")["build"] == 101, "the new version is running")
    need(len(list((HOME / "before-updates").glob("hotel-*.db"))) == 1, "a copy of the records was made first")
    c, text, _ = installer(f.old, cloud)
    need(c != 0 and "a newer version is here" in text, "the older setup file refused")
    need(http("GET", d.url + "/healthz")["build"] == 101, "the newer version is still running")
    rows.append(("update", took))
    icon("Hotel Update")
    # From before the icon had the hotel's name; and a hotel that changed its name.
    for d in (DESKTOP, MENU):
        (d / "Hotel Update.lnk").rename(d / "Open hotel system.lnk")
    run("reg", "delete", KEY, "/v", "Shortcut", "/f", "/reg:64")
    good(f.new, cloud, "", "/INTERRUPT=1")
    icon("Hotel Update")
    run("sc.exe", "stop", "hms-hotel")
    until("stopped", lambda: state() == "STOPPED")
    c = sqlite3.connect(HOME / "data" / "hotel.db")
    c.execute("UPDATE meta SET value = ? WHERE key = 'tenant_name'", ("Ọlá's Inn / Annex: \"Lekki\"",))
    c.commit()
    c.close()
    (DESKTOP / "Ọlá's Inn Annex Lekki.lnk").write_bytes(b"another program's")
    text, _ = good(f.new, cloud, "", "/INTERRUPT=1")
    need("icon=Ọlá's Inn Annex Lekki" in text, "letters of Nigeria's languages come through")
    need(icon("Ọlá's Inn Annex Lekki - GHMS"), "the picture is the hotel's own")
    need((DESKTOP / "Ọlá's Inn Annex Lekki.lnk").read_bytes() == b"another program's", "another program's icon of that name was left alone")
    (DESKTOP / "Ọlá's Inn Annex Lekki.lnk").unlink()


def t6(f, cloud):
    "A new version that can't start"
    good(f.new, cloud, cloud.code(cloud.hotel("broken")))
    before = Desk().fill()
    c, text, _ = installer(f.broken, cloud, wait=25)
    need(c == 31 and "rolledback=1" in text, "setup said it put the old one back")
    d = Desk()
    need(http("GET", d.url + "/healthz")["build"] == 101, "the old version is running again")
    d.same_as(before)
    out = run("reg", "query", r"HKLM\Software\Microsoft\Windows\CurrentVersion\Uninstall\{6C0E6E53-7B0B-4F2B-9A57-6E1B6B8E2A40}_is1", "/v", "DisplayVersion", "/reg:64")[1]
    need("1.0.101" in out, "Windows lists the version that is really here")
    wipe()
    c, text, _ = installer(f.broken, cloud, cloud.code(cloud.hotel("never")), wait=25)
    need(c == 30, "a first install that can't start says so")
    until("and takes itself away again", lambda: state() == "NONE" and not (APP / "hms.exe").exists(), 60)
    text, _ = good(f.new, cloud)
    need("connect=" not in text, "the next try needs no new code")
    Desk()


def t7(f, cloud):
    "An installation made by install.ps1 in C:\\HMS"
    OLDHOME.mkdir()
    shutil.copy(f.oldexe, OLDHOME / "hms.exe")
    shutil.copy(f.winsw, OLDHOME / "hms-service.exe")
    for n in ("install.ps1", "hms-service.xml"):
        shutil.copy(pathlib.Path("deploy/windows") / n, OLDHOME / n)
    c, out = run("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", OLDHOME / "install.ps1", "-CloudUrl", cloud.url, "-PairCode", cloud.code(cloud.hotel("legacy")), "-KeepSleepSettings", timeout=200)
    pw = re.search(r"password (\S+)", out)
    need(c == 0 and pw, "the old way still works")
    until("the old version is running", lambda: net.open("http://127.0.0.1:8080/", timeout=2).status == 200)
    first = Desk(password=pw.group(1))
    first("POST", "/auth/password", {"current": pw.group(1), "new": PW})
    before = Desk().fill()
    c, text, _ = installer(f.broken, cloud, wait=25)
    need(c == 31, "a version that can't start was undone")
    Desk().same_as(before)
    need((OLDHOME / "hms.exe").exists() and not APP.exists(), "the old folder is in use again and no second program is left")
    text, _ = good(f.new, cloud)
    need("connect=" not in text, "no code was asked for")
    d = Desk()
    d.same_as(before)
    need(http("GET", d.url + "/healthz")["build"] == 101, "the new version is running")
    need((OLDHOME / "data" / "hotel.db").exists() and not (OLDHOME / "hms.exe").exists(), "the records stayed in C:\\HMS\\data; the program moved to Program Files")
    need("HMS hotel server" not in run("netsh", "advfirewall", "firewall", "show", "rule", "name=HMS hotel server")[1], "the old firewall rule is gone")


def t8(f, cloud):
    "Replacing a computer"
    slug = cloud.hotel("replace")
    good(f.new, cloud, cloud.code(slug))
    before = Desk().fill()
    until("everything has reached the platform", lambda: before("GET", "/status")["changes_waiting_upload"] == 0)
    run("sc.exe", "stop", "hms-hotel")
    until("the old computer is off", lambda: state() == "STOPPED")
    old = work / "old computer"
    shutil.copytree(HOME / "data", old)
    wipe()
    good(f.new, cloud, cloud.code(slug), "/RESTORE=1", password="another-password")
    d = Desk(password="another-password")
    d.same_as(before, staff=False)
    need(cloud.paired(slug) == 1, "one computer is connected")
    env = {k: v for k, v in os.environ.items() if not k.startswith("HMS_")}
    p = subprocess.Popen([str(f.exe), "edge", "-data", str(old), "-listen", "127.0.0.1:8099", "-backup-dir", "off"], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        until("the old computer starts again", lambda: port_answers(8099))
        time.sleep(4)
        s = Desk(8099)("GET", "/status")
        need(not s["online"] and "rejected" in s["link_error"], "the old computer is locked out")
    finally:
        subprocess.run(["taskkill", "/F", "/T", "/PID", str(p.pid)], capture_output=True)
    c, text, _ = installer(f.new, cloud, cloud.code(slug), "/RESTORE=1")
    need(c == 0 and "connect=" not in text, "asking again on a computer in use changes nothing")
    Desk(password="another-password").same_as(before, staff=False)


def t9(f, cloud):
    "Removing keeps the records"
    run("powercfg", "/change", "standby-timeout-ac", "30")
    before_sleep = awake()
    good(f.new, cloud, cloud.code(cloud.hotel("refuse")), "/SLEEP=0")
    need(awake() == before_sleep, "sleep is left alone when the owner says no")
    wipe()
    good(f.new, cloud, cloud.code(cloud.hotel("remove")), "/SLEEP=1")
    need(awake() == "0x00000000", f"it stays awake while plugged in (it was {before_sleep})")
    before = Desk().fill()
    need(reg("DataDir") is not None, "it remembers where the records are")
    uninstall()
    need((HOME / "data" / "hotel.db").exists(), "the records are still here")
    need("No rules match" in run("netsh", "advfirewall", "firewall", "show", "rule", "name=GHMS hotel system")[1], "the firewall rules are gone")
    need(not (DESKTOP / "Hotel Remove.lnk").exists() and not MENU.exists(), "the icons are gone")
    need(awake() == before_sleep and reg("SleepAC") is None, "the sleep setting was put back")
    text, _ = good(f.new, cloud)
    need("connect=" not in text, "installing again needed no code")
    Desk().same_as(before)


def t10(f, cloud):
    "Removing with the box ticked"
    good(f.new, cloud, cloud.code(cloud.hotel("delete")))
    Desk().fill()
    uninstall("/DELETEDATA=1")
    until("the records and every folder are gone", lambda: not HOME.exists() and not APP.exists(), 30)
    need(reg("DataDir") is None, "nothing is left in Windows' settings")


def t11(f, cloud):
    "The internet goes off after connecting"
    good(f.new, cloud, cloud.code(cloud.hotel("offline")))
    d = Desk()
    until("online first", lambda: d("GET", "/status")["online"])
    cloud.stop()
    try:
        run("sc.exe", "stop", "hms-hotel")
        until("stopped", lambda: state() == "STOPPED")
        run("sc.exe", "start", "hms-hotel")
        until("it starts without internet", port_answers)
        d = Desk().fill()
        d("POST", f"/bookings/{d.ref}/check-in", {})
        need(d("GET", f"/bookings/{d.ref}")["booking"]["status"] == "checked_in", "a guest can book, pay and check in")
    finally:
        cloud.start()
    until("it connects again by itself", lambda: d("GET", "/status")["online"], 90)


def t12(f, cloud):
    "A Windows account with a space in its name"
    user, pw = "Hotel Owner", "Aa1!" + base64.b32encode(os.urandom(6)).decode().strip("=")
    run("net", "user", user, pw, "/add")
    run("net", "localgroup", "Administrators", user, "/add")
    folder = pathlib.Path(r"C:\Users\Public\Files of Hotel Owner")
    folder.mkdir(exist_ok=True)
    shutil.copy(f.new, folder / "GHMS-Setup.exe")
    (folder / "go.cmd").write_text(f'@echo off\r\nset "HMS_SETUP_CODE={cloud.code(cloud.hotel("space"))}"\r\nset "HMS_SETUP_PASSWORD=plain-password"\r\n"{folder}\\GHMS-Setup.exe" /VERYSILENT /SUPPRESSMSGBOXES /NORESTART "/LOG={folder}\\setup.log" /CLOUD={cloud.url} /WAIT=90\r\necho %errorlevel% %TEMP%> "{folder}\\done.txt"\r\n')
    try:
        c, out = run("schtasks", "/create", "/f", "/tn", "ghms try", "/sc", "once", "/st", "23:59", "/rl", "highest", "/ru", user, "/rp", pw, "/tr", f'"{folder}\\go.cmd"')
        need(c == 0, "a task as that person was made")
        run("schtasks", "/run", "/tn", "ghms try")
        until("setup finished", lambda: (folder / "done.txt").exists() and (folder / "done.txt").read_text().strip() != "", 300)
        said = (folder / "done.txt").read_text()
        if not said.startswith("0 "):
            tail((folder / "setup.log").read_text(encoding="utf-8-sig", errors="replace"))
        need(said.startswith("0 ") and ("Hotel Owner" in said or "HOTELO" in said), "as a person whose folder has a space: " + said.strip())
        Desk(password="plain-password").fill()
        need(True, "the staff app works")
    finally:
        run("schtasks", "/delete", "/f", "/tn", "ghms try")


# ---- the window itself ----

class Window:
    """A setup file opened as a person does, and its window."""

    def __init__(self, f, cloud, exe, log, *extra):
        from PIL import ImageGrab
        self.grab, self.f = ImageGrab.grab, f
        self.u = ctypes.windll.user32
        self.u.SetProcessDPIAware()
        env = {k: v for k, v in os.environ.items() if not k.startswith("HMS_")}
        self.log = work / log
        for h in self.wins():  # a message of the build machine's own, in front of everything
            if self.text(h) == "System Properties":
                self.u.PostMessageW(ctypes.c_void_p(h), 0x0010, 0, 0)
        self.p = subprocess.Popen([str(exe), f"/CLOUD={cloud.url}", f"/LOG={self.log}", "/WAIT=90", *extra], env=env)
        until("the window opens", self.form, 60)
        time.sleep(4)  # until it is drawn

    def text(self, h):
        b = ctypes.create_unicode_buffer(512)
        self.u.SendMessageW(ctypes.c_void_p(h), 0x000D, 512, b)
        return b.value.replace("&", "")

    def kind(self, h):
        b = ctypes.create_unicode_buffer(200)
        self.u.GetClassNameW(ctypes.c_void_p(h), b, 200)
        return b.value

    def box(self, h):
        r = (ctypes.c_long * 4)()
        self.u.GetWindowRect(ctypes.c_void_p(h), ctypes.byref(r))
        return tuple(r)

    def wins(self, parent=None):
        out = []
        cb = ctypes.WINFUNCTYPE(ctypes.c_bool, ctypes.c_void_p, ctypes.c_void_p)(lambda h, _: out.append(h) or True)
        (self.u.EnumChildWindows(ctypes.c_void_p(parent), cb, 0) if parent else self.u.EnumWindows(cb, 0))
        return [h for h in out if self.u.IsWindowVisible(ctypes.c_void_p(h))]

    def form(self):
        return next((h for h in self.wins() if self.kind(h) == "TWizardForm"), None)

    def dialog(self):
        """A message of setup's own, whatever kind of window it is drawn in."""
        def whose(h):
            n = ctypes.c_ulong()
            self.u.GetWindowThreadProcessId(ctypes.c_void_p(h), ctypes.byref(n))
            return n.value
        form = self.form()
        mine = form and whose(form)
        return next((h for h in self.wins() if h != form and mine and whose(h) == mine and self.kind(h) != "TApplication" and self.wins(h)), None)

    def button(self, names, inside=None):
        inside = inside or self.form()
        return next((h for h in (self.wins(inside) if inside else []) if self.text(h).startswith(names) and "Button" in self.kind(h) and self.u.IsWindowEnabled(ctypes.c_void_p(h))), None)

    # A busy computer takes a moment to draw the next page, or this one again
    # after a message: wait for the button, as a person would.
    def press(self, *names, inside=None):
        for _ in range(120):
            h = self.button(names, inside)
            if h:
                self.u.PostMessageW(ctypes.c_void_p(h), 0x00F5, 0, 0)
                time.sleep(1.5)
                return
            time.sleep(.5)
        raise AssertionError("no button " + " or ".join(names))

    def checked(self):
        until("the computer was checked", lambda: self.button(("Next", "Install")), 60)

    def shot(self, name):
        r = (ctypes.c_long * 4)()
        time.sleep(.6)
        self.u.SetForegroundWindow(ctypes.c_void_p(self.dialog() or self.form()))
        time.sleep(.6)
        ctypes.windll.dwmapi.DwmGetWindowAttribute(ctypes.c_void_p(self.form()), 9, ctypes.byref(r), 16)
        self.grab(tuple(r)).save(self.f.shots / f"{name}.png")

    def fill(self, *values):
        edits = []
        for _ in range(60):
            edits = [h for h in self.wins(self.form()) if "Edit" in self.kind(h)] if self.form() else []
            if len(edits) >= len(values):
                break
            time.sleep(.5)
        need(len(edits) >= len(values), f"{len(values)} boxes to fill in")
        for h, v in zip(sorted(edits, key=lambda h: self.box(h)[1]), values):
            self.u.SendMessageW(ctypes.c_void_p(h), 0x000C, 0, v)

    def last(self):
        until("the last page", lambda: self.button(("Finish",)), 240)

    def said(self, what):
        return what in self.log.read_text(encoding="utf-8-sig", errors="replace")

    def close(self):
        run("taskkill", "/F", "/T", "/PID", self.p.pid)


def window(f, cloud):
    "The window, clicked through as an owner would"
    slug = cloud.hotel("window", "Palm Court Hotel")
    w = Window(f, cloud, f.new, "window.log", "/PRIVATE=1")
    try:
        w.shot("1-welcome")
        w.press("Next"); w.checked(); w.shot("2-check")
        need(all(w.said(f"check {n}=1") for n in range(6)), "the system check found nothing wrong here")
        w.press("Next"); w.fill("ABCD-2345", "my-password-1", "my-password-1"); w.shot("3-code")
        w.press("Install")
        until("a wrong code gets a message with Try again", w.dialog, 60)
        w.shot("4-wrong")
        w.press("Go back", inside=w.dialog())
        until("going back closes it", lambda: not w.dialog(), 15)
        w.fill(cloud.code(slug), "my-password-1", "my-password-1")
        w.press("Install")
        time.sleep(4)
        if w.form():
            w.shot("5-installing")
        w.last(); w.shot("6-ready")
        need(w.said("result=ok"), "installed by hand")
        need(any(w.text(h) == "Palm Court Hotel is ready" for h in w.wins(w.form())), "the last page calls the hotel by its name")
        Desk(password="my-password-1").fill()
        need(True, "admin signs in with the password typed in the window")
        need(icon("Palm Court Hotel") and (APP / "hotel-PC.ico").exists(), "the icon has the hotel's initials")
    finally:
        w.close()
    run("powershell", "-NoProfile", "-Command", "(New-Object -ComObject Shell.Application).MinimizeAll(); Start-Sleep 3")
    w.grab().save(f.shots / "7-desktop.png")
    # The same file again: a repair, or an update.
    w = Window(f, cloud, f.new, "again.log")
    try:
        w.shot("8-again")
        w.press("Next"); w.checked(); w.shot("9-again-check")
        need(w.said("check 5=1 The records of Palm Court Hotel are in good order"), "it says whose records are here, and that they are in order")
        w.press("Install"); w.last(); w.shot("10-again-ready")
        need(w.said("result=ok") and not w.said("connect="), "nothing was asked for")
        Desk(password="my-password-1")
        need(True, "the login still works")
    finally:
        w.close()


def trouble(f, cloud):
    "The window on a computer without internet, and with damaged records"
    gone = Cloud.__new__(Cloud)
    gone.url = "http://127.0.0.1:9"
    w = Window(f, gone, f.new, "trouble.log")
    try:
        w.press("Next"); w.checked(); w.shot("11-no-internet")
        need(w.said("check 3=3 ghms.ng can't be reached"), "no way to the platform is said before a code is asked for")
        need(w.button(("Check again",)), "there is a button to look again")
    finally:
        w.close()
    nothing_installed()
    good(f.new, cloud, cloud.code(cloud.hotel("torn")))
    Desk().fill()
    run("sc.exe", "stop", "hms-hotel")
    until("stopped", lambda: state() == "STOPPED")
    db = HOME / "data" / "hotel.db"
    whole = db.read_bytes()
    good_part = len(whole) - 2 * 4096  # what setup reads first is whole; the damage is further on
    db.write_bytes(whole[:good_part] + b"\x5a" * (2 * 4096))
    w = Window(f, cloud, f.new, "torn.log")
    try:
        w.press("Next")
        until("it says that the records are damaged", lambda: w.said("check 5=3"), 60)
        w.shot("12-damaged")
        need(not w.button(("Next", "Install")), "and does not go on")
    finally:
        w.close()
    need(db.read_bytes() == whole[:good_part] + b"\x5a" * (2 * 4096), "the damaged records were left exactly as they are")


def sizes(f, cloud):
    "The window on screens at 150 and 200%"
    run("powershell", "-NoProfile", "-Command", "Set-DisplayResolution -Width 1920 -Height 1080 -Force")
    for letters, name in ((14, "150"), (18, "200")):
        w = Window(f, cloud, f.dir / f"s{letters}" / "GHMS-Setup.exe", f"size{name}.log", "/PRIVATE=1")
        try:
            w.shot(f"at-{name}-1")
            w.press("Next"); w.checked(); w.shot(f"at-{name}-2")
            w.press("Next"); w.fill("ABCD-2345", "my-password-1", "my-password-1"); w.shot(f"at-{name}-3")
            l, t, r, b = w.box(w.form())
            need(r - l <= 1920 and b - t <= 1040, f"it fits on the screen: {r - l} by {b - t}")
            for h in w.wins(w.form()):
                x0, y0, x1, y1 = w.box(h)
                need(x0 >= l and x1 <= r and y1 <= b, f"inside the window: {w.kind(h)} {w.text(h)[:40]}") if not (x0 >= l and x1 <= r and y1 <= b) else None
        finally:
            w.close()
    nothing_installed()


def main():
    global work
    a = argparse.ArgumentParser()
    a.add_argument("--dir", required=True)
    a.add_argument("--only", default="")
    a = a.parse_args()
    if os.name != "nt" or os.environ.get("CI") != "true":
        sys.exit("This installs and removes a Windows service: it only runs on a build machine.")
    d = pathlib.Path(a.dir).resolve()

    class f:
        new, old, broken = d / "GHMS-Setup.exe", d / "GHMS-Setup-old.exe", d / "GHMS-Setup-broken.exe"
        exe, oldexe, winsw = d / "hms.exe", d / "hms-old.exe", d / "WinSW-x64.exe"
        shots, took, dir = d / "shots", 0, d
    f.shots.mkdir(exist_ok=True)
    work = d / "work"
    work.mkdir(exist_ok=True)
    tests = [t1, t2, t3, t4, t5, t6, t7, t8, t9, t10, t11, t12, window, trouble, sizes]
    if a.only:
        tests = [t for t in tests if t.__name__.strip("t") in a.only.split(",") or t.__name__ in a.only.split(",")]
    wrong = []
    cloud = Cloud(f.exe, work / "platform")
    for t in tests:
        print(f"\n== {t.__name__.lstrip('t')}: {t.__doc__}", flush=True)
        began = time.monotonic()
        wipe()
        try:
            t(f, cloud)
        except Exception as e:
            wrong.append(t.__name__)
            print(f"  WRONG {type(e).__name__}: {e}", flush=True)
            for p in sorted(HOME.glob("logs/*")) + sorted(OLDHOME.glob("*.log")):
                print(f"  -- {p.name}\n" + p.read_text(errors="replace")[-1500:])
            last = max(work.glob("*.log"), key=lambda p: p.stat().st_mtime, default=None)
            if last:
                tail(last.read_text(encoding="utf-8-sig", errors="replace"))
        rows.append((f"{t.__name__.lstrip('t')}. {t.__doc__}" + (" — WRONG" if t.__name__ in wrong else ""), time.monotonic() - began))
    wipe()
    cloud.stop()
    if os.environ.get("PRINT_PICTURES"):  # where only the log can be read
        for p in sorted(f.shots.glob("*.png")):
            print(f"PICTURE {p.name} " + base64.b64encode(p.read_bytes()).decode())
    size = f.new.stat().st_size / 1e6
    lines = [f"GHMS-Setup.exe is {size:.1f} MB; a clean install took {f.took:.0f} seconds.", "", "| Test | Seconds |", "|---|---:|"] + [f"| {n} | {s:.0f} |" for n, s in rows]
    print("\n" + "\n".join(lines))
    if os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as out:
            out.write("## The Windows setup, tried\n\n" + "\n".join(lines) + "\n")
    print(f"\n{len(tests) - len(wrong)} right, {len(wrong)} wrong")
    sys.exit(bool(wrong))


if __name__ == "__main__":
    main()
