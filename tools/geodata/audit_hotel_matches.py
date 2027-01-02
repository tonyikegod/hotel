#!/usr/bin/env python3
"""Read-only GHMS hotel candidate audit and exact address reference finder.
Outputs review CSVs, never public hotel pins. Requires the accelerated geography index.
"""
import argparse
import csv
import json
import math
import re
import sqlite3
import unicodedata
from collections import Counter, defaultdict
from functools import lru_cache
from pathlib import Path

def dbopen(p):
    return sqlite3.connect(Path(p).resolve(strict=True).as_uri()+"?mode=ro", uri=True)

def key(s):
    return " ".join(re.findall(r"[^\W_]+", unicodedata.normalize("NFKC", s or "").casefold(), flags=re.UNICODE))

def statekey(s):
    s = key(s)
    if s in {"fct", "abuja", "abuja fct", "fct abuja", "federal capital territory abuja", "federal capital territory", "abuja federal capital territory"}:
        return "fct"
    return s.removesuffix(" state")

# Per-ring latitude buckets preserve all edges; they only skip edges that
# cannot cross the ray or meet the uncertainty box.
class Ring:
    def __init__(self, vertices):
        self.bins = defaultdict(list)
        self.bounds = (min(p[0] for p in vertices), max(p[0] for p in vertices),
                       min(p[1] for p in vertices), max(p[1] for p in vertices))
        for a,b in zip(vertices, vertices[1:]):
            edge = (a[0],a[1],b[0],b[1])
            for i in range(math.floor(min(a[1],b[1])*100), math.floor(max(a[1],b[1])*100)+1):
                self.bins[i].append(edge)

    def at(self, x, y, metres):
        scale = 110000*math.cos(math.radians(y))
        rx, ry = metres/scale, metres/110000
        w,e,s,n = self.bounds
        if x+rx<w or x-rx>e or y+ry<s or y-ry>n:
            return False, False
        inside = False
        for ax,ay,bx,by in self.bins.get(math.floor(y*100), ()):
            if (ay>y)!=(by>y) and ax+(bx-ax)*(y-ay)/(by-ay)>x:
                inside = not inside
        near = False
        for i in range(math.floor((y-ry)*100), math.floor((y+ry)*100)+1):
            for ax,ay,bx,by in self.bins.get(i, ()):
                if max(ax,bx)<x-rx or min(ax,bx)>x+rx or max(ay,by)<y-ry or min(ay,by)>y+ry:
                    continue
                a,c = (ax-x)*scale,(ay-y)*110000
                dx,dy = (bx-ax)*scale,(by-ay)*110000
                d=dx*dx+dy*dy
                t=max(0,min(1,-(a*dx+c*dy)/d)) if d else 0
                if (a+t*dx)**2+(c+t*dy)**2<=metres*metres:
                    near=True
                    break
            if near: break
        return inside, near

class Geography:
    def __init__(self, db):
        self.db=db
        if db.execute("SELECT v FROM meta WHERE k='fast_geometry_version'").fetchone()!=("1",):
            raise ValueError("accelerated geography database required")

    @lru_cache(maxsize=48)
    def shape(self, rid):
        raw=self.db.execute("SELECT geometry FROM regions WHERE id=?", (rid,)).fetchone()[0]
        return [[Ring(ring) for ring in poly] for poly in json.loads(raw)]

    def states(self, lat, lng):
        if not (math.isfinite(lat) and math.isfinite(lng) and 3<=lat<=15 and 2<=lng<=16):
            return (), ()
        radius=20
        dy=radius/110000
        dx=dy/math.cos(math.radians(lat))
        rows=self.db.execute("""SELECT r.id,r.name FROM named_region_boxes b
             JOIN regions r ON r.id=b.id WHERE r.rank=1
             AND b.west<=? AND b.east>=? AND b.south<=? AND b.north>=?""",
             (lng+dx,lng-dx,lat+dy,lat-dy)).fetchall()
        certain, possible=set(),set()
        for rid,name in rows:
            name=statekey(name)
            for rings in self.shape(rid):
                inside,near=rings[0].at(lng,lat,radius)
                for ring in rings[1:]:
                    hole,close=ring.at(lng,lat,radius)
                    inside=inside and not hole
                    near=near or close
                if inside and not near: certain.add(name)
                if inside or near: possible.add(name)
        return tuple(sorted(certain)), tuple(sorted(possible))

    @lru_cache(maxsize=16384)
    def check(self, expected, lat, lng):
        certain,possible=self.states(lat,lng)
        if not expected: return "state_uncertain","|".join(possible)
        if certain==(expected,) and possible==(expected,): result="state_consistent"
        elif expected not in possible and certain: result="state_conflict"
        else: result="state_uncertain"
        return result, "|".join(possible)

