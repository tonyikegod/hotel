"""Read-only audit for stopped, fresh hmsload fixtures with only real edges.

Keep each database and its WAL together. Never point at a hotel database.
Only aggregate counts leave the audit. Any mismatch fails the run.
"""
import argparse
import json
import sqlite3
from collections import Counter
from contextlib import closing
from itertools import zip_longest
from pathlib import Path


def read(path):
    return closing(sqlite3.connect(path.resolve().as_uri() + "?mode=ro", uri=True))


def scalar(db, sql):
    return db.execute(sql).fetchone()[0]


def compare(edge, replica, counts):
    revision = scalar(edge, "SELECT max(seq) FROM changes")
    position = replica.execute("SELECT value FROM meta WHERE key='replica_seq'").fetchone()
    if not revision or not position or position[0] != str(revision):
        counts["wrong_position"] += 1
    for table in ("bookings", "folio_lines", "rooms", "room_types"):
        query = f"SELECT * FROM {table} ORDER BY id"
        if any(a != b for a, b in zip_longest(edge.execute(query), replica.execute(query))):
            counts[table + "_mismatch"] += 1
    desk = scalar(edge, "SELECT count(*) FROM bookings WHERE source='desk' AND status='confirmed'")
    counts["active"] += int(desk > 0)
    counts["desk"] += desk
    counts["online"] += scalar(edge, "SELECT count(*) FROM bookings WHERE source='online' AND status='confirmed'")
    counts["payments"] += scalar(edge, "SELECT count(*) FROM folio_lines WHERE kind='payment' AND voided=0")
    counts["bad_payments"] += scalar(edge, """
        SELECT count(*) FROM bookings b WHERE b.source='desk' AND b.status='confirmed'
        AND (SELECT count(*) FROM folio_lines f WHERE f.booking_id=b.id
             AND f.kind='payment' AND f.voided=0 AND f.method='cash' AND f.amount_kobo=1000000) != 1""")
    counts["overlaps"] += scalar(edge, """
        SELECT count(*) FROM bookings a JOIN bookings b ON a.room_id=b.room_id AND a.id<b.id
        WHERE a.status='confirmed' AND b.status='confirmed'
        AND a.check_in<b.check_out AND b.check_in<a.check_out""")
    counts["duplicate_requests"] += scalar(edge, """
        SELECT count(request_id)-count(DISTINCT request_id) FROM bookings WHERE request_id!=''""")


def audit(cloud, edges, hotels):
    counts = Counter()
    with read(cloud / "control.db") as ctl:
        tenants = dict(ctl.execute("SELECT slug,id FROM tenants"))
    if not 1 <= hotels <= 5000 or set(tenants) != {f"lt{i:04d}" for i in range(1, hotels+1)}:
        raise ValueError("expected a fresh, real-edge-only hmsload population")
    for slug, key in tenants.items():
        with read(edges / slug / "hotel.db") as edge, read(cloud / "tenants" / f"{int(key)}.db") as replica:
            compare(edge, replica, counts)
    return counts


def passed(counts, expected):
    return (counts["active"] == expected and counts["desk"] == counts["payments"]
            and not any(n for k, n in counts.items() if k not in ("active", "desk", "payments", "online")))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("cloud", type=Path)
    parser.add_argument("edges", type=Path)
    parser.add_argument("--hotels", type=int, required=True)
    args = parser.parse_args()
    result = audit(args.cloud, args.edges, args.hotels)
    print(json.dumps(result, sort_keys=True))
    raise SystemExit(0 if passed(result, args.hotels) else 1)
