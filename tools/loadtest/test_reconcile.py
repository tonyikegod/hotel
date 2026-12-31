"""No production database or external service is needed."""
import sqlite3
import tempfile
import unittest
from pathlib import Path

from reconcile import audit, passed


class ReconciliationTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.edge = self.root / "lt0001/hotel.db"
        self.copy = self.root / "tenants/1.db"
        self.sql(self.root / "control.db", """
          CREATE TABLE tenants(slug, id);
          INSERT INTO tenants VALUES ('lt0001',1);""")
        for db in (self.edge, self.copy):
            db.parent.mkdir()
            self.sql(db, """
              CREATE TABLE changes(seq);
              INSERT INTO changes VALUES (12);
              CREATE TABLE meta(key,value);
              INSERT INTO meta VALUES ('replica_seq','12');
              CREATE TABLE rooms(id);
              CREATE TABLE room_types(id);
              CREATE TABLE bookings(id,source,status,room_id,check_in,check_out,request_id);
              INSERT INTO bookings VALUES (1,'desk','confirmed',5,1,2,'a'),(2,'online','confirmed',5,2,3,'b');
              CREATE TABLE folio_lines(id,booking_id,kind,method,voided,amount_kobo);
              INSERT INTO folio_lines VALUES(1,1,'payment','cash',0,1000000);""")

    def sql(self, path, script):
        db = sqlite3.connect(path)
        try:
            db.executescript(script)
        finally:
            db.close()

    def check(self):
        return audit(self.root, self.root, 1)

    def test_back_to_back(self):
        self.assertTrue(passed(self.check(), 1))
        with self.assertRaises(ValueError):
            audit(self.root, self.root, 2)

    def test_gap_and_mismatch(self):
        self.sql(self.copy, "UPDATE meta SET value='13'; INSERT INTO rooms VALUES (8);")
        result = self.check()
        self.assertEqual((result["wrong_position"], result["rooms_mismatch"]), (1, 1))
        self.assertFalse(passed(result, 1))

    def test_identical_but_wrong_on_both(self):
        for db in (self.edge, self.copy):
            self.sql(db, """UPDATE bookings SET check_out=3, request_id='b' WHERE id=1;
              INSERT INTO folio_lines VALUES(2,1,'payment','cash',0,1000000);""")
        result = self.check()
        for key in ("duplicate_requests", "overlaps", "bad_payments"):
            self.assertEqual(result[key], 1)
        self.assertFalse(passed(result, 1))


if __name__ == "__main__":
    unittest.main()
