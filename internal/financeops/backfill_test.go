package financeops

import (
	"database/sql"
	"hms/internal/hotel"
	_ "hms/internal/sqlitedriver"
	"math"
	"os"
	"strings"
	"testing"
)

func TestLegacyDryRun(t *testing.T) {
	rows := []hotel.StockMove{{ID: 2, Kind: "receive", Qty: 1.125, OnHandAfter: 1.125}, {ID: 4, Kind: "issue", Qty: -0.125, OnHandAfter: 1}}
	v, err := AuditQuantities(0, 0, 1000, rows)
	if err != nil || len(v) != 2 || v[1].After != 1000 || !v[0].NeedsCost {
		t.Fatal(v, err)
	}
	for _, q := range []float64{math.NaN(), math.Inf(-1), 0.0001, 1 << 54, 0.30000000000000004} {
		if _, err := LegacyUnits(q, 1000); err == nil {
			t.Fatal(q)
		}
	}
	rows[1].OnHandAfter = 1.1
	if _, err = AuditQuantities(0, 0, 1000, rows); err == nil {
		t.Fatal("broken chain")
	}
}

func TestStockMovementPagePlan(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	src, err := os.ReadFile("../hotel/migrations/0003_pos_stock.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(src)); err != nil {
		t.Fatal(err)
	}
	var id, parent, aux int
	var plan, version string
	if err = db.QueryRow("SELECT sqlite_version()").Scan(&version); err != nil {
		t.Fatal(err)
	}
	err = db.QueryRow("EXPLAIN QUERY PLAN SELECT id,kind,qty,on_hand_after FROM stock_moves WHERE stock_item_id=? AND id>? ORDER BY id LIMIT 200", 1, 2).Scan(&id, &parent, &aux, &plan)
	if err != nil || !strings.Contains(plan, "stock_moves_item") {
		t.Fatal(plan, err)
	}
	t.Log(version, plan)
}
