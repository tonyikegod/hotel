#!/usr/bin/env python3
"""Search and "near me" on a copy of the real hotel list (#278).

Run it with staging_check.sh, which builds the program and cuts it off from
every network. It reads the real files and writes only in --work. What it
prints has numbers and place names, no guest and no contact of a hotel.
"""
import argparse
import fcntl
import html
import http.client
import json
import os
import random
import re
import secrets
import socket
import sqlite3
import struct
import subprocess
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from urllib.parse import quote

ap = argparse.ArgumentParser(description=__doc__)
for k in ("hms", "work", "guide", "map", "geography"):
    ap.add_argument("--" + k, required=True, type=Path)
ap.add_argument("--port", type=int, default=18931)
a = ap.parse_args()
failed = []
others = [n for _, n in socket.if_nameindex() if n != "lo"]
if others:
    raise SystemExit("This must run cut off from the network, and it sees " + ", ".join(others) + ". Use staging_check.sh.")
with socket.socket() as k:  # a new network starts with even its own loop switched off
    fcntl.ioctl(k, 0x8914, struct.pack("16sh", b"lo", 0x49))  # SIOCSIFFLAGS: up, loopback, running


def check(name, ok, info=""):
    print("  ok  " if ok else "  FAIL", name, "" if ok else info, flush=True)
    if not ok:
        failed.append(name)


def readonly(path):
    return sqlite3.connect(path.resolve(strict=True).as_uri() + "?mode=ro", uri=True)


