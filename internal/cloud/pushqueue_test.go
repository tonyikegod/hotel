package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hms/internal/hotel"
	"hms/internal/link"
)

func TestPushQueue(t *testing.T) {
	q := &pushQueue{free: 1 << 20, wait: 5 * time.Second}
	var inside, most atomic.Int64
	var wg sync.WaitGroup
	for range 400 {
		size := 1 + rand.Int64N(1<<20)
		wg.Add(1)
		go func() {
			defer wg.Done()
			done, ok := q.enter(t.Context(), size)
			if !ok {
				t.Error("not let in")
				return
			}
			n := inside.Add(size)
			for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
			}
			time.Sleep(time.Millisecond)
			inside.Add(-size)
			done()
			done() // twice gives nothing back twice
		}()
	}
	wg.Wait()
	if most.Load() > 1<<20 || q.free != 1<<20 || len(q.waiting) != 0 {
		t.Errorf("%d in at once, %d free after, %d waiting", most.Load(), q.free, len(q.waiting))
	}
	// One that gives up, or waits too long, leaves no hole in the line.
	q.wait = 50 * time.Millisecond
	done, _ := q.enter(t.Context(), 900<<10)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if _, ok := q.enter(gone, 900<<10); ok {
		t.Error("let in though it had gone")
	}
	if _, ok := q.enter(t.Context(), 900<<10); ok {
		t.Error("let in with no room")
	}
	if small, ok := q.enter(t.Context(), 10<<10); !ok {
		t.Error("there was room for a small one")
	} else {
		small()
	}
	done()
	if q.free != 1<<20 || len(q.waiting) != 0 {
		t.Error(q.free, len(q.waiting))
	}
	q.waiting = make([]*pushTurn, pushLine)
	for i := range q.waiting {
		q.waiting[i] = &pushTurn{size: 2 << 20}
	}
	if _, ok := q.enter(t.Context(), 1); ok {
		t.Error("the line has an end")
	}
}

