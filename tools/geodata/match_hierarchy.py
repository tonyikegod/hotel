#!/usr/bin/env python3
"""Offline GHMS hierarchy evidence: LGA/ward/area containment and GRID3 aliases.

Read-only inputs; reports are proposals or settlement references, not hotel pins.
"""
import argparse
import csv
import json
import math
import re
import sqlite3
from collections import Counter, defaultdict
from functools import lru_cache
from pathlib import Path

from audit_hotel_matches import Geography, dbopen, key, statekey, references, csvwrite
from match_hotel_evidence import metres

def admin_key(s):
    return re.sub(r"\s+(?:local government area|local government|lga|ward)$", "", key(s))

def exact_terms(s):
    return {admin_key(v) for v in re.split(r"[,;()\n]",s or "") if len(admin_key(v))>=3}

class Hierarchy:
    def __init__(self, db):
        self.db=db
        self.geo=Geography(db)
        self.local_geo=Geography(db)

    @lru_cache(maxsize=16384)
    def at(self, lat, lng):
        radius=20
        dy=radius/110000
        dx=dy/math.cos(math.radians(lat))
        rows=self.db.execute("""SELECT r.id,r.rank,r.name,r.source FROM named_region_boxes b
            JOIN regions r ON r.id=b.id WHERE r.rank BETWEEN 2 AND 5
            AND b.west<=? AND b.east>=? AND b.south<=? AND b.north>=? LIMIT 257""",
            (lng+dx,lng-dx,lat+dy,lat-dy)).fetchall()
        if len(rows)>256:
            return {},{}
        sure=defaultdict(set); possible=defaultdict(set)
        for rid,rank,name,source in rows:
            kind={2:"lga",3:"town",4:"neighbourhood",5:"local_admin"}[rank]
            if rank==5 and "ward" in source.casefold(): kind="ward"
            for rings in self.local_geo.shape(rid):
                inside,near=rings[0].at(lng,lat,radius)
                for ring in rings[1:]:
                    hole,close=ring.at(lng,lat,radius)
                    inside=inside and not hole
                    near=near or close
                if inside and not near: sure[kind].add(name)
                if inside or near: possible[kind].add(name)
        return dict(sure),dict(possible)

    def check(self, h, lat,lng):
        s, _=self.geo.check(statekey(h["state"]),lat,lng)
        if s!="state_consistent":
            return s,{},{}
        sure,possible=self.at(lat,lng)
        expected=admin_key(h["lga"])
        certain={admin_key(n) for n in sure.get("lga",())}
        maybe={admin_key(n) for n in possible.get("lga",())}
        if not expected:
            status="lga_not_recorded"
        elif certain==maybe=={expected}:
            status="lga_consistent"
        elif len(certain)==1 and certain==maybe and expected not in maybe:
            status="lga_name_discrepancy"
        else:
            status="lga_uncertain"
        return status,sure,possible

def joined(names): return "|".join(sorted(names))

def aliases(p):
    for n in (p.get("set_name"),p.get("set_altnam")):
        if isinstance(n,str):
            for part in re.split(r"[;|]",n):
                k=key(part)
                if len(k)>=3: yield k

