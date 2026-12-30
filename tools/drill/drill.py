#!/usr/bin/env python3
"""A recovery drill on this very machine (T174), with made-up data only.

  python tools/drill/drill.py path/to/hms

Killing a program is close to a power cut, not the same: what the system had not
yet written to the disk itself is only tested by pulling the plug.

It starts the hotel program in a folder whose name has a space and an accent,
as on real Windows PCs, works as a front desk, stops it as a power cut would
(twice, in the middle of bookings), checks that everything the desk was told
is saved is still there, backs up, restores into an empty folder, starts the
restored copy and compares. It then checks what must be refused: a folder that
has data, and a damaged backup. It prints how long each step took.

Never point it at a hotel's own folder: it makes its own, in a temporary one.
"""
import json, os, pathlib, platform, shutil, socket, subprocess, sys, tempfile, threading, time, urllib.error, urllib.request

PW = "drill-password-1"
net = urllib.request.build_opener(urllib.request.ProxyHandler({}))
took = []


def step(name, began):
    took.append((name, time.time() - began))
    print(f"ok  {name}: {time.time() - began:.1f} s", flush=True)


class Desk:
    def __init__(self, exe, data):
        with socket.socket() as s:
            s.bind(("127.0.0.1", 0))
            self.port = s.getsockname()[1]
        self.url, self.token, self.log = f"http://127.0.0.1:{self.port}", "", open(str(data) + ".log", "ab")
        self.proc = subprocess.Popen([exe, "edge", "-data", str(data), "-listen", f"127.0.0.1:{self.port}", "-admin-password", PW], stdout=self.log, stderr=self.log)
        for _ in range(300):
            try:
                self.token = self("POST", "/api/v1/auth/login", {"username": "admin", "password": PW})["token"]
                return
            except (urllib.error.URLError, OSError):
                if self.proc.poll() is not None:
                    raise SystemExit("the program stopped while starting; see its log:\n" + open(str(data) + ".log", errors="replace").read()[-2000:])
                time.sleep(0.1)
        raise SystemExit("the program did not start")

    def __call__(self, method, path, body=None):
        r = urllib.request.Request(self.url + path, method=method, data=None if body is None else json.dumps(body).encode(),
                                   headers={"Content-Type": "application/json", **({"Authorization": "Bearer " + self.token} if self.token else {})})
        return json.loads(net.open(r, timeout=20).read() or b"null")

    def cut(self):  # no warning, as when the light goes
        self.proc.kill()
        self.proc.wait()
        self.log.close()


def main():
    exe = str(pathlib.Path(sys.argv[1]).resolve())
    work = pathlib.Path(tempfile.mkdtemp(prefix="hms drill é "))
    data = work / "Hôtel data"
    print(f"{platform.platform()}, {platform.machine()}", flush=True)
    t = time.time()
    d = Desk(exe, data)
    step("fresh start and first sign-in", t)

    today = d("GET", "/api/v1/today")["date"]
    rt = d("POST", "/api/v1/room-types", {"name": "Standard", "rate_kobo": 2500000, "sell_online": True})
    rooms = [d("POST", "/api/v1/rooms", {"number": str(100 + i), "room_type_id": rt["id"], "active": True})["id"] for i in range(1, 41)]
    saved, days = {}, [time.strftime("%Y-%m-%d", time.gmtime(time.mktime(time.strptime(today, "%Y-%m-%d")) + 86400 * k + 43200)) for k in range(12)]
    jobs = [(r, k) for k in range(10) for r in rooms]

    for cut in (1, 2):
        stop = threading.Event()

        def work_on():
            while jobs and not stop.is_set():
                r, k = jobs.pop()
                try:
                    b = d("POST", "/api/v1/bookings", {"room_id": r, "check_in": days[k], "check_out": days[k + 1], "guest": {"name": f"Guest {r}-{k}", "phone": "08030000000"}})
                    saved[b["ref"]] = b["total_kobo"]  # the desk was told it is saved
                except (urllib.error.URLError, OSError, ValueError):
                    pass
        th = [threading.Thread(target=work_on) for _ in range(4)]
        [x.start() for x in th]
        while len(saved) < 120 * cut and jobs:
            time.sleep(0.002)  # in the middle of the work, not after it
        d.cut()
        stop.set()
        [x.join() for x in th]
        t = time.time()
        d = Desk(exe, data)
        lost = [ref for ref in saved if d("GET", f"/api/v1/bookings/{ref}")["booking"]["total_kobo"] != saved[ref]]
        assert saved and not lost, f"lost after power cut {cut}: {lost}"
        step(f"power cut {cut}: started again, all {len(saved)} saved bookings there, {len(jobs)} not begun", t)

    ref = next(iter(saved))
    d("POST", f"/api/v1/bookings/{ref}/folio", {"kind": "payment", "method": "cash", "amount_kobo": 1000000})
    bill = d("GET", f"/api/v1/bookings/{ref}")
    t = time.time()
    d("POST", "/api/v1/backup", {"folder": ""})
    for _ in range(300):
        copies = sorted(p for p in (data / "backups").glob("20*") if any(p.rglob("*.db")))
        if copies and not d("GET", "/api/v1/backup")["status"].get("running"):
            break
        time.sleep(0.1)
    assert copies, "no backup was made"
    step("backup while the desk is open", t)
    d.cut()

    t = time.time()
    fresh = work / "New computer"
    subprocess.run([exe, "restore", "-from", str(copies[-1]), "-data", str(fresh)], check=True, stdout=subprocess.DEVNULL)
    d = Desk(exe, fresh)
    missing = [r for r in saved if d("GET", f"/api/v1/bookings/{r}")["booking"]["total_kobo"] != saved[r]]
    again = d("GET", f"/api/v1/bookings/{ref}")
    assert not missing and again["balance_kobo"] == bill["balance_kobo"], (missing, again["balance_kobo"])
    step(f"restored on an empty folder, {len(saved)} bookings and the payment there", t)
    d.cut()

    def refused(src, to):
        return subprocess.run([exe, "restore", "-from", str(src), "-data", str(to)], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode != 0
    assert refused(copies[-1], fresh), "restored over a folder that has data"
    bad = work / "damaged"
    shutil.copytree(copies[-1], bad)
    for f in bad.rglob("*.db"):
        b = bytearray(f.read_bytes())
        b[0:64] = os.urandom(64)
        b[len(b) // 2:len(b) // 2 + 8192] = os.urandom(8192)
        f.write_bytes(b)
    assert refused(bad, work / "from damaged"), "a damaged backup was accepted"
    print("ok  refused: a folder with data, a damaged backup")
    line = " | ".join(["Step", "Seconds"])
    out = os.environ.get("GITHUB_STEP_SUMMARY")
    if out:
        with open(out, "a", encoding="utf-8") as f:
            f.write(f"## Drill on {platform.platform()}\n\n| {line} |\n|---|---:|\n" + "".join(f"| {n} | {s:.1f} |\n" for n, s in took))
    shutil.rmtree(work, ignore_errors=True)


main()
