#!/usr/bin/env python3
"""Second-pass hotel/address evidence finder. Read-only; no pin publication.

Uses exact normalized names and address tokens, actual state polygons, and
explicit locality evidence. Outputs review candidates and reference locations
separately. A mapped street or building address is never a verified hotel.
"""
import argparse
import csv
import json
import math
import re
from collections import Counter, defaultdict, namedtuple
from pathlib import Path

from audit_hotel_matches import Geography, dbopen, key, statekey, csvwrite, REL

SUFFIX = {"st":"street","str":"street","rd":"road","ave":"avenue","av":"avenue",
          "cres":"crescent","cl":"close","dr":"drive","ln":"lane","blvd":"boulevard",
          "hwy":"highway","expy":"expressway"}
END = set(SUFFIX.values()) | {"way","lane","link","boulevard","terrace"}
NUMBER = re.compile(r"^[0-9]{1,6}[a-z]?$")
GENERIC = {"hotel","hotels","suite","suites","resort","resorts","guest","house",
           "lodge","lodges","inn","apartments","and","the","limited","ltd"}
Feature = namedtuple("Feature", "osm kind name alt street number city lat lng")

def namekey(s):
    ws = key((s or "").replace("&", " and ")).split()
    # Retain distinctive words, branch names and numbers.
    variants = {"hotels":"hotel","suites":"suite","resorts":"resort","lodges":"lodge"}
    return " ".join(variants.get(w,w) for w in ws)

def streetkey(s):
    ws = key(s).split()
    if ws and ws[-1] in SUFFIX:
        ws[-1] = SUFFIX[ws[-1]]
    return " ".join(ws)

def own_streets(address):
    """Only explicit on-street phrases, never opposite/beside/off references."""
    result = set()
    carry = ""
    for seg in re.split(r"[,;\n()]", address or ""):
        # Only the part before a relation word is potentially the hotel's street.
        if REL.search(seg):
            seg = REL.split(seg,maxsplit=1)[0]
        words = key(seg).split()
        while words and words[0] in {"no","number","plot","at","along","on","address"}:
            words.pop(0)
        if not words:
            carry = ""
            continue
        if len(words)==1 and NUMBER.fullmatch(words[0]):
            carry=words[0]
            continue
        num=words.pop(0) if NUMBER.fullmatch(words[0]) else carry
        carry=""
        # Require a street suffix at the end of the segment. No guessed suffix.
        if len(words)>=2 and SUFFIX.get(words[-1],words[-1]) in END:
            if any(NUMBER.fullmatch(w) for w in words[:-1]):
                continue
            result.add((streetkey(" ".join(words)),num))
    return sorted(result)

def metres(a,b):
    dy=(a[0]-b[0])*111195
    dx=(a[1]-b[1])*111195*math.cos(math.radians((a[0]+b[0])/2))
    return math.hypot(dx,dy)

def point(f): return (f.lat,f.lng)

def one_site(fs, radius):
    """Require all points to be close to each other; no chain bridging."""
    fs=list(fs)
    if not fs or len(fs)>200: return False
    return all(metres(point(a),point(b))<=radius
               for i,a in enumerate(fs) for b in fs[:i])

def anchor_evidence(f, anchors):
    # Explicit landmark references are more specific than settlement centres.
    # Multiple conflicting anchors never disambiguate a hotel.
    for kind, radius in (("landmark_reference",1000),("settlement_reference",5000)):
        refs=anchors.get(kind,[])
        if refs:
            return kind if all(metres(point(f),p)<=radius for p in refs) else ""
    return ""

def same_city(city, f):
    return bool(key(city) and key(city)==key(f.city))

def load_anchors(path):
    anchors=defaultdict(lambda: defaultdict(list))
    with path.open(newline="",encoding="utf-8") as f:
        for r in csv.DictReader(f):
            kind=r["classification"]
            if kind in ("landmark_reference","settlement_reference"):
                anchors[int(r["hotel_id"])][kind].append(
                    (float(r["reference_lat_NOT_HOTEL"]),float(r["reference_lng_NOT_HOTEL"])))
    return anchors

