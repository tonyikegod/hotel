package financeops

import (
	"hms/internal/hotel"
	"math"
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
