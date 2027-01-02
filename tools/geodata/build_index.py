#!/usr/bin/env python3
"""Build a separate, read-only GHMS geographic R-tree index.

Inputs are WGS84 GeoJSON text sequences (one feature per line).
No network calls, no hotel database changes. Source layers retain provenance.
"""
import argparse
import hashlib
import json
import math
import os
import sqlite3
import subprocess
import tempfile
from collections import Counter
from pathlib import Path

SCHEMA = """
CREATE TABLE meta(k TEXT PRIMARY KEY,v TEXT NOT NULL);
CREATE TABLE regions(id INTEGER PRIMARY KEY,rank INTEGER NOT NULL,name TEXT NOT NULL,
 source TEXT NOT NULL,licence TEXT NOT NULL,geometry TEXT NOT NULL,
 fingerprint TEXT NOT NULL UNIQUE);
CREATE VIRTUAL TABLE region_boxes USING rtree(id,west,east,south,north);
CREATE TABLE points(id INTEGER PRIMARY KEY,name TEXT NOT NULL,source TEXT NOT NULL,
 licence TEXT NOT NULL,lng REAL NOT NULL,lat REAL NOT NULL,
 UNIQUE(name,source,lng,lat));
CREATE VIRTUAL TABLE point_boxes USING rtree(id,west,east,south,north);
"""
RANKS = {"state": 1, "lga": 2, "town": 3, "neighbourhood": 4, "local_admin": 5,
         "extent": 6, "point": 0}
OSM_LICENCE = "OpenStreetMap contributors; ODbL 1.0; https://www.openstreetmap.org/copyright"


def pos(v):
    if not isinstance(v, list) or len(v) < 2:
        raise ValueError("position")
    x, y = v[:2]
    if (type(x) not in (int, float) or type(y) not in (int, float)
            or not math.isfinite(x) or not math.isfinite(y)
            or not -180 <= x <= 180 or not -90 <= y <= 90):
        raise ValueError("invalid position")
    return [x, y]


def polygons(g):
    if g["type"] == "Polygon":
        parts = [g["coordinates"]]
    elif g["type"] == "MultiPolygon":
        parts = g["coordinates"]
    else:
        raise ValueError("not a polygon")
    result = []
    for poly in parts:
        rings = []
        for ring in poly:
            ring = [pos(v) for v in ring]
            if len(ring) < 4 or ring[0] != ring[-1]:
                raise ValueError("open ring")
            area = sum(a[0]*b[1]-b[0]*a[1] for a, b in zip(ring, ring[1:]))
            if abs(area) < 1e-14:
                raise ValueError("empty ring")
            rings.append(ring)
        if not rings:
            raise ValueError("empty polygon")
        result.append(rings)
    if not result:
        raise ValueError("empty multipolygon")
    return result


def osm_rank(p):
    if p.get("disputed") == "yes":
        return None
    if p.get("boundary") == "administrative":
        rank = {"4": 1, "6": 2, "8": 5}.get(str(p.get("admin_level")))
        if rank:
            return rank
    if p.get("place") in ("city", "town", "village", "hamlet"):
        return 3
    if p.get("place") in ("suburb", "neighbourhood", "quarter"):
        return 4
    return None


def put(db, rank, name, source, licence, geometry):
    if rank != 6 and (not isinstance(name, str) or not name.strip()):
        return False
    name = name.strip()[:256] if isinstance(name, str) else ""
    if rank == 0:
        if geometry["type"] != "Point":
            return False
        x, y = pos(geometry["coordinates"])
        cur = db.execute("INSERT OR IGNORE INTO points(name,source,licence,lng,lat) VALUES(?,?,?,?,?)",
                         (name, source, licence, x, y))
        if cur.rowcount:
            db.execute("INSERT INTO point_boxes VALUES(?,?,?,?,?)", (cur.lastrowid, x, x, y, y))
        return bool(cur.rowcount)
    parts = polygons(geometry)
    coords = (v for p in parts for r in p for v in r)
    west, east, south, north = 180, -180, 90, -90
    for x, y in coords:
        west, east, south, north = min(west, x), max(east, x), min(south, y), max(north, y)
    # Extracts may include neighbouring countries. Reject only definitely irrelevant bounds.
    if east < 2 or west > 16 or north < 3 or south > 15:
        return False
    raw = json.dumps(parts, separators=(",", ":"), allow_nan=False)
    if len(raw) > 16 * 1024 * 1024:
        raise ValueError("geometry exceeds runtime limit")
    fingerprint = hashlib.sha256((str(rank)+"\x00"+name.casefold()+"\x00"+source+"\x00"+raw).encode()).hexdigest()
    cur = db.execute("INSERT OR IGNORE INTO regions(rank,name,source,licence,geometry,fingerprint) VALUES(?,?,?,?,?,?)",
                     (rank, name, source, licence, raw, fingerprint))
    if cur.rowcount:
        db.execute("INSERT INTO region_boxes VALUES(?,?,?,?,?)",
                   (cur.lastrowid, west, east, south, north))
    return bool(cur.rowcount)