// Three hundred hotels come back in the same second after an outage, each
// with its whole day, some answers get lost and everything is sent again. No
// hotel loses or doubles a change, none gets another's, and guests' pages
// answer meanwhile (T241).
func TestEveryHotelComesBackAtOnce(t *testing.T) {
	hotels := 300
	if testing.Short() {
		hotels = 40
	}
	ctx := context.Background()
	dir := t.TempDir()
	s, err := New(Config{DataDir: dir, PublicURL: "https://ghms.test", BaseDomain: "ghms.test", Secret: strings.Repeat("s", 40)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// What a hotel did: made once, with a room's number to tell hotels apart.
	pc, err := hotel.Open(filepath.Join(dir, "pc.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	rt, err := pc.SaveRoomType(ctx, hotel.RoomType{Name: "Standard", RateKobo: 20_000_00, Capacity: 2, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		if _, err := pc.SaveRoom(ctx, hotel.Room{Number: fmt.Sprint(100 + i), RoomTypeID: rt.ID, Active: true}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 150 {
		if _, err := pc.AddExpense(ctx, hotel.Expense{Date: pc.Today(), Category: "Diesel", AmountKobo: int64(1000 + i), Description: strings.Repeat("x", 100)}, hotel.Actor{Name: "Ada"}); err != nil {
			t.Fatal(err)
		}
	}
	day, err := pc.ChangesAfter(ctx, 0, 5000)
	if err != nil {
		t.Fatal(err)
	}
	last := day[len(day)-1].Seq
	srv := httptest.NewServer(s)
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: hotels}}
	type one struct {
		id    int64
		token string
		rows  []hotel.Change
	}
	var all []one
	for i := range hotels {
		tn, err := s.control.CreateTenant(ctx, SignupInput{Name: fmt.Sprintf("Storm %03d", i), Slug: fmt.Sprintf("storm-%03d", i), Email: fmt.Sprintf("s%d@example.com", i), Password: "long-password", Mode: "edge"})
		if err != nil {
			t.Fatal(err)
		}
		code, err := s.control.NewPairingCode(ctx, tn.ID, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		_, token, err := s.control.Pair(ctx, code, "PC")
		if err != nil {
			t.Fatal(err)
		}
		mine := make([]hotel.Change, len(day))
		for j, c := range day {
			mine[j] = c
			mine[j].Data = json.RawMessage(strings.ReplaceAll(string(c.Data), "xxxxx", fmt.Sprintf("%05d", i)))
		}
		all = append(all, one{tn.ID, token, mine})
	}

	// Less room than they need together, so that some must wait.
	s.pushes.free = 2 << 20
	var busy, lost atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, h := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewPCG(uint64(h.id), 241))
			<-start
			at := int64(0) // the last change the VPS is known to have
			for tries := 0; at < last; tries++ {
				if tries > 200 {
					t.Errorf("hotel %d never finished", h.id)
					return
				}
				body, _ := json.Marshal(link.ChangeBatch{Changes: h.rows[at:min(at+100, last)]})
				req, _ := http.NewRequest("POST", srv.URL+link.PathChanges, bytes.NewReader(body))
				req.Header.Set("Authorization", "Bearer "+h.token)
				res, err := client.Do(req)
				if err != nil {
					t.Error(err)
					return
				}
				var st link.State
				json.NewDecoder(res.Body).Decode(&st)
				res.Body.Close()
				switch {
				case res.StatusCode == http.StatusServiceUnavailable:
					busy.Add(1)
					time.Sleep(time.Duration(20+r.IntN(50)) * time.Millisecond)
				case res.StatusCode != 200:
					t.Errorf("hotel %d: %d", h.id, res.StatusCode)
					return
				case r.IntN(4) == 0: // the answer got lost: the same again
					lost.Add(1)
				default:
					at = st.LastSeq
				}
			}
		}()
	}
	// Guests look at pages all the while.
	stop, guests := make(chan struct{}), make(chan time.Duration)
	go func() {
		var slowest time.Duration
		for {
			select {
			case <-stop:
				guests <- slowest
				return
			default:
			}
			began := time.Now()
			if res, err := client.Get(srv.URL + "/"); err != nil || res.StatusCode != 200 {
				t.Error("a guest's page:", err)
			} else {
				res.Body.Close()
			}
			slowest = max(slowest, time.Since(began))
			time.Sleep(20 * time.Millisecond)
		}
	}()
	began := time.Now()
	close(start)
	wg.Wait()
	took := time.Since(began)
	close(stop)
	slowest := <-guests
	t.Logf("%d hotels, %d changes each, took %v; %d were asked to wait, %d answers lost; a guest waited at most %v", hotels, last, took.Round(time.Millisecond), busy.Load(), lost.Load(), slowest.Round(time.Millisecond))
	if slowest > 10*time.Second {
		t.Error("guests had to wait for the hotels")
	}
	if s.pushes.free != 2<<20 {
		t.Errorf("%d bytes free after, not all", s.pushes.free)
	}
	for i, h := range all {
		db, err := s.hotels.get(h.id)
		if err != nil {
			t.Fatal(err)
		}
		if seq, err := db.ReplicaSeq(ctx); err != nil || seq != last {
			t.Errorf("hotel %d: at change %d of %d, %v", i, seq, last, err)
		}
		rows, err := db.ExpensesPage(ctx, pc.Today(), time.Now().AddDate(0, 0, 2).Format("2006-01-02"), 0, 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		list, err := db.Expenses(ctx, pc.Today(), time.Now().AddDate(0, 0, 2).Format("2006-01-02"))
		if err != nil {
			t.Fatal(err)
		}
		want := int64(0)
		for j := range 150 {
			want += int64(1000 + j)
		}
		if list.TotalKobo != want || len(rows.Items) == 0 || !strings.HasPrefix(rows.Items[0].Description, fmt.Sprintf("%05d", i)) {
			t.Errorf("hotel %d: %d kobo, want %d", i, list.TotalKobo, want)
		}
	}
}
