"""Dev-only SQL comparison, from repository root. No hotel database is opened."""
import platform
import resource
import sqlite3
import tempfile
import time
from pathlib import Path


def source(name):
    return Path("internal/hotel", name + ".go").read_text(encoding="utf8")


booking = source("bookings").split("const bookingSelect = `")[1].split("`")[0]
batch = source("owed").split("const owedQuery = `")[1].split("`\n\n")[0]
batch = batch.replace("` + bookingSelect + `", booking)
single = "SELECT\n" + source("folio").split("err := q.QueryRow(`SELECT\n")[1].split("`")[0]
cutoff = ("2026-12-01",)
tax = "SELECT name, rate_bp, applies_to, in_bar_prices, effective_from, effective_to FROM taxes ORDER BY id"
schema = """
 CREATE TABLE bookings(id integer primary key,ref,room_id,guest_id,check_in,check_out,status,source,hold_expires_at,total_kobo,payment_ref,cancel_reason,cancel_fee_kobo,created_at,group_id,arrived_at);
 CREATE TABLE rooms(id integer primary key,number,room_type_id,hk_status);
 CREATE TABLE room_types(id integer primary key,name);
 CREATE TABLE guests(id integer primary key,name,phone,email);
 CREATE TABLE booking_groups(id integer primary key,name);
 CREATE TABLE folio_lines(booking_id INTEGER,kind,amount_kobo,reference,voided);
 CREATE TABLE party_docs(booking_id INTEGER,kind,kobo,status); CREATE INDEX party_docs_booking ON party_docs(booking_id);
 CREATE TABLE taxes(name,rate_bp,applies_to,in_bar_prices,effective_from,effective_to,id integer primary key);
 INSERT INTO rooms VALUES(1,'101',1,'clean');
 INSERT INTO room_types VALUES(1,'Standard');
 INSERT INTO guests VALUES(1,'Fixture','','');
 INSERT INTO taxes VALUES('Fixture',750,'all',1,'2025-01-01','',1);
 CREATE INDEX by_booking ON folio_lines(booking_id);
 CREATE INDEX bookings_status ON bookings(status,check_in); CREATE INDEX bookings_check_out ON bookings(check_out,check_in);
"""


def baseline(db):
    result = []
    where = " WHERE b.status='checked_in' OR (b.status='checked_out' AND b.check_out>=?)"
    for row in db.execute(booking + where, cutoff):
        db.execute("SELECT total_kobo,cancel_fee_kobo,check_in FROM bookings WHERE id=?", (row[0],)).fetchone()
        company = db.execute("SELECT COALESCE(SUM(kobo),0) FROM party_docs WHERE booking_id=? AND kind='charge' AND status='approved'", (row[0],)).fetchone()
        result.append(row + db.execute(single, (row[0],)).fetchone() + company)
        db.execute(tax).fetchall()
    return sorted(result)


def candidate(db):
    db.execute(tax).fetchall()
    return sorted(db.execute(batch, cutoff))


def grow(db, previous, size):
    # Keep 900 stays in scope as older history grows. Exercise charges,
    # payments, discounts, refunds, bar references and voided rows.
    db.executemany(
        """INSERT INTO bookings VALUES(?, ?,1,1,'2024-12-01',?,'checked_out',
        'desk','',2500000,'','',0,'',0,'')""",
        ((i, str(i), "2026-12-15" if i < 900 else "2025-%02d-%02d" % (i % 12 + 1, i % 27 + 1))
         for i in range(previous // 10, size // 10)),
    )
    kinds = ["charge", "payment", "discount", "refund"]
    db.executemany(
        "INSERT INTO folio_lines VALUES(?,?,?,?,?)",
        ((i // 10, kinds[i % 4], i % 14537, "ORD-01" if i % 8 == 0 else "", int(i % 17 == 0))
         for i in range(previous, size)),
    )
    db.commit()
    db.execute("ANALYZE")


def measure(db):
    previous = 0
    for size in [10000, 100000, 1000000]:
        grow(db, previous, size)
        previous = size
        print(size, db.execute("EXPLAIN QUERY PLAN " + batch, cutoff).fetchall())
        original = baseline(db)
        if len(original) != 900 or original != candidate(db):
            raise ValueError("read results differ")
        samples = {baseline: [], candidate: []}
        for i in range(100):
            for fn in ([candidate, baseline] if i % 2 else [baseline, candidate]):
                start = time.perf_counter_ns()
                fn(db)
                samples[fn].append((time.perf_counter_ns() - start) / 1e6)
        for fn, values in samples.items():
            values.sort()
            print(size, fn.__name__, "p50/p95/p99 ms", [round(values[i-1], 2) for i in (50, 95, 99)])
        print("peak RSS", resource.getrusage(resource.RUSAGE_SELF).ru_maxrss)


if __name__ == "__main__":
    print(sqlite3.sqlite_version, platform.machine(), platform.python_version())
    with tempfile.TemporaryDirectory() as directory:
        connection = sqlite3.connect(Path(directory, "synthetic.db"))
        try:
            connection.executescript(schema)
            measure(connection)
        finally:
            connection.close()