def import_features(db, stream, path, kind, name_field, source, licence):
    counts = Counter()
    for line_no, line in enumerate(stream, 1):
        line = line.lstrip("\x1e").strip()
        if not line:
            continue
        obj = json.loads(line)  # corrupt input aborts the whole build
        p = obj.get("properties") or {}
        rank = osm_rank(p) if kind == "osm" else RANKS[kind]
        if rank is None:
            counts["ignored"] += 1
            continue
        name = (p.get("name") or p.get("name:en") or "") if kind == "osm" else (
            "" if name_field == "-" else p.get(name_field, ""))
        try:
            ok = put(db, rank, name, source, licence, obj["geometry"])
        except (KeyError, TypeError, ValueError):
            counts["invalid"] += 1
            continue
        counts["inserted" if ok else "ignored"] += 1
        if line_no % 10000 == 0:
            print(path, "processed", line_no, dict(counts), flush=True)
    if not counts["inserted"]:
        raise ValueError(f"{path}: no usable records; check field mapping and CRS")
    print(path, dict(counts), flush=True)


def import_seq(db, path, kind, name_field, source, licence):
    with open(path, encoding="utf-8") as f:
        import_features(db, f, path, kind, name_field, source, licence)


def import_gpkg(db, path, layer, kind, field, source, licence):
    # Stream just the required geometry and name to the importer. Avoid
    # writing a second multi-GB GeoJSON file to the production VPS.
    uri = Path(path).resolve().as_uri() + "?mode=ro"
    with sqlite3.connect(uri, uri=True) as gpkg:
        g = gpkg.execute("SELECT column_name FROM gpkg_geometry_columns WHERE table_name=?",
                         (layer,)).fetchone()
        if not g:
            raise ValueError(f"{path}: layer {layer!r} not found")
        columns = {row[1] for row in gpkg.execute("SELECT * FROM pragma_table_info(?)", (layer,))}
        if field != "-" and field not in columns:
            raise ValueError(f"{path}: name field {field!r} not found")
    quote = lambda s: '"' + s.replace('"', '""') + '"'
    select = [quote(g[0])]
    if field != "-":
        select.append(quote(field))
    query = "SELECT " + ", ".join(select) + " FROM " + quote(layer)
    cmd = ["ogr2ogr", "-f", "GeoJSONSeq", "/vsistdout/", str(path),
           "-dialect", "SQLite", "-sql", query, "-t_srs", "EPSG:4326"]
    proc = subprocess.Popen(cmd, stdout=subprocess.PIPE, text=True, encoding="utf-8")
    try:
        import_features(db, proc.stdout, f"{path}:{layer}", kind, field, source, licence)
        if proc.wait() != 0:
            raise RuntimeError(f"{path}: GDAL conversion failed; index not published")
    finally:
        proc.stdout.close()
        if proc.poll() is None:
            proc.terminate()
            proc.wait()


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--output", required=True)
    ap.add_argument("--osm", action="append", default=[])
    ap.add_argument("--osm-points", help="existing GHMS osm-index.db (read-only)")
    ap.add_argument("--layer", action="append", nargs=5, default=[],
                    metavar=("KIND", "NAME_FIELD", "SOURCE", "LICENCE", "FILE"))
    ap.add_argument("--gpkg-layer", action="append", nargs=6, default=[],
                    metavar=("KIND", "NAME_FIELD", "SOURCE", "LICENCE", "FILE", "LAYER"))
    a = ap.parse_args()
    if not a.osm and not a.layer and not a.gpkg_layer:
        ap.error("at least one region input is required")
    output = Path(a.output).resolve()
    output.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp = tempfile.mkstemp(prefix=".geo-build-", dir=output.parent)
    os.close(fd)
    try:
        with sqlite3.connect(tmp) as db:
            db.executescript(SCHEMA)
            db.execute("PRAGMA cache_size=-16000")
            db.execute("INSERT INTO meta VALUES('version','1')")
            for path in a.osm:
                import_seq(db, path, "osm", "name", "OpenStreetMap", OSM_LICENCE)
            for kind, field, source, licence, path in a.layer:
                if kind not in RANKS or not source.strip() or not licence.strip():
                    raise ValueError("invalid layer kind or missing source/licence")
                import_seq(db, path, kind, field, source, licence)
            for kind, field, source, licence, path, layer in a.gpkg_layer:
                if kind not in RANKS or not source.strip() or not licence.strip():
                    raise ValueError("invalid layer kind or missing source/licence")
                import_gpkg(db, path, layer, kind, field, source, licence)
            if a.osm_points:
                uri = Path(a.osm_points).resolve().as_uri() + "?mode=ro"
                with sqlite3.connect(uri, uri=True) as old:
                    for name, lat, lng in old.execute(
                            "SELECT name,lat_e6,lng_e6 FROM features WHERE kind IN ('area','town')"):
                        put(db, 0, name, "OpenStreetMap", OSM_LICENCE,
                            {"type":"Point","coordinates":[lng/1e6,lat/1e6]})
            n = db.execute("SELECT count(*) FROM regions WHERE rank=1").fetchone()[0]
            if n == 0:
                raise ValueError("no state boundaries; refusing to publish")
            for rank, count in db.execute("SELECT rank,count(*) FROM regions GROUP BY rank"):
                print("region rank", rank, "records", count)
            print("named point records", db.execute("SELECT count(*) FROM points").fetchone()[0])
            db.execute("ANALYZE")
            if db.execute("PRAGMA quick_check").fetchone()[0] != "ok":
                raise RuntimeError("SQLite integrity check failed")
        os.chmod(tmp, 0o644)
        os.replace(tmp, output)
        print("Published", output)
    finally:
        if os.path.exists(tmp):
            os.unlink(tmp)


if __name__ == "__main__":
    main()
