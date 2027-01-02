#!/usr/bin/env python3
"""Add lossless binary geometry and a small named-region R-tree to a STAGING index."""
import argparse
import json
import math
import random
import sqlite3
import statistics
import struct
import time
import unicodedata
from pathlib import Path

VERSION = "1"
MAX_BYTES = 16 * 1024 * 1024

def encode(parts):
    if not parts:
        raise ValueError("empty geometry")
    raw = bytearray(struct.pack("<I", len(parts)))
    for poly in parts:
        if not poly:
            raise ValueError("empty polygon")
        raw.extend(struct.pack("<I", len(poly)))
        for ring in poly:
            if len(ring) < 4 or ring[0] != ring[-1]:
                raise ValueError("invalid ring")
            raw.extend(struct.pack("<I", len(ring)))
            for x, y in ring:
                if not math.isfinite(x) or not math.isfinite(y) or abs(x) > 180 or abs(y) > 90:
                    raise ValueError("invalid coordinate")
                raw.extend(struct.pack("<dd", x, y))
    if len(raw) > MAX_BYTES:
        raise ValueError("binary geometry exceeds runtime limit")
    return raw

def optimize(db):
    if db.execute("SELECT v FROM meta WHERE k='version'").fetchone() != ("1",):
        raise ValueError("unsupported geographic index")
    count = db.execute("SELECT count(*) FROM regions WHERE rank<>6").fetchone()[0]
    if count == 0:
        raise ValueError("no named polygons")
    db.execute("BEGIN IMMEDIATE")
    try:
        db.execute("DROP TABLE IF EXISTS geo_fast_geometry")
        db.execute("DROP TABLE IF EXISTS named_region_boxes")
        db.execute("CREATE TABLE geo_fast_geometry(id INTEGER PRIMARY KEY,geometry BLOB NOT NULL)")
        db.execute("CREATE VIRTUAL TABLE named_region_boxes USING rtree(id,west,east,south,north)")
        db.execute("""INSERT INTO named_region_boxes
                      SELECT b.id,b.west,b.east,b.south,b.north
                      FROM regions r JOIN region_boxes b ON b.id=r.id WHERE r.rank<>6""")
        for i, (rid, text) in enumerate(db.execute("SELECT id,geometry FROM regions WHERE rank<>6"), 1):
            db.execute("INSERT INTO geo_fast_geometry VALUES(?,?)", (rid, encode(json.loads(text))))
            if i % 1000 == 0:
                print("Optimized", i, "/", count, flush=True)
        for table in ("geo_fast_geometry", "named_region_boxes"):
            if db.execute("SELECT count(*) FROM " + table).fetchone()[0] != count:
                raise ValueError("incomplete acceleration table: " + table)
        db.execute("INSERT OR REPLACE INTO meta VALUES('fast_geometry_version',?)", (VERSION,))
        db.execute("ANALYZE named_region_boxes")
        db.commit()
    except BaseException:
        db.rollback()
        raise
    print("Lossless named polygons optimized:", count)

def name_key(s):
    """A name without spaces, marks and capitals: as internal/guide landKey."""
    s = "".join(c for c in unicodedata.normalize("NFKD", s) if not unicodedata.combining(c))
    return "".join(c for c in s.casefold() if c.isascii() and c.isalnum())

def add_names(db):
    """Settlements by name, so that a search for a village no hotel names can
    still say where it is. Names only: no hotel gets a position from this."""
    db.execute("BEGIN IMMEDIATE")
    try:
        db.execute("DROP TABLE IF EXISTS point_names")
        db.execute("CREATE TABLE point_names(key TEXT NOT NULL,id INTEGER NOT NULL,PRIMARY KEY(key,id)) WITHOUT ROWID")
        rows = ((name_key(n), i) for i, n in db.execute("SELECT id,name FROM points"))
        db.executemany("INSERT INTO point_names VALUES(?,?)", (r for r in rows if 3 <= len(r[0]) <= 80))
        n = db.execute("SELECT count(*) FROM point_names").fetchone()[0]
        db.execute("INSERT OR REPLACE INTO meta VALUES('names_version','1')")
        db.commit()
        print("Names", n, flush=True)
    except BaseException:
        db.rollback()
        raise

def decode(data):
    """Benchmark binary unpacking, not point-in-polygon or the Go runtime."""
    offset = 0
    def uint():
        nonlocal offset
        n = struct.unpack_from("<I", data, offset)[0]
        offset += 4
        return n
    parts = []
    for _ in range(uint()):
        poly = []
        for _ in range(uint()):
            n = uint()
            end = offset + 16*n
            poly.append(list(struct.iter_unpack("<dd", memoryview(data)[offset:end])))
            offset = end
        parts.append(poly)
    if offset != len(data):
        raise ValueError("trailing data")
    return parts

def benchmark(db):
    maxid = db.execute("SELECT max(id) FROM points").fetchone()[0]
    locations = []
    for pid in random.Random(42).sample(range(1, maxid+1), min(300, maxid)):
        row = db.execute("SELECT lat,lng FROM points WHERE id=?", (pid,)).fetchone()
        if row:
            locations.append(row)
    if not locations:
        raise ValueError("no benchmark points")
    for fast in (False, True):
        box = "named_region_boxes" if fast else "region_boxes"
        table = "geo_fast_geometry" if fast else "regions"
        query = f"""SELECT r.id,r.rank,r.name FROM {box} b JOIN regions r ON r.id=b.id
                   WHERE b.west<=? AND b.east>=? AND b.south<=? AND b.north>=?
                   AND r.rank<>6 LIMIT 257"""
        timings = []
        for _ in range(2):
            timings = []
            for lat, lng in locations:
                dy = 53/110000
                dx = dy/math.cos(math.radians(lat))
                start = time.perf_counter()
                rows = db.execute(query, (lng+dx,lng-dx,lat+dy,lat-dy)).fetchall()
                for rid, _, _ in rows:
                    data = db.execute("SELECT geometry FROM " + table + " WHERE id=?", (rid,)).fetchone()[0]
                    (decode if fast else json.loads)(data)
                timings.append((time.perf_counter()-start)*1000)
        timings.sort()
        print("BINARY" if fast else "JSON", "warm pass", len(timings),
              "median %.3f ms" % statistics.median(timings),
              "P95 %.3f ms" % timings[int(.95*(len(timings)-1))],
              "max %.3f ms" % max(timings), flush=True)

def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("database", type=Path)
    ap.add_argument("--names-only", action="store_true", help="only add the table of names to an index that is optimized already")
    ap.add_argument("--benchmark", action="store_true")
    ap.add_argument("--benchmark-only", action="store_true")
    args = ap.parse_args()
    p = args.database.resolve(strict=True)
    if not p.name.endswith(".staging.db"):
        ap.error("only a .staging.db file may be optimized")
    uri = p.as_uri() + ("?mode=ro" if args.benchmark_only else "?mode=rw")
    with sqlite3.connect(uri, uri=True) as db:
        db.execute("PRAGMA cache_size=-16000")
        if not args.benchmark_only:
            if not args.names_only:
                optimize(db)
            add_names(db)
            if db.execute("PRAGMA quick_check").fetchone()[0] != "ok":
                raise RuntimeError("database integrity check failed")
            print("INTEGRITY OK")
        if args.benchmark or args.benchmark_only:
            benchmark(db)

if __name__ == "__main__":
    main()