class Server:
    def __init__(self, geography):
        data = a.work / "data"
        env = dict(PATH=os.environ["PATH"], HOME=str(a.work), HMS_SECRET=secrets.token_hex(32), HMS_DIRECTORY="1", GOMAXPROCS="1", GOMEMLIMIT="400MiB",
                   HMS_GEOGRAPHY_DB=str(geography), HMS_MAP_FILE=str(a.map) if a.map.exists() else "off")
        self.log = open(a.work / "server.log", "a")
        self.p = subprocess.Popen([str(a.hms), "cloud", "-data", str(data), "-listen", f"127.0.0.1:{a.port}", "-domain", "localhost", "-public-url",
                                   f"http://127.0.0.1:{a.port}", "-backup-dir", "off", "-trust-proxy"], env=env, stdout=self.log, stderr=self.log)
        self.n = 0
        for _ in range(600):
            try:
                self.call("GET", "/find")
                return
            except OSError:
                if self.p.poll() is not None:
                    break
                time.sleep(.2)
        raise SystemExit("The copy did not start:\n" + (a.work / "server.log").read_text()[-1500:])

    def call(self, method, path, body=None):
        self.n += 1  # every question from another visitor, so the limit per visitor doesn't count them
        c = http.client.HTTPConnection("127.0.0.1", a.port, timeout=30)
        head = {"X-Forwarded-For": f"10.{self.n >> 16 & 255}.{self.n >> 8 & 255}.{self.n & 255}"}
        if body:
            head["Content-Type"] = "application/x-www-form-urlencoded"
        at = time.perf_counter()
        c.request(method, path, body, head)
        r = c.getresponse()
        text, to = r.read().decode("utf-8", "replace"), r.getheader("Location", "")
        c.close()
        if method == "GET" and r.status in (301, 302, 303, 307, 308) and to:  # a question turned into filters
            ms, code, text = self.call("GET", "/" + to.split("/", 3)[3] if "://" in to else to)
            return (time.perf_counter() - at) * 1000, code, text
        return (time.perf_counter() - at) * 1000, r.status, text

    def find(self, q):
        ms, code, text = self.call("GET", "/find?q=" + quote(q))
        text = re.sub(r"<(script|style|svg|select)[^>]*>.*?</\1>", " ", text[text.find("<main"):text.find("</main>")], flags=re.S)
        return ms, code, re.sub(r"\s+", " ", html.unescape(re.sub(r"<[^>]+>", "", text)))

    def near(self, lat, lng, accuracy=20):
        ms, code, text = self.call("POST", "/api/nearest", f"lat={lat:.5f}&lng={lng:.5f}&accuracy={accuracy}&age_ms=0")
        return ms, code, json.loads(text) if code == 200 else {}

    def memory(self):
        return {k: int(v.split()[0]) // 1024 for k, v in (x.split(":") for x in open(f"/proc/{self.p.pid}/status") if x.startswith(("VmRSS", "VmHWM")))}

    def stop(self):
        self.p.terminate()
        self.p.wait(30)


def times(name, list_, most):
    t = sorted(list_)
    p = [t[min(len(t) - 1, int(len(t) * f))] for f in (.5, .95, .99)]
    check("%s: %d asked, p50 %.0f, p95 %.0f, p99 %.0f ms (wanted: p95 under %d)" % (name, len(t), *p, most), p[1] < most)


print("The files")
(a.work / "data/guide").mkdir(parents=True)
with readonly(a.guide) as src, sqlite3.connect(a.work / "data/guide/guide.db") as dst:
    src.backup(dst, pages=2000, sleep=.01)
    check("the copy of the hotel list is whole", dst.execute("PRAGMA quick_check").fetchone()[0] == "ok")
    print("   ", dst.execute("SELECT count(*) FROM hotels WHERE lifecycle='published'").fetchone()[0], "hotels are public")
    hidden = dst.execute("SELECT id,name FROM hotels WHERE lifecycle IN ('draft','archived') AND name!='' ORDER BY random() LIMIT 200").fetchall()
    towns = [r[0] for r in dst.execute("SELECT city FROM hotels WHERE lifecycle='published' AND city!='' GROUP BY state,city ORDER BY random() LIMIT 300")]
spots = []
if a.geography.exists():
    with readonly(a.geography) as g:
        check("the file of borders is whole", g.execute("PRAGMA quick_check").fetchone()[0] == "ok")
        last = g.execute("SELECT max(id) FROM points").fetchone()[0]
        rnd = random.Random(278)
        while len(spots) < 300:
            r = g.execute("SELECT name,lat,lng FROM points WHERE id>=? LIMIT 1", (rnd.randint(1, last),)).fetchone()
            if r:
                spots.append(r)
else:
    print("    no file of borders at", a.geography)

s = Server(a.geography)
print("Reading the map again for bus stops (only once; some minutes)")
if a.map.exists():
    at = time.time()
    while time.time() - at < 2400:
        with readonly(a.work / "data/guide/guide.db") as g:
            v = g.execute("SELECT version,places FROM map_read").fetchone()
            if v and v[0].endswith("/2"):
                stops = g.execute("SELECT count(*) FROM map_places WHERE hotel=3").fetchone()[0]
                print("    %d places, %d of them bus stops and junctions, after %.0f s" % (v[1], stops, time.time() - at))
                break
        time.sleep(5)
    else:
        check("the map was read within 40 minutes", False)

print("Questions people ask")
for q, must, never in [
    ("Hotel in Trans-Ekulu", "Trans-Ekulu", "Nothing is spelt that way"), ("Hotels around Effurun", "Effurun", "Check the spelling"), ("Hotels near PTI Junction", "", "Check the spelling"),
    ("Hotels close to the airport", "Which airport", "km away"), ("Hotel in Warri under 30000", "Under ₦30,000", "Nothing is spelt"), ("Hotel near me with a swimming pool", "Swimming pool", ""),
    ("hotels in Ogui", "", "Showing Ogun"), ("hotels in Anka", "", "Showing Awka"), ("hotels near Nowhere Junction", "We don’t know where that is", "km away")]:
    ms, code, page = s.find(q)
    check("%-36s %3.0f ms" % (q, ms), code == 200 and must in page and (not never or never not in page), page[:300])
    i = page.find("Clear all")
    print("        ", page[i + 9 if i > 0 else 0:][:170])
shown = [i for i, n in hidden if f"/directory/hotel/{i}/" in s.call("GET", "/find?q=" + quote(n))[2]]
check("%d hotels that aren't public, asked by name: none is shown" % len(hidden), not shown, len(shown))

print("Speed on this machine (one processor, lowest priority)")
times("search by town", [s.find("hotels in " + t)[0] for t in towns], 500)
times("suggestions", [s.call("GET", "/api/suggest?q=" + quote(t[:4]))[0] for t in towns], 150)
if spots:
    first = s.near(spots[0][1], spots[0][2])[0]
    got = [s.near(la, lo) for _, la, lo in spots]
    print("    first near me %.0f ms" % first)
    times("near me", [x[0] for x in got], 200)
    placed = sum(bool(x[2].get("location")) for x in got)
    print("    %d of %d points were given a mapped area; the others said nothing" % (placed, len(got)))
    check("no answer failed", all(x[1] == 200 for x in got))
    rough = [s.near(la, lo, 5000)[2] for _, la, lo in spots[:50]]
    check("rough readings rank no hotel", all(x.get("location_uncertain") and not x.get("hotels") and not x.get("around") for x in rough))
before = s.memory()
with ThreadPoolExecutor(5) as e:
    both = list(e.map(lambda i: s.find("hotels in " + towns[i % len(towns)]) if i % 2 or not spots else s.near(*spots[i % len(spots)][1:]), range(600)))
times("5 at once", [x[0] for x in both], 1000)
after = s.memory()
check("memory %d MB before, %d MB after, %d MB at most" % (before["VmRSS"], after["VmRSS"], after["VmHWM"]), after["VmRSS"] < before["VmRSS"] + 80)
s.stop()

print("Without the file of borders, and with a broken one")
broken = a.work / "broken.db"
broken.write_bytes(b"not a database " * 500)
for name, path in (("missing", a.work / "none.db"), ("broken", broken)):
    s = Server(path)
    x = s.near(6.4747, 7.5033)
    check(name + ": search and near me still answer", s.find("Hotel in Trans-Ekulu")[1] == 200 and x[1] == 200)
    check(name + ": nothing is claimed from borders", not x[2].get("location"))
    s.stop()
print("FAILED: " + "; ".join(failed) if failed else "All good.")
raise SystemExit(bool(failed))
