"""Offline, synthetic end-to-end gate for the four stage-only evidence tools."""
import csv
import hashlib
import json
import sqlite3
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent


def csvrows(path):
    with path.open(newline="", encoding="utf-8") as f:
        return list(csv.DictReader(f))


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


class HotelEvidence(unittest.TestCase):
    def test_pipeline_read_only_and_conservative(self):
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp)
            stage = p / "stage"
            (stage / "guide").mkdir(parents=True)
            guide = stage / "guide/guide.db"
            geo = p / "geography.db"
            osm = p / "osm.db"
            settlements = p / "settlements.geojsonseq"
            with sqlite3.connect(guide) as db:
                db.executescript("""
                    CREATE TABLE hotels(id INTEGER PRIMARY KEY,name,address,city,state,lga,lifecycle);
                    CREATE TABLE pins(id INTEGER PRIMARY KEY,hotel_id,class,precision,lat_e6,lng_e6,source,status);
                    CREATE TABLE locate_items(run_id,hotel_id,class,precision,lat_e6,lng_e6,status);
                    INSERT INTO hotels VALUES
                    (1,'Test Hotel','12 Palm Road, Sample Town','Sample Town','Delta','Sample LGA','published'),
                    (2,'Wrong State Hotel','Unknown','Unknown','Delta','','published'),
                    (3,'Reference Hotel','Opposite Sample Market','Sample Town','Delta','Sample LGA','published'),
                    (4,'Ambiguous Hotel','Opposite Chain Market','Unknown','Delta','','published'),
                    (5,'Archived Hotel','12 Palm Road','Sample Town','Delta','','archived'),
                    (6,'No Evidence Hotel','','','Delta','','draft');
                    INSERT INTO pins VALUES
                    (1,1,'high','building',5500000,5500000,'synthetic','candidate'),
                    (2,2,'high','building',5500000,6500000,'synthetic','candidate'),
                    (3,5,'high','building',5500000,5500000,'synthetic','candidate');
                    INSERT INTO locate_items VALUES
                    (7,1,'high','building',5500000,5500000,'done');
                """)
            with sqlite3.connect(geo) as db:
                db.executescript("""
                    CREATE TABLE meta(k TEXT PRIMARY KEY,v TEXT);
                    INSERT INTO meta VALUES('fast_geometry_version','1');
                    CREATE TABLE regions(id INTEGER PRIMARY KEY,rank INTEGER,name TEXT,source TEXT,geometry TEXT);
                    CREATE VIRTUAL TABLE named_region_boxes USING rtree(id,west,east,south,north);
                    CREATE TABLE points(name,lat,lng,source);
                    INSERT INTO points VALUES('Sample Town',5.5,5.5,'synthetic');
                """)
                for i, rank, name, source, w, e, s, n in [
                    (1,1,"Delta","state",5,6,5,6),
                    (2,1,"Edo","state",6,7,5,6),
                    (3,2,"Sample LGA","lga",5.1,5.9,5.1,5.9),
                    (4,3,"Sample Town","town",5.2,5.8,5.2,5.8),
                    (5,5,"Sample Ward","ward",5.3,5.7,5.3,5.7),
                ]:
                    ring = [[w,s],[e,s],[e,n],[w,n],[w,s]]
                    db.execute("INSERT INTO regions VALUES(?,?,?,?,?)",(i,rank,name,source,json.dumps([[ring]])))
                    db.execute("INSERT INTO named_region_boxes VALUES(?,?,?,?,?)",(i,w,e,s,n))
            with sqlite3.connect(osm) as db:
                db.executescript("""
                    CREATE TABLE features(osm TEXT,kind TEXT,name TEXT,alt TEXT,street TEXT,number TEXT,city TEXT,lat_e6 INTEGER,lng_e6 INTEGER);
                    INSERT INTO features VALUES
                    ('stay1','stay','Test Hotel','','Palm Road','12','Sample Town',5500000,5500000),
                    ('market','landmark','Sample Market','','','','Sample Town',5500100,5500100),
                    ('chainmiddle','landmark','Chain Market','','','','Sample Town',5500000,5500000),
                    ('chainleft','landmark','Chain Market','','','','Sample Town',5500000,5499000),
                    ('chainright','landmark','Chain Market','','','','Sample Town',5500000,5501000);
                """)
            settlements.write_text(json.dumps({"type":"Feature","properties":{"statename":"Delta","lganame":"Sample LGA","wardname":"Sample Ward","set_name":"Sample Town","set_id":"sample"},"geometry":{"type":"Point","coordinates":[5.5,5.5]}})+"\n", encoding="utf-8")
            inputs = [guide,geo,osm,settlements]
            before = {f:digest(f) for f in inputs}
            audit,match,hierarchy,output = [p / s for s in ("audit","match","hierarchy","consolidated")]
            def run(script, *opts):
                subprocess.run([sys.executable, str(ROOT/script), *map(str,opts)], check=True, capture_output=True, text=True)
            run("audit_hotel_matches.py","--stage",stage,"--geography",geo,"--osm-index",osm,"--run",7,"--output",audit)
            run("match_hotel_evidence.py","--stage",stage,"--geography",geo,"--osm-index",osm,"--audit",audit,"--output",match)
            run("match_hierarchy.py","--stage",stage,"--geography",geo,"--settlements",settlements,"--audit",audit,"--match",match,"--output",hierarchy)
            run("consolidate_hotel_evidence.py","--stage",stage,"--audit",audit,"--match",match,"--hierarchy",hierarchy,"--output",output)
            self.assertEqual(before,{f:digest(f) for f in inputs})
            self.assertEqual({r["hotel_id"]:r["state_check"] for r in csvrows(audit/"candidate_audit.csv")},{"1":"state_consistent","2":"state_conflict"})
            refs = {(r["hotel_id"],r["address_phrase"]):r for r in csvrows(audit/"address_references.csv")}
            self.assertEqual(refs["3","sample market"]["classification"],"landmark_reference")
            ambiguous = refs["4","chain market"]
            self.assertEqual(ambiguous["classification"],"landmark_ambiguous")
            self.assertEqual(ambiguous["reference_lat_NOT_HOTEL"],"")
            self.assertEqual(ambiguous["reference_lng_NOT_HOTEL"],"")
            actual = csvrows(output/"all_hotel_evidence.csv")
            self.assertEqual({r["hotel_id"] for r in actual},{"1","2","3","4","6"})
            self.assertEqual(len(actual),5)
            self.assertIn("wrong_state_candidate",next(r for r in actual if r["hotel_id"]=="2")["review_flags"])
            summary = json.loads((output/"summary.json").read_text())
            self.assertEqual(sum(summary["exclusive_review_categories"].values()),5)
            self.assertEqual(summary["pins_approved_by_script"],0)
            self.assertFalse(summary["production_database_changed"])
            with sqlite3.connect(output/"hotel_evidence.staging.db") as db:
                self.assertEqual(db.execute("PRAGMA quick_check").fetchone(),("ok",))
                self.assertEqual(db.execute("SELECT count(*) FROM hotel_evidence").fetchone(),(5,))
                fields = [r[1] for r in db.execute("PRAGMA table_info(hotel_evidence)")]
                self.assertFalse(any("lat" in f or "lng" in f or "coordinate" in f for f in fields))
            # Existing output directories must be rejected before any overwrite.
            old = digest(output/"summary.json")
            with self.assertRaises(subprocess.CalledProcessError):
                run("consolidate_hotel_evidence.py","--stage",stage,"--audit",audit,"--match",match,"--hierarchy",hierarchy,"--output",output)
            self.assertEqual(old,digest(output/"summary.json"))


if __name__ == "__main__":
    unittest.main()
