package cloud

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"hms/internal/hotel"
	"hms/internal/store"
)

// Room billing (T185).

// bank plays Paystack. It keeps every charge, so a test can say how much
// money really left each card.
type bank struct {
	mu     sync.Mutex
	txns   map[string]map[string]any
	taken  map[string]int   // successful charges per card
	money  map[string]int64 // and what they came to
	calls  int
	mode   string // "": works; "down": 500; "lost": takes the money, the answer never arrives; "decline"
	delay  time.Duration
	server *httptest.Server
}

func newBank(t testing.TB) *bank {
	b := &bank{txns: map[string]map[string]any{}, taken: map[string]int{}, money: map[string]int64{}}
	b.server = httptest.NewServer(http.HandlerFunc(b.serve))
	t.Cleanup(b.server.Close)
	return b
}

func (b *bank) set(mode string) { b.mu.Lock(); b.mode = mode; b.mu.Unlock() }

func (b *bank) serve(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	delay := b.delay
	b.mu.Unlock()
	time.Sleep(delay)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls++
	say := func(code int, ok bool, msg string, data any) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]any{"status": ok, "message": msg, "data": data})
	}
	if b.mode == "down" {
		say(500, false, "try later", nil)
		return
	}
	if ref, ok := strings.CutPrefix(r.URL.Path, "/transaction/verify/"); ok {
		if tx := b.txns[ref]; tx != nil {
			say(200, true, "", tx)
		} else {
			say(400, false, "Transaction reference not found.", nil)
		}
		return
	}
	var q struct {
		Amount, Reference, Email string
		Code                     string `json:"authorization_code"`
	}
	json.NewDecoder(r.Body).Decode(&q)
	kobo, _ := strconv.ParseInt(q.Amount, 10, 64)
	tx := map[string]any{"status": "abandoned", "amount": kobo, "currency": "NGN", "reference": q.Reference, "customer": map[string]any{"email": q.Email}}
	b.txns[q.Reference] = tx
	if q.Code == "" { // a checkout page
		say(200, true, "", map[string]any{"authorization_url": b.server.URL + "/pay/" + q.Reference, "reference": q.Reference})
		return
	}
	tx["status"] = "success"
	if b.mode == "decline" {
		tx["status"], tx["gateway_response"] = "failed", "Insufficient Funds"
	} else {
		b.taken[q.Code]++
		b.money[q.Code] += kobo
	}
	if b.mode == "lost" {
		say(504, false, "gateway timeout", nil)
		return
	}
	say(200, true, "", tx)
}

// smsLine plays the SMS company.
type smsLine struct {
	mu     sync.Mutex
	sent   []string
	down   atomic.Bool
	tries  atomic.Int64
	server *httptest.Server
}

func newSMSLine(t testing.TB) *smsLine {
	l := &smsLine{}
	l.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.tries.Add(1)
		if l.down.Load() {
			http.Error(w, "down", 503)
			return
		}
		var m map[string]string
		json.NewDecoder(r.Body).Decode(&m)
		l.mu.Lock()
		l.sent = append(l.sent, m["sms"])
		l.mu.Unlock()
		w.Write([]byte(`{"message_id":"1","message":"Successfully Sent"}`))
	}))
	t.Cleanup(l.server.Close)
	return l
}

func (l *smsLine) count(part string) (n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, m := range l.sent {
		if strings.Contains(m, part) {
			n++
		}
	}
	return n
}

type billingWorld struct {
	t    testing.TB
	s    *Server
	bank *bank
	sms  *smsLine
	day  atomic.Int64 // days since the start
	from time.Time
	tmpl []byte // an empty hotel's file
}

func newBillingWorld(t testing.TB) *billingWorld {
	w := &billingWorld{t: t, bank: newBank(t), sms: newSMSLine(t), from: time.Date(2027, 1, 4, 9, 0, 0, 0, lagos())}
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.db")
	h, err := hotel.OpenSmall(path)
	if err != nil {
		t.Fatal(err)
	}
	h.Close()
	if w.tmpl, err = os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{DataDir: filepath.Join(dir, "data"), PublicURL: "https://ghms.ng", Secret: strings.Repeat("x", 40), Now: w.now,
		Paystack: &Paystack{Secret: "sk", BaseURL: w.bank.server.URL}, SMS: &Termii{APIKey: "k", Sender: "HMS", Channel: "dnd", BaseURL: w.sms.server.URL}})
	if err != nil {
		t.Fatal(err)
	}
	s.control.now = w.now
	w.s = s
	t.Cleanup(s.Close)
	return w
}

func (w *billingWorld) now() time.Time { return w.from.AddDate(0, 0, int(w.day.Load())) }

func (w *billingWorld) date(days int) string { return lagosDate(w.from.AddDate(0, 0, days)) }

