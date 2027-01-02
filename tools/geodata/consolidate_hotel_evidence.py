#!/usr/bin/env python3
"""Create a compact, stage-only hotel evidence index and prioritized review queue.

No production writes, no approvals, no public routing coordinates.
One record per hotel; overlapping evidence never inflates coverage.
"""
import argparse
import csv
import json
import sqlite3
from collections import Counter, defaultdict
from pathlib import Path

from audit_hotel_matches import dbopen, csvwrite, key
from match_hierarchy import admin_key
from match_hotel_evidence import metres

def rows(path):
    with path.open(newline="",encoding="utf-8") as f:
        yield from csv.DictReader(f)

def group(path):
    out=defaultdict(list)
    for r in rows(path): out[int(r["hotel_id"])].append(r)
    return out

def lgas(s):
    return {admin_key(n) for n in (s or "").split("|") if admin_key(n)}

def mapped_lga(r):
    a,b=lgas(r["containing_lgas"]),lgas(r["possible_lgas"])
    return next(iter(a)) if len(a)==1 and a==b else ""

def compatible_site(points, radius=100):
    points=sorted(set(points))
    return bool(points) and len(points)<=200 and all(
        metres(a,b)<=radius for i,a in enumerate(points) for b in points[:i])

def main():
    ap=argparse.ArgumentParser(description=__doc__)
    for p in ("stage","audit","match","hierarchy","output"):
        ap.add_argument("--"+p,required=True,type=Path)
    a=ap.parse_args(); a.output.mkdir(parents=True,exist_ok=False)
    g=dbopen(a.stage/"guide/guide.db")
    existing=group(a.hierarchy/"hierarchy_candidate_review.csv")
    settlements=group(a.hierarchy/"settlement_hierarchy_review.csv")
    address=group(a.match/"address_review.csv")
    area=group(a.audit/"address_references.csv")
    hotels=g.execute("SELECT id,name,state,city,lga,lifecycle FROM hotels WHERE lifecycle!='archived' ORDER BY id").fetchall()
    result=[]; bystatus=Counter(); bylifecycle=defaultdict(Counter); lga_counts=Counter(); flags=Counter()
    strong_sites=0
    for hid,name,state,city,lga,lifecycle in hotels:
        cr=existing[hid]
        valid=[r for r in cr if r["hierarchy_check"] not in ("state_conflict","state_uncertain")]
        # Only high or corroborated identities are possible building candidates.
        identity=[r for r in valid if r["prior_class"] in ("high","identity_corroborated")]
        street=[r for r in valid if r["prior_class"]=="street"]
        precise_addresses=[r for r in address[hid] if r["classification"] in ("numbered_address_reference","street_reference")]
        place=[r for r in settlements[hid] if r["classification"] in ("settlement_unique_reference","settlement_disambiguated_reference")]
        approximate=[r for r in area[hid] if r["classification"] in ("settlement_reference","landmark_reference")]
        source_lgas={admin_key(r["source_lga"]) for r in place if admin_key(r["source_lga"])}
        # LGA from a proposed hotel pin is not independent evidence of the hotel.
        strong_lgas={mapped_lga(r) for r in identity if mapped_lga(r)}
        street_lgas={mapped_lga(r) for r in street if mapped_lga(r)}
        pin_lgas=strong_lgas|street_lgas
        proposed_lga=""
        if len(source_lgas)>1 or len(pin_lgas)>1 or (source_lgas and pin_lgas and source_lgas!=pin_lgas):
            lga_status="lga_evidence_disagreement"
        elif len(source_lgas)==1:
            proposed_lga=next(iter(source_lgas))
            lga_status="settlement_and_candidate_lga_agree" if pin_lgas==source_lgas else "settlement_reference_lga"
        elif len(pin_lgas)==1:
            proposed_lga=next(iter(pin_lgas))
            lga_status="candidate_coordinate_lga_only"
        else:
            lga_status="lga_unresolved"
        # A proposal never changes a recorded LGA. Disagreement is a review flag.
        if admin_key(lga) and proposed_lga and admin_key(lga)!=proposed_lga:
            lga_status="lga_evidence_disagreement"; proposed_lga=""
        points=[(float(r["candidate_lat"]),float(r["candidate_lng"])) for r in identity]
        one_site=compatible_site(points)
        wrong=sum(r["hierarchy_check"]=="state_conflict" for r in cr)
        uncertain=sum(r["hierarchy_check"]=="state_uncertain" for r in cr)
        address_conflict=any(r["prior_class"] in ("identity_address_conflict","identity_ambiguous") for r in cr)
        competing=bool(identity and not one_site)
        weak_competing=bool(identity and any(
            r["prior_class"] in ("conflict","weak","identity_name_only") and
            all(metres((float(r["candidate_lat"]),float(r["candidate_lng"])),p)>100 for p in points)
            for r in valid))
        local_conflict=any(r["hierarchy_check"]=="lga_name_discrepancy" for r in cr)
        warnings=[]
        if wrong: warnings.append("wrong_state_candidate")
        if uncertain: warnings.append("uncertain_state_candidate")
        if address_conflict: warnings.append("identity_or_address_conflict")
        if competing: warnings.append("multiple_strong_candidate_sites")
        if weak_competing: warnings.append("competing_weaker_candidate_site")
        if local_conflict or lga_status=="lga_evidence_disagreement": warnings.append("lga_disagreement")
        flags.update(warnings)
        # Mutually exclusive review categories; do not label coordinates verified.
        if identity and one_site:
            strong_sites+=1
            priority="identity_review_with_conflicts" if warnings else "identity_review_priority"
        elif identity:
            priority="competing_identity_review"
        elif street or precise_addresses:
            priority="street_or_number_reference_review"
        elif place or approximate:
            priority="settlement_or_landmark_reference_review"
        elif cr:
            priority="weak_or_conflicting_candidate_review"
        else:
            priority="insufficient_evidence"
        bystatus[priority]+=1;bylifecycle[lifecycle][priority]+=1;lga_counts[lga_status]+=1
        result.append((hid,name,state,city,lga,lifecycle,priority,lga_status,proposed_lga,
                       len(cr),len(identity),len(street),len(precise_addresses),len(place),len(approximate),
                       wrong,uncertain,"|".join(warnings)))
    header=["hotel_id","hotel","state","city","recorded_lga","lifecycle","review_priority","lga_evidence_status",
            "proposed_lga_NOT_VERIFIED","candidate_records","identity_candidate_records","street_candidate_records",
            "number_or_street_reference_records","hierarchy_settlement_reference_records","other_area_reference_records",
            "wrong_state_candidate_records","uncertain_state_candidate_records","review_flags"]
    csvwrite(a.output/"all_hotel_evidence.csv",header,result)
    order={v:i for i,v in enumerate(("identity_review_priority","identity_review_with_conflicts",
        "competing_identity_review","street_or_number_reference_review","settlement_or_landmark_reference_review",
        "weak_or_conflicting_candidate_review","insufficient_evidence"))}
    queue=sorted((r for r in result if r[6]!="insufficient_evidence"),key=lambda r:(r[5]!="published",order[r[6]],r[2],r[0]))
    csvwrite(a.output/"hotel_review_queue.csv",header,queue)
    # Compact SQLite sidecar for future authorized admin integration only.
    # Deliberately contains no coordinates and no approved-pin state.
    with sqlite3.connect(a.output/"hotel_evidence.staging.db") as dst:
        fields=", ".join(n+(" INTEGER" if i==0 or 9<=i<=16 else " TEXT")+
                       (" PRIMARY KEY" if i==0 else " NOT NULL") for i,n in enumerate(header))
        dst.execute("CREATE TABLE hotel_evidence ("+fields+")")
        dst.executemany("INSERT INTO hotel_evidence VALUES("+",".join("?" for _ in header)+")",result)
        dst.execute("CREATE INDEX review_priority ON hotel_evidence(lifecycle,review_priority,state)")
        dst.execute("CREATE INDEX proposed_lga ON hotel_evidence(state,proposed_lga_NOT_VERIFIED)")
        dst.execute("CREATE TABLE meta(k TEXT PRIMARY KEY,v TEXT NOT NULL)")
        dst.executemany("INSERT INTO meta VALUES(?,?)",[("schema","1"),("purpose","unapproved geographic evidence only"),
                        ("public_coordinates","none")])
        if dst.execute("PRAGMA quick_check").fetchone()[0]!="ok": raise RuntimeError("sidecar integrity failure")
    total=len(result)
    summary={"hotels":total,"exclusive_review_categories":dict(bystatus),
             "published_and_draft_breakdown":{k:dict(v) for k,v in bylifecycle.items()},
             "lga_evidence_status":dict(lga_counts),"hotels_with_review_flags":sum(bool(r[-1]) for r in result),
             "review_flag_counts":dict(flags),"hotels_with_one_strong_candidate_site":strong_sites,
             "hotels_with_any_review_evidence":len(queue),
             "pins_approved_by_script":0,"production_database_changed":False}
    assert sum(bystatus.values())==total and sum(lga_counts.values())==total
    (a.output/"summary.json").write_text(json.dumps(summary,indent=2)+"\n",encoding="utf-8")
    print(json.dumps(summary,indent=2),flush=True)
    g.close()

if __name__=="__main__":
    main()
