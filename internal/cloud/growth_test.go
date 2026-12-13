package cloud

import (
	"context"
	"strings"
	"testing"
)

func TestFirstSubscriptionRewardOnce(t *testing.T) {
	s, e := New(Config{DataDir: t.TempDir(), Secret: strings.Repeat("x", 40)})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	db := s.control.db
	for _, q := range []string{
		`INSERT INTO tenants(name,slug,created_at,mode) VALUES('A','aaa','','cloud'),('B','bbb','','cloud')`,
		`INSERT INTO referrals(tenant_id,referrer,days) VALUES(2,1,7)`,
		`INSERT INTO subscriptions(tenant_id,due_date,anchor_day,updated_at) VALUES(1,'2030-02-01',1,''),(2,'2030-01-01',1,'')`,
		`INSERT INTO billing_invoices(tenant_id,period_start,period_end,rooms,price_per_room_kobo,amount_kobo,status,created_at) VALUES(2,'2030-01-01','2030-02-01',1,100,100,'open','')`,
	} {
		if _, e = db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < 2; i++ {
		ok, e := s.control.SettleInvoice(context.Background(), Invoice{ID: 1, TenantID: 2, AmountKobo: 100}, "link", "ref", "2030-02-01", 1)
		if e != nil || ok != (i == 0) {
			t.Fatal(ok, e)
		}
	}
	var n int
	if e = db.QueryRow("SELECT count(*) FROM subscriptions WHERE due_date='2030-02-08'").Scan(&n); e != nil || n != 2 {
		t.Fatal(n, e)
	}
	s.countTap(1, "view")
	s.countTap(1, "view")
	s.flushMetrics(context.Background())
	if e = db.QueryRow("SELECT total FROM listing_stats").Scan(&n); e != nil || n != 2 {
		t.Fatal(n, e)
	}
}
