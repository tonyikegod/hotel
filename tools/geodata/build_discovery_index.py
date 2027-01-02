#!/usr/bin/env python3
"""Build coordinate-free discovery hints from staged settlement review evidence.

No candidate pin, phone, user location or routing coordinate is published.
The runtime verifies the hotel identity fields against the current guide.
"""
import argparse
import csv
import json
import sqlite3
from pathlib import Path

def readonly(path):
    return sqlite3.connect(path.resolve(strict=True).as_uri()+"?mode=ro", uri=True)

def main():
    p=argparse.ArgumentParser(description=__doc__)
    for k in ("stage","hierarchy","consolidated","output"):
        p.add_argument("--"+k,required=True,type=Path)
    a=p.parse_args()
    if a.output.exists(): p.error("output already exists")
    with readonly(a.stage/"guide/guide.db") as guide, readonly(a.consolidated/"hotel_evidence.staging.db") as review:
        hotels={r[0]:r for r in guide.execute("SELECT id,name,address,city,state,lga FROM hotels WHERE lifecycle='published' AND tenant_id IS NULL")}
        lgas={r[0]:r[1] for r in review.execute("""SELECT hotel_id,proposed_lga_NOT_VERIFIED FROM hotel_evidence
            WHERE lga_evidence_status IN ('settlement_reference_lga','settlement_and_candidate_lga_agree')
            AND proposed_lga_NOT_VERIFIED!=''""")}
    entries=set()
    with (a.hierarchy/"settlement_hierarchy_review.csv").open(newline="",encoding="utf-8") as f:
        for r in csv.DictReader(f):
            hid=int(r["hotel_id"])
            if hid not in hotels or hid not in lgas or r["classification"] not in ("settlement_unique_reference","settlement_disambiguated_reference"):
                continue
            lga=lgas[hid]
            if r["source_lga"]!=lga or r["state"]!=hotels[hid][4]: continue
            state=hotels[hid][4]
            for place in {"",r["address_term"],r["settlement_name"]}:
                if len(place)>256: continue
                entries.add((state,lga,place,*hotels[hid]))
    a.output.parent.mkdir(parents=True,exist_ok=True)
    with sqlite3.connect(a.output) as d:
        d.execute("CREATE TABLE meta(k TEXT PRIMARY KEY,v TEXT NOT NULL)")
        d.execute("INSERT INTO meta VALUES('version','1')")
        d.execute("""CREATE TABLE areas(state_scope TEXT NOT NULL,lga_scope TEXT NOT NULL,place TEXT NOT NULL,
          hotel_id INTEGER NOT NULL,name TEXT NOT NULL,address TEXT NOT NULL,city TEXT NOT NULL,state TEXT NOT NULL,lga TEXT NOT NULL,
          PRIMARY KEY(state_scope,lga_scope,place,hotel_id)) WITHOUT ROWID""")
        d.executemany("INSERT INTO areas VALUES(?,?,?,?,?,?,?,?,?)",sorted(entries))
        if d.execute("PRAGMA quick_check").fetchone()[0]!="ok": raise RuntimeError("integrity failure")
    print(json.dumps({"area_rows":len(entries),"hotel_hints":len({r[3] for r in entries}),"coordinates":0,"output":str(a.output)},indent=2))

if __name__=="__main__": main()