def main():
    ap=argparse.ArgumentParser(description=__doc__)
    for p in ("stage","geography","settlements","audit","match","output"):
        ap.add_argument("--"+p,required=True,type=Path)
    a=ap.parse_args();a.output.mkdir(parents=True,exist_ok=False)
    g=dbopen(a.stage/"guide/guide.db"); d=dbopen(a.geography)
    geo=Hierarchy(d)
    g.row_factory=sqlite3.Row
    hotels={h["id"]:h for h in g.execute("SELECT id,name,address,city,state,lga,lifecycle FROM hotels WHERE lifecycle!='archived'")}
    rows=[]; counts=Counter(); hotelsets=defaultdict(set)
    inputs=[]
    for path, typ in ((a.audit/"candidate_audit.csv","prior_pin"),
                      (a.audit/"run_candidate_audit.csv","run_candidate"),
                      (a.match/"hotel_identity_review.csv","identity_candidate")):
        with path.open(newline="",encoding="utf-8") as f:
            for r in csv.DictReader(f):
                hid=int(r["hotel_id"])
                if hid in hotels:
                    inputs.append((hid,typ,r.get("pin_id") or r.get("osm_element") or "",
                                   r.get("class") or r.get("classification"),float(r["candidate_lat"]),float(r["candidate_lng"])))
    # Spatial order keeps polygon cache warm during the nationwide sweep.
    inputs.sort(key=lambda t:(int(t[4]*10),int(t[5]*10),t[4],t[5]))
    print("Auditing",len(inputs),"review coordinate records against named polygons",flush=True)
    for i,(hid,typ,ref,grade,lat,lng) in enumerate(inputs,1):
        h=hotels[hid]
        status,sure,possible=geo.check(h,lat,lng)
        counts[status]+=1; hotelsets[status].add(hid)
        names=set(sure.get("town",()))|set(sure.get("neighbourhood",()))
        town_known=key(h["city"]) in {key(n) for n in names}
        ward_known=bool({admin_key(n) for n in sure.get("ward",())}&exact_terms(h["address"]))
        rows.append((hid,h["name"],h["state"],h["lga"],h["city"],typ,ref,grade,lat,lng,status,
                     joined(sure.get("lga",())),joined(possible.get("lga",())),
                     joined(sure.get("ward",())),joined(possible.get("ward",())),
                     joined(sure.get("town",())),joined(sure.get("neighbourhood",())),
                     int(town_known),int(ward_known)))
        if i%1000==0: print("Coordinate records checked:",i,flush=True)
    csvwrite(a.output/"hierarchy_candidate_review.csv",
        ["hotel_id","hotel","recorded_state","recorded_lga","recorded_city","source_type","source_ref","prior_class",
         "candidate_lat","candidate_lng","hierarchy_check","containing_lgas","possible_lgas","containing_wards","possible_wards",
         "containing_towns","containing_neighbourhoods","city_name_matches_polygon","ward_name_matches_address"],rows)

    # Work on settlement labels, never convert a settlement point into a hotel.
    wanted=defaultdict(set); terms={}
    for hid,h in hotels.items():
        t={k for k,v in references(h["city"],h["state"],h["address"]).items() if v=="settlement"}
        if len(key(h["city"]))>=3: t.add(key(h["city"]))
        terms[hid]=t
        st=statekey(h["state"])
        for k in t: wanted[(st,k)].add(hid)
    found=defaultdict(list); source_records=0
    print("Scanning original GRID3 settlement names, aliases and administrative hierarchy",flush=True)
    with a.settlements.open(encoding="utf-8") as f:
        for line in f:
            obj=json.loads(line.lstrip("\x1e")); source_records+=1
            p=obj.get("properties") or {}; geojson=obj.get("geometry") or {}
            if geojson.get("type")!="Point": continue
            lng,lat=geojson["coordinates"][:2]
            if not (3<=lat<=15 and 2<=lng<=16): continue
            st=statekey(p.get("statename"))
            for n in set(aliases(p)):
                k=(st,n)
                if k in wanted:
                    found[k].append((lat,lng,admin_key(p.get("lganame")),admin_key(p.get("wardname")),
                                     str(p.get("set_id") or ""),str(p.get("set_name") or "")))
    prior_ambiguous=set()
    with (a.audit/"address_references.csv").open(newline="",encoding="utf-8") as f:
        prior_ambiguous={(int(r["hotel_id"]),r["address_phrase"]) for r in csv.DictReader(f) if r["classification"]=="settlement_ambiguous"}
    output=[]; settlement_counts=Counter(); settlement_hotels=defaultdict(set); resolved_prior=set(); resolved_terms=0
    for hid,h in sorted(hotels.items(),key=lambda v:(statekey(v[1]["state"]),admin_key(v[1]["lga"]),key(v[1]["city"]),v[0])):
        st=statekey(h["state"]); lga=admin_key(h["lga"])
        address_terms=exact_terms(h["address"])
        for term in sorted(terms[hid]):
            pool=list(set(found.get((st,term),())))
            if not pool: continue
            # Use independent stored LGA or an explicit LGA/ward phrase;
            # a settlement's own name is not independent evidence.
            independent=address_terms-{admin_key(term),admin_key(h["city"]),admin_key(h["state"])}
            subset=[p for p in pool if not lga or p[2]==lga]
            if not subset:
                status="settlement_lga_discrepancy"; chosen=[]; narrowed=[]
            else:
                # An exact administrative address component may disambiguate.
                admin_hits=[p for p in subset if (p[2] and p[2] in independent) or (p[3] and p[3] in independent)]
                narrowed=admin_hits or subset
                # Pairwise distance, no chaining. Avoid expensive comparisons for
                # wildly ambiguous names.
                precise=len(narrowed)<=200 and len({(p[2],p[3]) for p in narrowed})==1 and all(metres((p[0],p[1]),(q[0],q[1]))<=150
                    for i,p in enumerate(narrowed) for q in narrowed[:i])
                if not precise:
                    status="settlement_still_ambiguous";chosen=[]
                else:
                    chosen=sorted(narrowed)
                    # Validate the chosen reference against the polygon hierarchy.
                    p=chosen[0]
                    check,sure,possible=geo.check(h,p[0],p[1])
                    mapped={admin_key(n) for n in possible.get("lga",())}
                    sure_lgas={admin_key(n) for n in sure.get("lga",())}
                    mapped_wards={admin_key(n) for n in possible.get("ward",())}
                    sure_wards={admin_key(n) for n in sure.get("ward",())}
                    if check.startswith("state_") or (p[2] and (mapped!={p[2]} or sure_lgas!={p[2]})):
                        status="settlement_polygon_uncertain"; chosen=[]
                    elif p[3] and sure_wards and mapped_wards==sure_wards and p[3] not in mapped_wards:
                        status="settlement_polygon_uncertain";chosen=[]
                    elif lga and check!="lga_consistent":
                        status="settlement_polygon_uncertain";chosen=[]
                    elif len(pool)>len(narrowed):
                        status="settlement_disambiguated_reference"
                    else:
                        status="settlement_unique_reference"
            settlement_counts[status]+=1;settlement_hotels[status].add(hid)
            p=chosen[0] if chosen else None
            if p and (hid,term) in prior_ambiguous:
                resolved_prior.add(hid);resolved_terms+=1
            output.append((hid,h["name"],h["state"],h["lga"],h["city"],term,status,
                           len(pool),len(narrowed),p[5] if p else "",p[4] if p else "",
                           p[2] if p else "",p[3] if p else "",p[0] if p else "",p[1] if p else ""))
    csvwrite(a.output/"settlement_hierarchy_review.csv",
        ["hotel_id","hotel","state","recorded_lga","city","address_term","classification",
         "state_matches","after_context","settlement_name","set_id","source_lga","source_ward",
         "reference_lat_NOT_HOTEL","reference_lng_NOT_HOTEL"],output)
    summary={"hotels":len(hotels),"hotels_with_recorded_lga":sum(bool(admin_key(h["lga"])) for h in hotels.values()),
             "candidate_coordinate_records_reviewed":len(rows),"coordinate_checks":dict(counts),
             "distinct_hotels_by_coordinate_check":{k:len(v) for k,v in hotelsets.items()},
             "grid3_source_records":source_records,"settlement_term_checks":dict(settlement_counts),
             "distinct_hotels_by_settlement_check":{k:len(v) for k,v in settlement_hotels.items()},
             "previously_ambiguous_terms_with_reference":resolved_terms,
             "hotels_with_previously_ambiguous_term_now_reference":len(resolved_prior),
             "pins_approved_by_script":0}
    (a.output/"summary.json").write_text(json.dumps(summary,indent=2)+"\n",encoding="utf-8")
    print(json.dumps(summary,indent=2),flush=True)
    g.close();d.close()

if __name__=="__main__":
    main()
