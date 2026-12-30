#!/usr/bin/env python3
"""Isolated process-stop and backup/restore drill (T174).

Usage: python tools/drill/drill.py path/to/hms
A process kill is not a physical power cut or real signed installer drill.
The script creates its own temporary test folder and never takes hotel data.
On failure retains the synthetic folder/logs for diagnosis.
"""
import concurrent.futures
import datetime
import json
import os
import pathlib
import platform
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request

PW = "drill-password-1"
net = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


class Desk:
    def __init__(self, exe, data):
        with socket.socket() as s:
            s.bind(("127.0.0.1", 0))
            self.port = s.getsockname()[1]
        self.url, self.token = f"http://127.0.0.1:{self.port}", ""
        log_path = pathlib.Path(str(data) + ".log")
        self.log = log_path.open("ab")
        self.proc = None
        try:
            # This isolated edge drill must not inherit production credentials.
            env = {k: v for k, v in os.environ.items() if not k.startswith("HMS_")}
            self.proc = subprocess.Popen(
                [exe, "edge", "-data", str(data), "-listen",
                 f"127.0.0.1:{self.port}", "-admin-password", PW],
                stdout=self.log, stderr=self.log, env=env)
            deadline = time.monotonic() + 60
            while time.monotonic() < deadline:
                try:
                    self.token = self("POST", "/api/v1/auth/login",
                                      {"username": "admin", "password": PW})["token"]
                    return
                except (urllib.error.URLError, OSError):
                    if self.proc.poll() is not None:
                        raise RuntimeError("program stopped during startup; see " + str(log_path))
                    time.sleep(0.1)
            raise RuntimeError("program did not start within 60 seconds")
        except BaseException:
            self.cut()
            raise

    def __call__(self, method, path, body=None):
        request = urllib.request.Request(
            self.url + path, method=method, data=None if body is None else json.dumps(body).encode(),
            headers={"Content-Type": "application/json",
                     **({"Authorization": "Bearer " + self.token} if self.token else {})})
        with net.open(request, timeout=20) as response:
            return json.loads(response.read() or b"null")

    def cut(self):
        if self.proc is not None and self.proc.poll() is None:
            self.proc.kill()
            self.proc.wait(timeout=20)
        self.log.close()


def interrupted_bookings(desk, jobs, days, saved, target, timeout=90):
    """Require target distinct acknowledged bookings, then cut during work.

    A lock guards the queue, acknowledgement set and errors. HTTP errors
    (including 4xx/5xx) are never expected; transport loss is allowed only
    after the test intentionally declares its interruption. A lost response
    might have committed; it is not counted as an acknowledged booking.
    """
    lock = threading.Condition()
    stopping = threading.Event()
    errors = []
    in_flight = 0

    def worker():
        nonlocal in_flight
        while True:
            with lock:
                if stopping.is_set() or not jobs:
                    lock.notify_all()
                    return
                room, k = jobs.pop()
                in_flight += 1
                lock.notify_all()
            try:
                b = desk("POST", "/api/v1/bookings",
                         {"room_id": room, "check_in": days[k], "check_out": days[k + 1],
                          "guest": {"name": f"Guest {room}-{k}", "phone": "08030000000"}})
                with lock:
                    require(b["ref"] not in saved, "duplicate acknowledged booking reference")
                    saved[b["ref"]] = b["total_kobo"]
            except urllib.error.HTTPError as exc:
                with lock:
                    errors.append(f"unexpected HTTP status {exc.code}")
            except (urllib.error.URLError, OSError) as exc:
                with lock:
                    if not stopping.is_set():
                        errors.append(f"transport error before planned interruption: {type(exc).__name__}")
            except Exception as exc:
                with lock:
                    errors.append(f"unexpected booking error: {type(exc).__name__}: {exc}")
            finally:
                with lock:
                    in_flight -= 1
                    lock.notify_all()

    with concurrent.futures.ThreadPoolExecutor(max_workers=4) as pool:
        futures = [pool.submit(worker) for _ in range(4)]
        try:
            with lock:
                deadline = time.monotonic() + timeout
                while not errors and (len(saved) < target or not in_flight):
                    if (not jobs and not in_flight) or time.monotonic() >= deadline:
                        raise RuntimeError(f"did not reach interruption target {target}; {len(saved)} acknowledged")
                    lock.wait(timeout=min(0.1, max(0, deadline - time.monotonic())))
                require(not errors, "; ".join(errors))
                require(len(saved) >= target and in_flight > 0,
                        "interruption needs sufficient acknowledged bookings and work in flight")
                stopping.set()
                lock.notify_all()
            desk.cut()
        finally:
            with lock:
                stopping.set()
                lock.notify_all()
            for f in futures:
                f.result()
    require(not errors, "; ".join(errors))