# Conservative exact references only. Do not convert relation words to
# building coordinates or treat a city centre as a hotel.
REL=re.compile(r"\b(?:opposite|opp\.?|beside|behind|near|adjacent to|close to|off|before|after|by)\s+", re.I)
def references(city, state, address):
    wanted={}
    def add(s,kind):
        k=key(s)
        if len(k)>=4 and k!=statekey(state) and k not in {"nigeria","abuja","fct","not available","unknown"}:
            wanted.setdefault(k,kind)
    for segment in re.split(r"[,;()\n]",address or ""):
        parts=REL.split(segment, maxsplit=1)
        if len(parts)>1: add(parts[-1], "landmark")
        else: add(segment, "settlement")
    add(city,"settlement")
    return wanted

def csvwrite(path,header,rows):
    with path.open("w",newline="",encoding="utf-8") as f:
        w=csv.writer(f);w.writerow(header)
        # Prevent spreadsheet formula interpretation for source strings.
        for row in rows:
            w.writerow([("'"+v if isinstance(v,str) and v[:1] in ("=","+","-","@","\t","\r") else v) for v in row])

def main():
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--stage",required=True,type=Path)
    ap.add_argument("--geography",required=True,type=Path)
    ap.add_argument("--osm-index",required=True,type=Path)
    ap.add_argument("--run",required=True,type=int)
    ap.add_argument("--output",required=True,type=Path)
    a=ap.parse_args()
    a.output.mkdir(parents=True,exist_ok=False)
    g=dbopen(a.stage/"guide/guide.db")
    d=dbopen(a.geography); o=dbopen(a.osm_index)
    geo=Geography(d)
    hotels={r[0]:r for r in g.execute("SELECT id,name,address,city,state,lifecycle FROM hotels WHERE lifecycle!='archived'")}
    counts=Counter(); classes=Counter(); rows=[]
    covered=set(); prior=set()
    print("Auditing existing candidate coordinates",flush=True)
    for pid,hid,c,precision,la,lo,source in g.execute("""SELECT id,hotel_id,class,precision,lat_e6,lng_e6,source
                    FROM pins WHERE status='candidate' ORDER BY hotel_id,id"""):
        if hid not in hotels or la is None or lo is None: continue
        prior.add(hid)
        h=hotels[hid]
        result,observed=geo.check(statekey(h[4]),la/1e6,lo/1e6)
        counts[result]+=1;classes[c]+=1
        if result=="state_consistent" and c in ("high","street"): covered.add(hid)
        rows.append((pid,hid,h[1],h[4],h[5],c,precision,la/1e6,lo/1e6,source,result,observed))
    csvwrite(a.output/"candidate_audit.csv",["pin_id","hotel_id","hotel","expected_state","lifecycle","class","precision","candidate_lat","candidate_lng","source","state_check","mapped_states"],rows)
    run_counts=dict(g.execute("SELECT class,count(*) FROM locate_items WHERE run_id=? AND status='done' GROUP BY class",(a.run,)))
    run_audit=[]; run_checks=Counter()
    for hid,c,precision,la,lo in g.execute("""SELECT hotel_id,class,precision,lat_e6,lng_e6 FROM locate_items
        WHERE run_id=? AND status='done' AND lat_e6 IS NOT NULL AND lng_e6 IS NOT NULL""",(a.run,)):
        if hid not in hotels: continue
        h=hotels[hid]
        result,observed=geo.check(statekey(h[4]),la/1e6,lo/1e6)
        run_checks[result]+=1
        if result=="state_consistent" and c in ("high","street"): covered.add(hid)
        run_audit.append((hid,h[1],h[4],c,precision,la/1e6,lo/1e6,result,observed))
    csvwrite(a.output/"run_candidate_audit.csv",["hotel_id","hotel","expected_state","class","precision","candidate_lat","candidate_lng","state_check","mapped_states"],run_audit)
    print("Candidate records:",len(rows),"distinct hotels:",len(prior),"state checks:",dict(counts),flush=True)
    print("Looking for exact address references",flush=True)
    # Only look for supplemental refs where no existing high/street
    # candidate passed state containment. Keep settlement and landmark types separate.
    byhotel={hid:references(h[3],h[4],h[2]) for hid,h in hotels.items() if hid not in covered}
    wanted=set(k for refs in byhotel.values() for k in refs)
    found=defaultdict(list)
    def remember(name,lat,lng,source,kind, ref=""):
        k=key(name)
        if k in wanted:
            found[k].append((name,lat,lng,source,kind,ref))
    for name,alt,la,lo,kind,osm in o.execute("SELECT name,alt,lat_e6,lng_e6,kind,osm FROM features WHERE kind IN ('landmark','area','town')"):
        for n in [name]+(alt or "").split("; "):
            remember(n,la/1e6,lo/1e6,"OpenStreetMap", "landmark" if kind=="landmark" else "settlement",osm)
    for name,lat,lng,source in d.execute("SELECT name,lat,lng,source FROM points"):
        remember(name,lat,lng,source,"settlement")
    refs_out=[]; refcounts=Counter(); refs_hotels=set()
    for hid, terms in byhotel.items():
        h=hotels[hid]
        expected=statekey(h[4])
        for phrase,kind in terms.items():
            candidates=[]; seen=set()
            for n,lat,lng,source,typ,ref in found.get(phrase,()):
                if typ!=kind: continue
                fingerprint=(round(lat,6),round(lng,6))
                if fingerprint in seen or geo.check(expected,lat,lng)[0]!="state_consistent": continue
                seen.add(fingerprint)
                candidates.append((n,lat,lng,source,ref))
            if not candidates: continue
            # Duplicate sources at one location are allowed; multiple distinct
            # references in the state remain ambiguous. No coordinate is chosen.
            candidates.sort(key=lambda p: (p[1],p[2],p[0],p[3],str(p[4])))
            a0=candidates[0]
            # Require pairwise proximity, not just proximity to the first point.
            # A chain of separate locations must remain ambiguous.
            unique=len(candidates)<=200 and all(
                math.hypot((p[2]-q[2])*110000*math.cos(math.radians((p[1]+q[1])/2)),
                           (p[1]-q[1])*110000)<=150
                for i,p in enumerate(candidates) for q in candidates[:i])
            status=kind+"_reference" if unique else kind+"_ambiguous"
            refcounts[status]+=1
            if unique: refs_hotels.add(hid)
            refs_out.append((hid,h[1],h[4],h[3],phrase,status,a0[0] if unique else "",
                             a0[1] if unique else "",a0[2] if unique else "",
                             a0[3] if unique else "",a0[4] if unique else "",
                             len(candidates)))
    csvwrite(a.output/"address_references.csv",["hotel_id","hotel","state","city","address_phrase","classification","reference_name","reference_lat_NOT_HOTEL","reference_lng_NOT_HOTEL","source","osm_element","matching_reference_points"],refs_out)
    summary={"hotels":len(hotels),"existing_candidate_records_audited":len(rows),
             "distinct_hotels_with_candidates":len(prior),"candidate_classes":dict(classes),
             "candidate_state_checks":dict(counts),"run_results":run_counts,"run_coordinate_checks":dict(run_checks),
             "hotels_with_high_or_street_state_consistent_candidates":len(covered),
             "hotels_with_unique_reference_not_hotel_pin":len(refs_hotels),
             "reference_counts":dict(refcounts)}
    (a.output/"summary.json").write_text(json.dumps(summary,indent=2)+"\n",encoding="utf-8")
    print(json.dumps(summary,indent=2),flush=True)
    print("READ-ONLY AUDIT COMPLETE; no hotel pins approved",flush=True)
    g.close();d.close();o.close()

if __name__=="__main__":
    main()
