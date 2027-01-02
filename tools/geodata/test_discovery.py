"""python3 -m unittest tools/geodata/test_discovery.py   (#278; made-up places only)"""
import csv
import json
import sqlite3
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).parent
sys.path.insert(0, str(HERE))
import optimize_index  # noqa: E402


class Names(unittest.TestCase):
    def test_key_is_the_server_s(self):
        for said, key in {"Trans-Ekulu": "transekulu", "Ọ̀yọ́": "oyo", "Ado Odo/Ota": "adoodoota", "": ""}.items():
            self.assertEqual(optimize_index.name_key(said), key)

    def test_names_can_be_added_twice(self):
        db = sqlite3.connect(":memory:", isolation_level=None)
        db.executescript("CREATE TABLE meta(k TEXT PRIMARY KEY,v TEXT);CREATE TABLE points(id INTEGER PRIMARY KEY,name TEXT);"
                         "INSERT INTO points VALUES(1,'Example Town'),(2,'Example-Town'),(3,'Ab'),(4,'')")
        for _ in range(2):
            optimize_index.add_names(db)
            self.assertEqual(db.execute("SELECT key,id FROM point_names").fetchall(), [("exampletown", 1), ("exampletown", 2)])
        self.assertEqual(db.execute("SELECT count(*) FROM points").fetchone()[0], 4)


class Hints(unittest.TestCase):
    """The reports of the evidence audit (#277), as that tool writes them."""

    def build(self, d):
        d = Path(d)
        for x in ("stage/guide", "tree", "sum"):
            (d / x).mkdir(parents=True)
        with sqlite3.connect(d / "stage/guide/guide.db") as g:
            g.execute("CREATE TABLE hotels(id INTEGER,name,address,city,state,lga,lifecycle,tenant_id)")
            g.executemany("INSERT INTO hotels VALUES(?,?,?,?,?,?,?,?)", [
                (1, "Example Inn", "1 Example Road, Alpha", "Alpha", "Delta", "", "published", None),
                (2, "Draft Inn", "2 Example Road, Alpha", "Alpha", "Delta", "", "draft", None),
                (3, "Joined Inn", "3 Example Road, Alpha", "Alpha", "Delta", "", "published", 7),
                (4, "Unsure Inn", "4 Example Road, Alpha", "Alpha", "Delta", "", "published", None),
                (5, "Pin Only Inn", "5 Example Road, Alpha", "Alpha", "Delta", "", "published", None)])
        with sqlite3.connect(d / "sum/hotel_evidence.staging.db") as r:
            r.execute("CREATE TABLE hotel_evidence(hotel_id INTEGER,proposed_lga_NOT_VERIFIED TEXT,lga_evidence_status TEXT)")
            r.executemany("INSERT INTO hotel_evidence VALUES(?,?,?)", [(i, "Uvwie", "candidate_lga_only" if i == 5 else "settlement_reference_lga") for i in range(1, 6)])
        with open(d / "tree/settlement_hierarchy_review.csv", "w", newline="") as f:
            w = csv.writer(f)
            w.writerow(["hotel_id", "state", "address_term", "classification", "settlement_name", "source_lga"])
            for i in range(1, 6):
                w.writerow([i, "Delta", "Alpha", "ambiguous" if i == 4 else "settlement_unique_reference", "Alpha", "Uvwie"])
        out = d / "hints.db"
        p = subprocess.run([sys.executable, str(HERE / "build_discovery_index.py"), "--stage", d / "stage", "--hierarchy", d / "tree", "--consolidated", d / "sum", "--output", out],
                           capture_output=True, text=True, check=True)
        return out, json.loads(p.stdout)

    def test_only_sure_public_hotels_and_no_position(self):
        with tempfile.TemporaryDirectory() as d:
            out, said = self.build(d)
            with sqlite3.connect(out) as db:
                self.assertEqual({r[0] for r in db.execute("SELECT hotel_id FROM areas")}, {1})
                columns = {r[1] for r in db.execute("PRAGMA table_info(areas)")}
            self.assertEqual(said["coordinates"], 0)
            self.assertFalse(columns & {"lat", "lng", "latitude", "longitude", "phone", "email"})


if __name__ == "__main__":
    unittest.main()
