#!/usr/bin/env python3
"""Stage GRID3 Nigeria data from published catalogues. Never modifies live GHMS."""
import argparse
import concurrent.futures
import json
import os
from pathlib import Path
import re
import subprocess
import time
from urllib.parse import urlencode, urlsplit
from urllib.request import Request, urlopen

ARCGIS = "https://www.arcgis.com/sharing/rest"
HDX = "https://data.humdata.org/api/3/action"
ITEMS = {
    "states": "c41532b720504f4799fe20438b7e3b7f",
    "lgas": "2bb616a49ee84f409427cc2143787113",
    "settlement_names": "73d8522d1c4d4c75be6c10fa790c685c",
}


def request_json(url, params=None, post=False):
    params = urlencode(params or {}).encode()
    if not post and params:
        url += "?" + params.decode()
    for attempt in range(4):
        try:
            req = Request(url, data=params if post else None,
                          headers={"User-Agent": "GHMS-Nigeria-Geodata/1.0"})
            with urlopen(req, timeout=120) as r:
                result = json.load(r)
            if "error" in result or result.get("success") is False:
                raise RuntimeError(str(result.get("error", result))[:300])
            return result
        except Exception:
            if attempt == 3:
                raise
            time.sleep(2 ** attempt)


def write_json(path, value):
    tmp = path.with_suffix(path.suffix + ".part")
    tmp.write_text(json.dumps(value, indent=2, ensure_ascii=False), encoding="utf-8")
    os.replace(tmp, path)


def item(item_id):
    return request_json(f"{ARCGIS}/content/items/{item_id}", {"f": "json"})


def service_url(meta):
    u = meta.get("url", "").rstrip("/")
    p = urlsplit(u)
    if p.scheme != "https" or not p.hostname or not p.hostname.endswith(".arcgis.com"):
        raise ValueError("unexpected ArcGIS service URL")
    if u.endswith("/FeatureServer") or u.endswith("/MapServer"):
        u += "/0"
    return u


def arcgis_export(root, label, meta, workers):
    # Capture item metadata and field definitions before touching the data.
    service = service_url(meta)
    info = request_json(service, {"f": "json"})
    write_json(root / (label + ".metadata.json"), {"item": meta, "layer": info})
    fields = [v["name"] for v in info.get("fields", []) if "name" in v]
    query = service + "/query"
    ids = request_json(query, {"where": "1=1", "returnIdsOnly": "true", "f": "json"})
    object_ids = sorted(set(ids.get("objectIds") or []))
    if not object_ids:
        raise ValueError("empty object ID list")
    print(label, "records:", len(object_ids), "fields:", fields, flush=True)
    dst = root / (label + ".geojsonseq")
    marker = root / (label + ".complete.json")
    if dst.exists() and marker.exists():
        old = json.loads(marker.read_text())
        if old.get("count") == len(object_ids) and old.get("modified") == meta.get("modified") and old.get("bytes") == dst.stat().st_size:
            print(label, "already downloaded", flush=True)
            return
    parts = root / (label + ".parts")
    parts.mkdir(exist_ok=True)
    point = info.get("geometryType") == "esriGeometryPoint"
    size = min(int(info.get("maxRecordCount") or 1000), 1000 if point else 80)
    if size < 1:
        raise ValueError("invalid service page size")
    batches = [object_ids[i:i+size] for i in range(0, len(object_ids), size)]
    oid = ids.get("objectIdFieldName") or info.get("objectIdField")

    def get(batch):
        result = request_json(query, {"objectIds": ",".join(map(str, batch)),
            "outFields": "*", "returnGeometry": "true", "outSR": "4326", "f": "geojson"}, post=True)
        fs = result.get("features", [])
        if len(fs) != len(batch) or result.get("exceededTransferLimit"):
            if len(batch) == 1:
                raise ValueError("incomplete response for one feature")
            middle = len(batch)//2
            return get(batch[:middle]) + get(batch[middle:])
        if oid:
            returned = {str(f.get("properties", {}).get(oid, f.get("id"))) for f in fs}
            if returned != {str(v) for v in batch}:
                raise ValueError("returned feature IDs did not match request")
        if label != "wards" and any(not f.get("geometry") for f in fs):
            raise ValueError("source has features without geometry")
        return fs

    def fetch(pair):
        i, batch = pair
        # Include release revision and requested IDs in the resume key.
        part = parts / f"{meta.get('modified', 0)}-{i:06d}-{batch[0]}-{batch[-1]}-{len(batch)}.seq"
        if part.exists():
            return part
        fs = get(batch)
        tmp = part.with_suffix(".part")
        with tmp.open("w", encoding="utf-8") as out:
            for f in fs:
                out.write(json.dumps(f, ensure_ascii=False, separators=(",", ":"))+"\n")
        os.replace(tmp, part)
        return part

    with concurrent.futures.ThreadPoolExecutor(max_workers=workers) as pool:
        paths = []
        for i, part in enumerate(pool.map(fetch, enumerate(batches)), 1):
            paths.append(part)
            if i % 10 == 0 or i == len(batches):
                print(label, f"{i}/{len(batches)} batches", flush=True)
    tmp = dst.with_suffix(".part")
    count, missing = 0, 0
    with tmp.open("wb") as out:
        for part in paths:
            with part.open("rb") as src:
                for line in src:
                    if label == "wards" and not json.loads(line).get("geometry"):
                        missing += 1
                    out.write(line)
                    count += 1
    if count != len(object_ids):
        raise ValueError(f"incomplete staged layer: {count}/{len(object_ids)}")
    if count == missing:
        raise ValueError("layer contains no usable geometry")
    os.replace(tmp, dst)
    write_json(marker, {"count": count, "bytes": dst.stat().st_size,
                        "modified": meta.get("modified"), "fields": fields,
                        "missing_geometry": missing, "with_geometry": count-missing})
    print("COMPLETE", label, count, dst.stat().st_size, "bytes",
          "missing geometry:", missing, flush=True)