def main():
    ap=argparse.ArgumentParser(description=__doc__)
    for p in ("stage","geography","osm-index","audit","output"):
        ap.add_argument("--"+p,required=True,type=Path)
    a=ap.parse_args()
    a.output.mkdir(parents=True,exist_ok=False)
    g=dbopen(a.stage/"guide/guide.db"); d=dbopen(a.geography); o=dbopen(a.osm_index)
    geo=Geography(d)
    anchors=load_anchors(a.audit/"address_references.csv")
    baseline=set()
    for path in (a.audit/"candidate_audit.csv",a.audit/"run_candidate_audit.csv"):
        with path.open(newline="",encoding="utf-8") as f:
            baseline.update(int(r["hotel_id"]) for r in csv.DictReader(f)
                            if r["class"] in ("high","street") and r["state_check"]=="state_consistent")

    stays=defaultdict(dict); roads=defaultdict(dict); houses=defaultdict(dict)
    for r in o.execute("SELECT osm,kind,name,alt,street,number,city,lat_e6,lng_e6 FROM features WHERE kind IN ('stay','street','address')"):
        f=Feature(*r[:7],r[7]/1e6,r[8]/1e6)
        if not (3<=f.lat<=15 and 2<=f.lng<=16): continue
        if f.kind=="stay":
            for n in [f.name]+(f.alt or "").split("; "):
                k=namekey(n)
                if set(k.split())-GENERIC: stays[k][f.osm]=f
        if f.kind=="street":
            for n in [f.name]+(f.alt or "").split("; "):
                k=streetkey(n)
                if k: roads[k][f.osm]=f
        if f.kind in ("address","stay") and f.street and f.number:
            k=(streetkey(f.street),key(f.number))
            houses[k][f.osm]=f

    counts=Counter(); bystate=defaultdict(Counter)
    identity=[]; references=[]; reviewed=0; additional=set()
    def within_state(fs, state):
        return [f for f in fs if geo.check(state,f.lat,f.lng)[0]=="state_consistent"]
    def context(f, city, ref):
        if ref.get("landmark_reference") or ref.get("settlement_reference"):
            return anchor_evidence(f,ref)
        return "mapped_address_city" if same_city(city,f) else ""
    for hid,name,address,city,state,lifecycle in g.execute(
            "SELECT id,name,address,city,state,lifecycle FROM hotels WHERE lifecycle!='archived' ORDER BY id"):
        reviewed+=1
        st=statekey(state); refs=anchors.get(hid,{})
        own=own_streets(address)
        street_names={k for k,n in own}
        exact=within_state(stays.get(namekey(name),{}).values(),st)
        # A mapped identical name plus street, or explicit local context,
        # is useful review evidence; it still needs an independent check.
        def evidence(f):
            out=["exact_normalized_hotel_name","state_polygon"]
            if streetkey(f.street) in street_names: out.append("same_street")
            elif f.street and street_names: out.append("street_disagrees")
            if (streetkey(f.street),key(f.number)) in own and f.number: out.append("same_numbered_address")
            elif f.number and any(k==streetkey(f.street) and n for k,n in own): out.append("number_disagrees")
            if c:=context(f,city,refs): out.append(c)
            elif refs.get("landmark_reference") or refs.get("settlement_reference"):
                out.append("locality_disagrees")
            return out
        supported=[f for f in exact if len(evidence(f))>2 and not any(x.endswith("disagrees") for x in evidence(f))]
        disputed=any(any(x.endswith("disagrees") for x in evidence(f)) for f in exact)
        # Never select an identity among separated same-name hotels on just a
        # broad city anchor. Preserve every alternative for human review.
        if exact:
            if one_site(exact,100):
                category="identity_address_conflict" if disputed else ("identity_corroborated" if supported else "identity_name_only")
            else:
                category="identity_ambiguous"
            counts[category]+=1; bystate[state][category]+=1
            if hid not in baseline:
                counts[category+"_outside_baseline"]+=1
                if category=="identity_corroborated": additional.add(hid)
            for f in exact:
                identity.append((hid,name,state,city,lifecycle,category,int(hid in baseline),
                                 f.name,f.osm,f.lat,f.lng,"|".join(evidence(f)),len(exact)))
        # Match an explicit house number or street name using state AND local
        # evidence. These references are not the accommodation's coordinates.
        addr={}; road={}
        for sk,num in own:
            if num:
                for f in within_state(houses.get((sk,num),{}).values(),st):
                    if context(f,city,refs): addr[f.osm]=f
            for f in within_state(roads.get(sk,{}).values(),st):
                if context(f,city,refs): road[f.osm]=f
        if addr:
            fs=list(addr.values()); cat="numbered_address_reference" if one_site(fs,75) else "numbered_address_ambiguous"
        elif road:
            fs=list(road.values()); cat="street_reference" if one_site(fs,300) else "street_ambiguous"
        else:
            fs=[]; cat=""
        if fs:
            counts[cat]+=1; bystate[state][cat]+=1
            if hid not in baseline:
                counts[cat+"_outside_baseline"]+=1
                if cat.endswith("_reference"): additional.add(hid)
            unique=cat.endswith("_reference")
            # List all alternatives, without picking a hotel coordinate.
            for f in fs:
                references.append((hid,name,state,city,lifecycle,cat,int(hid in baseline),
                                   f.name,f.street,f.number,f.osm,
                                   f.lat if unique else "",f.lng if unique else "",
                                   context(f,city,refs),len(fs)))
        if reviewed%2000==0:
            print("Hotels reviewed:",reviewed,flush=True)

    csvwrite(a.output/"hotel_identity_review.csv",
        ["hotel_id","hotel","state","city","lifecycle","classification","already_high_or_street",
         "map_name","osm_element","candidate_lat","candidate_lng","evidence","same_name_features"],identity)
    csvwrite(a.output/"address_review.csv",
        ["hotel_id","hotel","state","city","lifecycle","classification","already_high_or_street",
         "map_name","map_street","map_number","osm_element","reference_lat_NOT_HOTEL",
         "reference_lng_NOT_HOTEL","locality_evidence","features"],references)
    csvwrite(a.output/"state_counts.csv",["state","classification","hotels"],
             [(s,c,n) for s,cs in sorted(bystate.items()) for c,n in sorted(cs.items())])
    summary={"hotels_reviewed":reviewed,"baseline_high_or_street":len(baseline),
             "distinct_hotels_by_classification":dict(counts),
             "identity_rows":len(identity),"address_rows":len(references),
             "distinct_outside_baseline_with_corroborated_identity_or_address_reference":len(additional),
             "pins_approved_by_script":0}
    (a.output/"summary.json").write_text(json.dumps(summary,indent=2)+"\n",encoding="utf-8")
    print(json.dumps(summary,indent=2),flush=True)
    g.close();d.close();o.close()

if __name__=="__main__":
    main()