def check_saved(desk, saved):
    for ref, total in saved.items():
        booking = desk("GET", f"/api/v1/bookings/{ref}")["booking"]
        require(booking["total_kobo"] == total, f"booking total changed after recovery: {ref}")


def run(exe, work):
    data = work / "Hôtel data"
    took = []

    def step(name, began):
        elapsed = time.monotonic() - began
        took.append((name, elapsed))
        print(f"ok  {name}: {elapsed:.1f} s", flush=True)

    desk = None
    try:
        print(f"{platform.platform()}, {platform.machine()}", flush=True)
        t = time.monotonic()
        desk = Desk(exe, data)
        step("fresh start and first sign-in", t)
        today = datetime.date.fromisoformat(desk("GET", "/api/v1/today")["date"])
        days = [(today + datetime.timedelta(days=k)).isoformat() for k in range(12)]
        rt = desk("POST", "/api/v1/room-types",
                  {"name": "Standard", "rate_kobo": 2500000, "sell_online": True})
        rooms = [desk("POST", "/api/v1/rooms", {"number": str(100 + i),
                  "room_type_id": rt["id"], "active": True})["id"] for i in range(1, 41)]
        saved = {}
        jobs = [(r, k) for k in range(10) for r in rooms]
        for cut in (1, 2):
            interrupted_bookings(desk, jobs, days, saved, 120 * cut)
            t = time.monotonic()
            desk = Desk(exe, data)
            check_saved(desk, saved)
            step(f"process stop {cut}: all {len(saved)} acknowledged bookings recovered", t)

        ref = next(iter(saved))
        desk("POST", f"/api/v1/bookings/{ref}/folio",
             {"kind": "payment", "method": "cash", "amount_kobo": 1000000})
        bill = desk("GET", f"/api/v1/bookings/{ref}")
        t = time.monotonic()
        desk("POST", "/api/v1/backup", {"folder": ""})
        copies = []
        ready = False
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            copies = sorted(p for p in (data / "backups").glob("20*") if any(p.rglob("*.db")))
            running = desk("GET", "/api/v1/backup")["status"].get("running")
            if copies and not running:
                ready = True
                break
            time.sleep(0.1)
        require(ready, "backup did not complete within 60 seconds")
        step("backup while the desk is open", t)
        desk.cut()
        desk = None

        t = time.monotonic()
        fresh = work / "New computer"
        subprocess.run([exe, "restore", "-from", str(copies[-1]), "-data", str(fresh)],
                       check=True, stdout=subprocess.DEVNULL, timeout=120)
        desk = Desk(exe, fresh)
        check_saved(desk, saved)
        again = desk("GET", f"/api/v1/bookings/{ref}")
        require(again["balance_kobo"] == bill["balance_kobo"], "restored payment balance differs")
        step(f"restored {len(saved)} acknowledged bookings and payment", t)
        desk.cut()
        desk = None

        def refused(src, to):
            result = subprocess.run([exe, "restore", "-from", str(src), "-data", str(to)],
                                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=120)
            return result.returncode != 0

        require(refused(copies[-1], fresh), "restored over a folder that has data")
        bad = work / "damaged"
        shutil.copytree(copies[-1], bad)
        for f in bad.rglob("*.db"):
            b = bytearray(f.read_bytes())
            b[0:64] = os.urandom(64)
            b[len(b)//2:len(b)//2+8192] = os.urandom(8192)
            f.write_bytes(b)
        require(refused(bad, work / "from damaged"), "a damaged backup was accepted")
        print("ok  refused: a folder with data, a damaged backup")
        out = os.environ.get("GITHUB_STEP_SUMMARY")
        if out:
            with open(out, "a", encoding="utf-8") as f:
                f.write(f"## Drill on {platform.platform()}\n\n| Step | Seconds |\n|---|---:|\n"
                        + "".join(f"| {n} | {s:.1f} |\n" for n, s in took))
    finally:
        if desk is not None:
            desk.cut()


def main():
    exe = str(pathlib.Path(sys.argv[1]).resolve())
    work = pathlib.Path(tempfile.mkdtemp(prefix="hms drill é "))
    try:
        run(exe, work)
    except BaseException:
        print(f"FAILED: retained isolated synthetic data and logs at {work}", file=sys.stderr)
        raise
    else:
        shutil.rmtree(work)


if __name__ == "__main__":
    main()