def extents(root):
    # Bulk GeoPackage is much faster than querying every settlement polygon.
    package = request_json(HDX + "/package_show",
                           {"id": "grid3-nga-settlement-extents-v4_1"})["result"]
    write_json(root / "settlement_extents.metadata.json", package)
    options = [r for r in package.get("resources", [])
               if "gpkg" in str(r.get("format", "")).lower()
               or "geopackage" in str(r.get("format", "")).lower()
               or ".gpkg" in str(r.get("name", "")).lower()
               or ".gpkg" in urlsplit(r.get("url", "")).path.lower()]
    if not options:
        raise ValueError("catalogue did not expose a GeoPackage resource")
    r = options[0]
    url = r["url"]
    if urlsplit(url).scheme != "https":
        raise ValueError("unexpected non-HTTPS data resource")
    dst = root / "settlement_extents.gpkg"
    tmp = dst.with_suffix(".gpkg.part")
    def valid(path):
        if not path.exists():
            return False
        with path.open("rb") as f:
            return f.read(16) == b"SQLite format 3\x00"
    if valid(dst) and (not r.get("size") or dst.stat().st_size == int(r["size"])):
        print("COMPLETE settlement_extents", dst.stat().st_size, "bytes (existing)", flush=True)
        return
    subprocess.run(["wget", "-c", "--tries=4", "--timeout=60", "-O", str(tmp), url], check=True)
    if not valid(tmp) or (r.get("size") and tmp.stat().st_size != int(r["size"])):
        raise ValueError("download is not the expected complete GeoPackage")
    os.replace(tmp, dst)
    print("COMPLETE settlement_extents", dst.stat().st_size, "bytes", flush=True)


def ward_item(owners):
    # Discover the latest published item without silently accepting a copy
    # from another publisher. The GRID3 Nigeria catalogue specifies v4.0.
    result = request_json(ARCGIS + "/search",
        {"q": 'title:"GRID3 NGA - Operational Wards v4.0"', "num": 100, "f": "json"})
    normal = lambda s: re.sub(r"[^a-z0-9]+", "", s.lower())
    target = normal("GRID3 NGA - Operational Wards v4.0")
    found = [v for v in result.get("results", [])
             if normal(v.get("title", "")) == target and v.get("owner") in owners and v.get("url")]
    if len(found) != 1:
        raise ValueError("could not uniquely verify official v4.0 ward service; check GRID3 catalogue")
    return item(found[0]["id"])


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--output", default="/var/lib/hms/geodata/grid3")
    ap.add_argument("--workers", type=int, default=3, choices=range(1, 5))
    args = ap.parse_args()
    root = Path(args.output)
    root.mkdir(parents=True, exist_ok=True)
    errors = {}
    owners = set()
    for label, item_id in ITEMS.items():
        try:
            meta = item(item_id)
            if meta.get("owner"):
                owners.add(meta["owner"])
            arcgis_export(root, label, meta, args.workers)
        except Exception as e:
            errors[label] = str(e)
            print("FAILED", label, e, flush=True)
    try:
        arcgis_export(root, "wards", ward_item(owners), args.workers)
    except Exception as e:
        errors["wards"] = str(e)
        print("FAILED wards", e, flush=True)
    try:
        extents(root)
    except Exception as e:
        errors["settlement_extents"] = str(e)
        print("FAILED settlement_extents", e, flush=True)
    write_json(root / "download_report.json", {"errors": errors})
    print("\nDOWNLOAD REPORT:", json.dumps(errors or {"status": "all requested layers staged"}), flush=True)
    if errors:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