func (w *billingWorld) prices(b BillingSettings) {
	w.t.Helper()
	if err := w.s.control.SetBillingSettings(context.Background(), b); err != nil {
		w.t.Fatal(err)
	}
}

// ownerPlan is the price list the platform's owner chose in December 2026.
var ownerPlan = BillingSettings{PricePerRoomKobo: 1500_00, MinimumKobo: 7500_00, ExtraAfter: 50, ExtraRoomKobo: 1000_00, YearMonths: 10, TrialDays: 30, GraceDays: 3, CountHighest: true}

func (w *billingWorld) hotel(i, rooms int) int64 {
	w.t.Helper()
	res, err := w.s.control.db.Exec(`INSERT INTO tenants(name,slug,phone,created_at,mode) VALUES(?,?,?,?,'cloud')`,
		fmt.Sprintf("Inn %04d", i), fmt.Sprintf("inn%04d", i), fmt.Sprintf("+23480%08d", 30000000+i), stamp(w.now()))
	if err != nil {
		w.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	if _, err := w.s.control.db.Exec(`INSERT INTO owners(tenant_id,pass_hash,created_at) VALUES(?,'','')`, id); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(w.s.hotelFile(id), w.tmpl, 0o600); err != nil {
		w.t.Fatal(err)
	}
	w.rooms(id, rooms)
	return id
}

// rooms makes exactly n of the hotel's rooms switched on.
func (w *billingWorld) rooms(id int64, n int) {
	w.t.Helper()
	db, err := sql.Open("sqlite", w.s.hotelFile(id)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		w.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT OR IGNORE INTO room_types(id,name,rate_kobo,updated_at) VALUES(1,'Standard',2000000,'');
		WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM k WHERE i<` + strconv.Itoa(max(n, 1)) + `)
		INSERT OR IGNORE INTO rooms(id,number,room_type_id,active,updated_at) SELECT i,'R'||i,1,1,'' FROM k;
		UPDATE rooms SET active=(id<=` + strconv.Itoa(n) + `)`); err != nil {
		w.t.Fatal(err)
	}
}

func (w *billingWorld) run() *billRun {
	w.t.Helper()
	if err := w.s.RunBilling(context.Background()); err != nil {
		w.t.Fatal(err)
	}
	return w.s.lastBilling.Load()
}

func (w *billingWorld) sub(id int64) Subscription {
	w.t.Helper()
	sub, err := w.s.control.Subscription(context.Background(), id)
	if err != nil {
		w.t.Fatal(err)
	}
	return sub
}

func (w *billingWorld) bills(id int64) []Invoice {
	w.t.Helper()
	l, err := w.s.control.Invoices(context.Background(), id, 50)
	if err != nil {
		w.t.Fatal(err)
	}
	return l
}

func (w *billingWorld) state(id int64) string {
	t, err := w.s.control.TenantByID(context.Background(), id)
	if err != nil {
		w.t.Fatal(err)
	}
	return t.BillingState
}

// card gives a hotel a saved card that pays by itself.
func (w *billingWorld) card(id int64, code string, yearly bool) {
	w.t.Helper()
	ctx := context.Background()
	w.s.control.SaveCard(ctx, id, code, "Visa ending 4081", "a@b.c")
	w.s.control.SetAutoCharge(ctx, id, true)
	w.s.control.SetYearly(ctx, id, yearly)
}

func TestRoomPrices(t *testing.T) {
	p := planFor(ownerPlan, Subscription{}, "2027-01-01")
	for rooms, want := range map[int]int64{0: 7500, 1: 7500, 5: 7500, 6: 9000, 30: 45000, 50: 75000, 51: 76000, 60: 85000, 200: 225000} {
		if got := p.month(rooms); got != want*100 {
			t.Errorf("%d rooms: %s, want ₦%d", rooms, Naira(got), want)
		}
	}
	inv := p.bill(1, "2027-01-31", 31, 60, "")
	if inv.How() != "50 room(s) x ₦1,500 + 10 x ₦1,000" || inv.YearKobo != 850_000_00 || inv.freeMonths() != 2 || inv.PeriodEnd != "2027-02-28" {
		t.Errorf("bill for 60 rooms: %q %+v", inv.How(), inv)
	}
	if y := inv.choose(12, 31); y.PeriodEnd != "2028-01-31" || y.AmountKobo != 850_000_00 || y.Months != 12 {
		t.Errorf("a year from the 31st: %+v", y)
	}
	if y := p.bill(1, "2028-02-29", 29, 1, "").choose(12, 29); y.PeriodEnd != "2029-02-28" {
		t.Errorf("a year from 29 February: %s", y.PeriodEnd)
	}
	if h := p.bill(1, "2027-01-01", 1, 2, "").How(); h != "monthly minimum" {
		t.Error(h)
	}
	// A price of its own, and the day after it ends.
	sub := Subscription{OwnPrice: sql.NullInt64{Int64: 900_00, Valid: true}, OwnUntil: "2027-06-30"}
	if got := planFor(ownerPlan, sub, "2027-06-30").month(60); got != 54_000_00 {
		t.Errorf("own price: %s", Naira(got))
	}
	if got := planFor(ownerPlan, sub, "2027-07-01").month(60); got != 85_000_00 {
		t.Errorf("own price is over: %s", Naira(got))
	}
	// Nothing new set: the price is what it was before.
	if got := billAmount(60, BillingSettings{PricePerRoomKobo: 500_00}); got != 30_000_00 {
		t.Errorf("plain price: %s", Naira(got))
	}
}

func TestWrongPricesAreRefused(t *testing.T) {
	for name, change := range map[string]func(*BillingSettings){
		"extra dearer": func(b *BillingSettings) { b.ExtraRoomKobo = b.PricePerRoomKobo + 1 }, "negative extra": func(b *BillingSettings) { b.ExtraRoomKobo = -1 },
		"13 months": func(b *BillingSettings) { b.YearMonths = 13 }, "first hotels worse off": func(b *BillingSettings) { b.FoundingHotels, b.FoundingDays = 100, 10 },
	} {
		b := ownerPlan
		if change(&b); b.check() == nil {
			t.Error(name, "was accepted")
		}
	}
	if err := ownerPlan.check(); err != nil {
		t.Error(err)
	}
}

// Switching rooms off for bill day doesn't make the bill smaller.
func TestHighestRoomsAreBilled(t *testing.T) {
	w := newBillingWorld(t)
	w.prices(ownerPlan)
	sly, honest, broken := w.hotel(1, 30), w.hotel(2, 30), w.hotel(3, 30)
	w.run()
	w.rooms(honest, 12) // closed a floor long before the bill
	w.day.Store(1)
	w.run()
	w.day.Store(10)
	w.run() // both seen again within the last month
	w.rooms(sly, 30)
	w.day.Store(22)
	w.run()
	w.rooms(sly, 2)
	os.WriteFile(w.s.hotelFile(broken), []byte("not a database at all, only text"), 0o600)
	w.day.Store(23)
	r := w.run()
	if b := w.bills(sly); len(b) != 1 || b[0].Rooms != 30 || b[0].AmountKobo != 45_000_00 || b[0].RoomsDay != w.date(22) {
		t.Fatalf("rooms switched off on bill day: %+v", b)
	}
	if b := w.bills(honest); len(b) != 1 || b[0].Rooms != 30 { // had 30 on day 0, 23 days before
		t.Fatalf("closed floor, first bill: %+v", b)
	}
	// One hotel that can't be read gets no bill, a wrong one least of all, and stops nobody else.
	if len(w.bills(broken)) != 0 || r.Errors != 1 || r.Bills != 2 {
		t.Fatalf("broken hotel: %+v %+v", w.bills(broken), r)
	}
	// A month later the closed floor is no longer counted.
	w.s.settleBill(context.Background(), Tenant{ID: honest}, w.bills(honest)[0], 1, "hand", "x")
	w.day.Store(55)
	w.run()
	if b := w.bills(honest); len(b) != 2 || b[0].Rooms != 12 || b[0].RoomsDay != "" || b[0].AmountKobo != 18_000_00 {
		t.Fatalf("closed floor, second bill: %+v", b)
	}
}

func TestFirstHotelsGetTheirYear(t *testing.T) {
	w := newBillingWorld(t)
	p := ownerPlan
	old := w.hotel(1, 5)
	w.prices(p)
	w.run()
	p.FoundingHotels, p.FoundingDays = 3, 365
	w.prices(p)
	if b, _ := w.s.control.BillingSettings(t.Context()); b.FoundingLeft != 3 || b.FreeDays() != 365 ||
		!strings.HasPrefix(priceWords(b), "Your first year is free, for our first 3 hotels: 3 places left. After that it is ₦1,500 for each active room a month, ₦1,000 for each one after the first 50, and at least ₦7,500 a month. Pay for a whole year at once and 2 months are free.") {
		t.Fatalf("%+v %s", b, priceWords(b))
	}
	var ids []int64
	for i := 2; i <= 6; i++ {
		ids = append(ids, w.hotel(i, 5))
	}
	if b, _ := w.s.control.BillingSettings(t.Context()); b.FoundingLeft != 0 || b.FreeDays() != 30 { // before anything gave the places out
		t.Fatalf("promises places that are gone: %+v", b)
	}
	var wg sync.WaitGroup
	for range 8 { // the console and the billing run at the same moment
		wg.Add(1)
		go func() { defer wg.Done(); w.s.control.EnsureSubscriptions(context.Background(), p.TrialDays) }()
	}
	wg.Wait()
	for i, id := range ids {
		if sub, want := w.sub(id), map[bool]string{true: w.date(365), false: w.date(30)}[i < 3]; sub.DueDate != want || sub.Founding != (i < 3) {
			t.Errorf("new hotel %d: %+v", i+1, sub)
		}
	}
	if sub := w.sub(old); sub.DueDate != w.date(30) || sub.Founding {
		t.Errorf("a hotel from before changed: %+v", sub)
	}
}

func TestYearlyByCard(t *testing.T) {
	w := newBillingWorld(t)
	w.prices(ownerPlan)
	id := w.hotel(1, 30)
	w.run()
	w.card(id, "YEAR", true)
	for d := 23; d <= 33; d++ {
		w.day.Store(int64(d))
		w.run()
		w.run()
	}
	b := w.bills(id)
	if len(b) != 1 || b[0].Status != "paid" || b[0].Months != 12 || b[0].AmountKobo != 450_000_00 || w.bank.taken["YEAR"] != 1 || w.bank.money["YEAR"] != 450_000_00 {
		t.Fatalf("%+v, card %d times", b, w.bank.taken["YEAR"])
	}
	if sub := w.sub(id); sub.DueDate != addMonths(w.date(30), dayOf(w.date(30)), 12) || b[0].PeriodEnd != sub.DueDate || w.state(id) != "active" {
		t.Fatalf("%+v %+v %s", sub, b[0], w.state(id))
	}
}

// The bank took the money but its answer was lost. The card must not be
// charged again, today or tomorrow, and the bill is settled.
func TestLostAnswerNeverChargesTwice(t *testing.T) {
	w := newBillingWorld(t)
	w.prices(ownerPlan)
	id := w.hotel(1, 10)
	w.run()
	w.card(id, "CARD", false)
	w.day.Store(23)
	w.run()
	w.day.Store(30)
	w.bank.set("lost")
	w.run()
	if w.bank.taken["CARD"] != 1 || w.bills(id)[0].Status != "open" {
		t.Fatal("the test itself is wrong")
	}
	w.bank.set("down") // nobody can say what happened: wait, don't charge
	w.day.Store(31)
	w.run()
	w.run()
	if w.bank.taken["CARD"] != 1 {
		t.Fatalf("charged %d times", w.bank.taken["CARD"])
	}
	w.bank.set("")
	w.run()
	if w.bank.taken["CARD"] != 1 || w.bills(id)[0].Status != "paid" || w.state(id) != "active" {
		t.Fatalf("charged %d times, bill %s, hotel %s", w.bank.taken["CARD"], w.bills(id)[0].Status, w.state(id))
	}
	if n, _ := w.s.control.CountBillingRefunds(t.Context()); n != 0 {
		t.Fatal("asks for a refund")
	}
}

// An owner paid on the checkout page and the webhook was lost, for example
// while the server was restarting.
func TestLostWebhookIsFound(t *testing.T) {
	w := newBillingWorld(t)
	w.prices(ownerPlan)
	id := w.hotel(1, 10)
	w.run()
	w.day.Store(25)
	w.run()
	tn, _ := w.s.control.TenantByID(t.Context(), id)
	inv := w.bills(id)[0]
	u, err := w.s.startPayLink(t.Context(), tn, inv.choose(12, w.sub(id).AnchorDay))
	if err != nil {
		t.Fatal(err)
	}
	ref := u[strings.LastIndex(u, "/")+1:]
	w.day.Store(26)
	w.run()
	if a, _ := w.s.control.AttemptByReference(t.Context(), ref); a.Status != "pending" || a.Amount != 150_000_00 {
		t.Fatalf("an unpaid checkout page: %+v", a)
	}
	w.bank.mu.Lock()
	w.bank.txns[ref]["status"] = "success"
	w.bank.mu.Unlock()
	w.run()
	if b := w.bills(id)[0]; b.Status != "paid" || b.Months != 12 || b.AmountKobo != 150_000_00 || w.state(id) != "active" {
		t.Fatalf("%+v", b)
	}
	// The month's price can't buy the year.
	id2 := w.hotel(2, 10)
	w.run()
	w.day.Store(50)
	w.run()
	inv = w.bills(id2)[0]
	w.s.control.AddAttempt(t.Context(), Attempt{Reference: "sub-x", InvoiceID: inv.ID, Kind: "link", Amount: inv.YearKobo, Months: 12})
	w.s.billingPaid(t.Context(), "sub-x", paystackCharge{Status: "success", Currency: "NGN", Amount: inv.AmountKobo, Reference: "sub-x"})
	if a, _ := w.s.control.AttemptByReference(t.Context(), "sub-x"); w.bills(id2)[0].Status != "open" || a.Status != "refund_needed" {
		t.Fatalf("%+v %+v", w.bills(id2)[0], a)
	}
}

// A payment that lands while the run is suspending the hotel wins.
func TestPaymentBeatsTheBillingRun(t *testing.T) {
	w := newBillingWorld(t)
	w.prices(ownerPlan)
	id := w.hotel(1, 10)
	w.run()
	w.day.Store(23)
	w.run()
	w.day.Store(40)
	w.run()
	if w.state(id) != "suspended" {
		t.Fatal(w.state(id))
	}
	old := w.sub(id) // read by the run just before the money came
	if ok, err := w.s.settleBill(t.Context(), Tenant{ID: id}, w.bills(id)[0], 1, "link", "r"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if done, err := w.s.control.SetBillingStateFor(t.Context(), old, "suspended"); done || err != nil || w.state(id) != "active" {
		t.Fatal("a hotel that just paid was suspended", done, err, w.state(id))
	}
}

// The SMS company is down for a day: bills and states go on, few hotels are
// tried, and every message goes out once when it is back.
func TestSMSCompanyDown(t *testing.T) {
	w := newBillingWorld(t)
	w.prices(ownerPlan)
	const hotels = 60
	for i := 1; i <= hotels; i++ {
		w.hotel(i, 10)
	}
	w.run()
	w.sms.down.Store(true)
	w.day.Store(23)
	r := w.run()
	if n := w.sms.tries.Load(); r.Bills != hotels || r.Unsent != hotels || n > reminderTries+reminderSenders {
		t.Fatalf("%+v after %d tries", r, n)
	}
	w.sms.down.Store(false)
	w.day.Store(24)
	w.run()
	w.run()
	for i := 1; i <= hotels; i++ {
		if n := w.sms.count(fmt.Sprintf("Inn %04d", i)); n != 1 {
			t.Fatalf("hotel %d got %d messages", i, n)
		}
	}
}

func TestConsoleChangesBilling(t *testing.T) {
	w := newBillingWorld(t)
	s := w.s
	boss, helper := admin(t, s, "boss@x.example", "super"), admin(t, s, "s@x.example", "support")
	id := w.hotel(1, 20)
	other := w.hotel(2, 20)
	path := fmt.Sprintf("/hotels/%d/billing", id)
	// An older page that knows only four settings leaves the others alone.
	w.prices(ownerPlan)
	if c, r := call(s, boss, "POST", "/billing/settings", map[string]any{"price_per_room_kobo": 1500_00, "minimum_kobo": 7500_00, "trial_days": 30, "grace_days": 4}); c != 200 {
		t.Fatal(c, r)
	}
	if b, _ := s.control.BillingSettings(t.Context()); b.ExtraAfter != 50 || b.YearMonths != 10 || !b.CountHighest || b.GraceDays != 4 {
		t.Fatalf("%+v", b)
	}
	w.run()
	// Trying prices saves nothing.
	c, r := call(s, boss, "POST", "/billing/preview", map[string]any{"price_per_room_kobo": 2000_00})
	if c != 200 || r["now_kobo"] != float64(60_000_00) || r["new_kobo"] != float64(80_000_00) || r["hotels"] != float64(2) || r["more"] != float64(2) {
		t.Fatal(c, r)
	}
	if b, _ := s.control.BillingSettings(t.Context()); b.PricePerRoomKobo != 1500_00 {
		t.Fatal("trying a price saved it")
	}
	if c, _ := call(s, boss, "POST", path+"/price", map[string]any{"price_per_room_kobo": 1000_00}); c != 400 {
		t.Fatal("no reason needed", c)
	}
	if c, r := call(s, boss, "POST", path+"/price", map[string]any{"price_per_room_kobo": 1000_00, "until": w.date(40), "reason": "opened with us"}); c != 200 {
		t.Fatal(c, r)
	}
	for _, p := range []string{"/price", "/paid"} {
		if c, _ := call(s, helper, "POST", path+p, map[string]any{"reason": "x"}); c != 403 {
			t.Error("support may use", p, c)
		}
	}
	if c, _ := call(s, helper, "POST", "/billing/preview", map[string]any{}); c != 403 {
		t.Error("support may try prices", c)
	}
	w.day.Store(23)
	w.run()
	inv := w.bills(id)[0]
	if inv.AmountKobo != 20_000_00 || w.bills(other)[0].AmountKobo != 30_000_00 {
		t.Fatalf("%+v", inv)
	}
	boss = admin(t, s, "boss2@x.example", "super") // days later: signed in again
	// Paid by bank transfer, for a year.
	if c, _ := call(s, boss, "POST", path+"/paid", map[string]any{"invoice": w.bills(other)[0].ID, "months": 1, "reason": "GTB"}); c != 400 {
		t.Fatal("settled another hotel's bill", c)
	}
	if c, _ := call(s, boss, "POST", path+"/paid", map[string]any{"invoice": inv.ID, "months": 6, "reason": "GTB"}); c != 400 {
		t.Fatal("6 months", c)
	}
	if c, r := call(s, boss, "POST", path+"/paid", map[string]any{"invoice": inv.ID, "months": 12, "reason": "GTB 0042"}); c != 200 {
		t.Fatal(c, r)
	}
	if c, _ := call(s, boss, "POST", path+"/paid", map[string]any{"invoice": inv.ID, "months": 12, "reason": "GTB 0042"}); c != 409 {
		t.Fatal("paid twice", c)
	}
	if b := w.bills(id)[0]; b.PaidBy != "hand" || b.AmountKobo != 200_000_00 || w.state(id) != "active" {
		t.Fatalf("%+v", b)
	}
	c, r = call(s, boss, "GET", path, nil)
	if raw, _ := json.Marshal(r); c != 200 || !strings.Contains(string(raw), `"own":{"price_per_room_kobo":100000`) {
		t.Fatal(c, r)
	}
	if kobo, _, _ := s.control.SubscriptionTotals(t.Context(), stamp(w.now().Add(-time.Hour)), stamp(w.now().Add(time.Hour))); kobo != 200_000_00 {
		t.Fatal(kobo)
	}
	c, r = call(s, boss, "GET", "/ledger?kind=adjusted", nil)
	if raw, _ := json.Marshal(r); c != 200 || !strings.Contains(string(raw), "GTB 0042") || !strings.Contains(string(raw), "opened with us") {
		t.Fatal(c, r)
	}
}

// A database from before this change, with a bill waiting and one paid, keeps
// every amount and date.
func TestRoomBillingMigration(t *testing.T) {
	all, _ := fs.Sub(migrationsFS, "migrations")
	before := fstest.MapFS{}
	names, _ := fs.Glob(all, "*.sql")
	for _, n := range names {
		if n < "0042" {
			b, _ := fs.ReadFile(all, n)
			before[n] = &fstest.MapFile{Data: b}
		}
	}
	path := filepath.Join(t.TempDir(), "control.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := store.Migrate(db, before); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO tenants(name,slug,created_at,mode,billing_state) VALUES('A','aaa','','cloud','past_due');
		UPDATE billing_settings SET price_per_room_kobo=50000,minimum_kobo=500000;
		INSERT INTO subscriptions(tenant_id,due_date,anchor_day,trial,card_auth,updated_at) VALUES(1,'2027-02-04',4,0,'AUTH','');
		INSERT INTO billing_invoices(id,tenant_id,period_start,period_end,rooms,price_per_room_kobo,amount_kobo,status,paid_by,created_at) VALUES
		 (1,1,'2027-01-04','2027-02-04',12,50000,600000,'paid','link',''),(2,1,'2027-02-04','2027-03-04',12,50000,600000,'open','','');
		INSERT INTO billing_attempts(reference,invoice_id,kind,status,created_at,updated_at) VALUES('sub-2-link-a',2,'link','pending','','')`); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(db, all); err != nil {
		t.Fatal(err)
	}
	c := &Control{db: db, now: time.Now}
	set, err := c.BillingSettings(t.Context())
	if err != nil || set.CountHighest || set.ExtraAfter+set.YearMonths+set.FoundingLeft != 0 || planFor(set, Subscription{}, "").month(12) != 600000 {
		t.Fatalf("%+v %v", set, err)
	}
	l, err := c.Invoices(t.Context(), 1, 5)
	if err != nil || len(l) != 2 || l[0].AmountKobo != 600000 || l[0].Months != 1 || l[0].YearKobo != 0 || l[1].PaidBy != "link" {
		t.Fatalf("%+v %v", l, err)
	}
	// A payment started before the change still settles the bill.
	a, err := c.AttemptByReference(t.Context(), "sub-2-link-a")
	if err != nil || a.Amount != 0 || a.Months != 1 {
		t.Fatalf("%+v %v", a, err)
	}
	if ok, err := c.SettleInvoice(t.Context(), l[0].choose(a.Months, 4), "link", a.Reference, "2027-03-04", 4); !ok || err != nil {
		t.Fatal(ok, err)
	}
}

// TestBillingManyHotels lives through 14 months with many hotels and checks
// every kobo at the end. HMS_BILLING_HOTELS=1000 is the size of docs/room-billing.md.
func TestBillingManyHotels(t *testing.T) {
	hotels, _ := strconv.Atoi(os.Getenv("HMS_BILLING_HOTELS"))
	big := hotels > 0
	if !big {
		hotels = 45
	}
	w := newBillingWorld(t)
	w.prices(ownerPlan)
	type guest struct {
		id    int64
		rooms int
		kind  int // 0: pays monthly by card, 1: yearly by card, 2: by hand, 3: never pays, 4: free for good
	}
	var all []guest
	rooms := 0
	for i := 1; i <= hotels; i++ {
		g := guest{rooms: 5 + (i*37)%51, kind: []int{0, 0, 0, 1, 2, 2, 3, 0, 4}[i%9]} // 5 to 55 rooms, 30 on average
		g.id = w.hotel(i, g.rooms)
		rooms += g.rooms
		all = append(all, g)
	}
	w.run()
	for _, g := range all {
		switch g.kind {
		case 0, 1:
			w.card(g.id, fmt.Sprint("C", g.id), g.kind == 1)
		case 4:
			w.s.control.SetFree(t.Context(), g.id, true, w.date(0), 30)
		}
	}
	var took []int64
	step := func() {
		r := w.run()
		if r.Errors > 0 {
			t.Fatalf("day %d: %+v", w.day.Load(), r)
		}
		took = append(took, r.TookMS)
		if big && (r.Bills > 0 || r.TookMS > 1000) {
			t.Logf("day %3d: %4d hotels, %4d with work, %4d bills, %4d messages, %5d ms", w.day.Load(), r.Hotels, r.Looked, r.Bills, r.Messages, r.TookMS)
		}
	}
	const days = 460 // ends when every payment has had its second day
	for d := 1; d <= days; d++ {
		date := w.from.AddDate(0, 0, d)
		if big && date.Day() > 8 && date.Day() < 24 && d%7 != 0 { // nothing happens on these
			continue
		}
		w.day.Store(int64(d))
		// Bills fall due on the 3rd. Every month something goes wrong then,
		// and the bank can't be reached on the 4th.
		mode := ""
		switch date.Day() {
		case 3:
			mode = []string{"lost", "down", "decline"}[int(date.Month())%3]
		case 4:
			mode = "down"
		}
		w.bank.set(mode)
		if d%97 == 0 { // stopped half way through, as by a restart
			ctx, cancel := context.WithCancel(context.Background())
			go func() { time.Sleep(time.Duration(d%13) * time.Millisecond); cancel() }()
			w.s.RunBilling(ctx)
			cancel()
		}
		step()
		for _, g := range all {
			if g.kind == 2 {
				if inv, open, _ := w.s.control.OpenInvoice(t.Context(), g.id, w.sub(g.id).DueDate); open {
					w.s.settleBill(t.Context(), Tenant{ID: g.id}, inv, 1, "hand", "transfer")
				}
			}
		}
	}
	w.bank.set("")
	step()
	// Worked out here room by room in naira, not with the code under test.
	month := func(rooms int) (naira int64) {
		for r := 1; r <= rooms; r++ {
			if r <= 50 {
				naira += 1500
			} else {
				naira += 1000
			}
		}
		if naira < 7500 {
			naira = 7500
		}
		return naira
	}
	var paid int64
	for _, g := range all {
		seen, kobo := map[string]bool{}, int64(0)
		for _, b := range w.bills(g.id) {
			if seen[b.PeriodStart] {
				t.Fatalf("hotel %d has two bills for %s", g.id, b.PeriodStart)
			}
			seen[b.PeriodStart] = true
			want := month(g.rooms) * 100
			if b.Months == 12 {
				want *= 10
			}
			if b.AmountKobo != want || b.Rooms != g.rooms {
				t.Fatalf("hotel %d with %d rooms: %+v", g.id, g.rooms, b)
			}
			if b.Status == "paid" {
				kobo += b.AmountKobo
			}
		}
		paid += kobo
		state := w.state(g.id)
		switch g.kind {
		case 0, 1:
			if took := w.bank.money[fmt.Sprint("C", g.id)]; took != kobo || state != "active" {
				t.Fatalf("hotel %d (%d): %s left the card, bills say %s; %s", g.id, g.kind, Naira(took), Naira(kobo), state)
			}
		case 2:
			if state != "active" || len(seen) < 14 {
				t.Fatalf("hotel %d pays by hand: %s, %d bills", g.id, state, len(seen))
			}
		case 3:
			if state != "suspended" || len(seen) != 1 || kobo != 0 {
				t.Fatalf("hotel %d never pays: %s, %d bills", g.id, state, len(seen))
			}
		case 4:
			if state != "free" || len(seen) != 0 {
				t.Fatalf("hotel %d is free: %s, %d bills", g.id, state, len(seen))
			}
		}
	}
	if d, err := w.s.control.CheckBilling(t.Context()); err != nil || d.total() != 0 {
		t.Fatalf("records that don't agree: %+v %v", d, err)
	}
	if kept, err := w.s.control.KeptMessages(t.Context()); err != nil || len(kept) != 0 {
		t.Fatalf("%d messages never went out: %v", len(kept), err)
	}
	var most, sum int64
	for _, v := range took {
		most, sum = max(most, v), sum+v
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	st, _ := os.Stat(filepath.Join(w.s.cfg.DataDir, "control.db"))
	t.Logf("%d hotels, %d rooms, %d runs: %d ms on average, %d ms at most; %s billed and paid; %d MB from Go; control.db %d KB",
		hotels, rooms, len(took), sum/int64(len(took)), most, Naira(paid), m.Sys>>20, st.Size()>>10)
}

// The server stops while a reminder is on its way: it goes out later, once,
// and a receipt isn't forgotten although nothing asks for it again.
func TestReminderSurvivesACrash(t *testing.T) {
	w := newBillingWorld(t)
	w.prices(ownerPlan)
	id := w.hotel(1, 10)
	w.run()
	w.day.Store(23)
	bill := func() Invoice { return w.bills(id)[0] }
	// Begun by a run that died at once.
	if err := w.s.runBilling(context.WithValue(t.Context(), billRunKey{}, &billRun{}), &billRun{}); err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("due_soon:%d", bill().ID)
	if ok, err := w.s.control.ClaimNotice(t.Context(), key, "sms"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if r := w.run(); w.sms.count("free trial ends") != 0 || r.Unsent != 1 {
		t.Fatalf("sent while somebody may still be at it: %+v", r)
	}
	w.day.Store(24)
	w.run()
	w.run()
	if n := w.sms.count("free trial ends"); n != 1 {
		t.Fatalf("sent %d times after the crash", n)
	}
	// A declined card is told once, at that moment. The line is down.
	w.card(id, "CARD", false)
	w.day.Store(30)
	w.bank.set("decline")
	w.sms.down.Store(true)
	w.run()
	w.sms.down.Store(false)
	w.bank.set("")
	w.day.Store(31)
	w.run()
	w.run()
	if n := w.sms.count("card payment"); n != 1 {
		t.Fatalf("told %d times about the card", n)
	}
}

// Money in another currency, or a payment that isn't the one asked about,
// never settles a bill.
func TestPaymentMustMatchTheBill(t *testing.T) {
	w := newBillingWorld(t)
	w.prices(ownerPlan)
	id := w.hotel(1, 10)
	w.run()
	w.day.Store(23)
	w.run()
	inv := w.bills(id)[0]
	for ref, ch := range map[string]paystackCharge{
		"sub-usd":   {Status: "success", Currency: "USD", Amount: inv.AmountKobo, Reference: "sub-usd"},
		"sub-none":  {Status: "success", Amount: inv.AmountKobo, Reference: "sub-none"},
		"sub-other": {Status: "success", Currency: "NGN", Amount: inv.AmountKobo, Reference: "sub-somebody"},
		"sub-less":  {Status: "success", Currency: "NGN", Amount: inv.AmountKobo - 1, Reference: "sub-less"},
	} {
		w.s.control.AddAttempt(t.Context(), Attempt{Reference: ref, InvoiceID: inv.ID, Kind: "link", Amount: inv.AmountKobo})
		if ok, err := w.s.billingPaid(t.Context(), ref, ch); ok || err != nil || w.bills(id)[0].Status != "open" {
			t.Errorf("%s settled the bill: %v %v", ref, ok, err)
		}
	}
	d, err := w.s.control.CheckBilling(t.Context())
	if err != nil || d.PaidTwice != 3 || d.PaidNotShown+d.NoPayment+d.Behind != 0 {
		t.Fatalf("%+v %v", d, err)
	}
	// A payment recorded on a bill nobody marked as paid shows up.
	w.s.control.AddAttempt(t.Context(), Attempt{Reference: "sub-lost", InvoiceID: inv.ID, Kind: "link", Amount: inv.AmountKobo})
	w.s.control.SetAttempt(t.Context(), "sub-lost", "success", "")
	if d, _ := w.s.control.CheckBilling(t.Context()); d.PaidNotShown != 1 {
		t.Fatalf("%+v", d)
	}
}

// Several billing runs and the owner's payment at the same moment: one bill,
// one payment, one receipt.
func TestBillingRunsOverlap(t *testing.T) {
	w := newBillingWorld(t)
	w.prices(ownerPlan)
	var ids []int64
	for i := 1; i <= 12; i++ {
		id := w.hotel(i, 10)
		ids = append(ids, id)
	}
	w.run()
	for _, id := range ids {
		w.card(id, fmt.Sprint("C", id), false)
	}
	for _, d := range []int64{23, 30} {
		w.day.Store(d)
		var wg sync.WaitGroup
		for range 5 {
			wg.Add(1)
			go func() { defer wg.Done(); w.s.RunBilling(context.Background()) }()
		}
		wg.Wait()
	}
	for i, id := range ids {
		if b := w.bills(id); len(b) != 1 || b[0].Status != "paid" || w.bank.taken[fmt.Sprint("C", id)] != 1 {
			t.Errorf("hotel %d: %+v, card %d times", id, b, w.bank.taken[fmt.Sprint("C", id)])
		}
		if n := w.sms.count(fmt.Sprintf("Inn %04d", i+1)); n != 1 {
			t.Errorf("hotel %d got %d messages", id, n)
		}
	}
}
