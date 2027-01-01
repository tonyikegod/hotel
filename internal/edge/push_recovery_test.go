package edge

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"hms/internal/hotel"
	"hms/internal/link"
)

func openPushTestHotel(t *testing.T) *hotel.Hotel {
	t.Helper()
	h, err := hotel.Open(filepath.Join(t.TempDir(), "hotel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h
}

func newPushTestEdge(t *testing.T, url string, client *http.Client) *Server {
	t.Helper()
	s := &Server{Hotel: openPushTestHotel(t), cfg: Config{CloudURL: url}, client: client, log: slog.Default(), notify: make(chan struct{}, 1)}
	s.Hotel.OnChange = s.kick
	return s
}

func waitPushPosition(t *testing.T, s *Server, want int64) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		got, blocked := s.pushedSeq, s.syncBlocked
		s.mu.Unlock()
		if blocked == "" && got == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t.Fatalf("push position %d, want %d; blocked: %s", s.pushedSeq, want, s.syncBlocked)
}

func TestRunningPushRecoversAfterCloudRollback(t *testing.T) {
	initial, restored := openPushTestHotel(t), openPushTestHotel(t)
	var current atomic.Pointer[hotel.Hotel]
	current.Store(initial)
	var states atomic.Int64
	var gap atomic.Bool
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := current.Load()
		switch r.URL.Path {
		case link.PathState:
			states.Add(1)
			seq, err := h.ReplicaSeq(r.Context())
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			json.NewEncoder(w).Encode(link.State{LastSeq: seq})
		case link.PathChanges:
			var batch link.ChangeBatch
			if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			seq, err := h.ApplyChanges(r.Context(), batch.Changes)
			if err != nil {
				gap.Store(true)
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			json.NewEncoder(w).Encode(link.State{LastSeq: seq})
		default:
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()
	s := newPushTestEdge(t, remote.URL, remote.Client())
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	defer func() {
		cancel()
		<-done
	}()
	// Start the loop before recording any room changes.
	go func() {
		defer close(done)
		s.pushLoop(ctx)
	}()
	rt, err := s.Hotel.SaveRoomType(ctx, hotel.RoomType{Name: "Standard", Capacity: 2, RateKobo: 100000})
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.Hotel.LastChangeSeq(ctx)
	if err != nil || before <= 0 {
		t.Fatal(before, err)
	}
	waitPushPosition(t, s, before)
	if seq, err := initial.ReplicaSeq(ctx); err != nil || seq != before {
		t.Fatal(seq, err)
	}
	// Replace the cloud database with an older, empty copy while this PC
	// keeps running. The next upload is rejected by real ApplyChanges.
	current.Store(restored)
	if _, err := s.Hotel.SaveRoom(ctx, hotel.Room{Number: "101", RoomTypeID: rt.ID, Active: true}); err != nil {
		t.Fatal(err)
	}
	latest, err := s.Hotel.LastChangeSeq(ctx)
	if err != nil || latest <= before {
		t.Fatal(latest, err)
	}
	waitPushPosition(t, s, latest)
	if !gap.Load() || states.Load() < 2 {
		t.Fatal("expected rejection and a new checkpoint read")
	}
	rooms, err := restored.ListRooms(ctx)
	if err != nil || len(rooms) != 1 || rooms[0].Number != "101" {
		t.Fatal(rooms, err)
	}
	if seq, err := restored.ReplicaSeq(ctx); err != nil || seq != latest {
		t.Fatal(seq, err)
	}
}

func TestPushCursorRejectsUnsafeCheckpoint(t *testing.T) {
	var seq atomic.Int64
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != link.PathState {
			http.NotFound(w, r)
			return
		}
		if v := seq.Load(); v == -2 {
			json.NewEncoder(w).Encode(map[string]any{})
		} else {
			json.NewEncoder(w).Encode(link.State{LastSeq: v})
		}
	}))
	defer remote.Close()
	s := newPushTestEdge(t, remote.URL, remote.Client())
	ctx := t.Context()
	if _, err := s.Hotel.SaveRoomType(ctx, hotel.RoomType{Name: "Standard", Capacity: 2}); err != nil {
		t.Fatal(err)
	}
	local, err := s.Hotel.LastChangeSeq(ctx)
	if err != nil || local <= 0 {
		t.Fatal(local, err)
	}
	// Model the durable checkpoint set when old change rows are compacted.
	if err := s.Hotel.SetMeta(ctx, "compacted_through", strconv.FormatInt(local, 10)); err != nil {
		t.Fatal(err)
	}
	for _, value := range []int64{local + 1, 0, -1, -2} {
		seq.Store(value)
		blocked, err := s.refreshPushCursor(ctx)
		if !blocked || err == nil || s.pushedSeq != 0 || s.lastChange(ctx) != link.PollStuck {
			t.Fatalf("unsafe checkpoint %d: blocked %t, err %v, cursor %d", value, blocked, err, s.pushedSeq)
		}
	}
	// A corrected VPS copy at an intact position resumes without restart.
	seq.Store(local)
	if blocked, err := s.refreshPushCursor(ctx); blocked || err != nil || s.pushedSeq != local || s.lastChange(ctx) != strconv.FormatInt(local, 10) {
		t.Fatal(blocked, err, s.pushedSeq)
	}
	// An old backup marker must still stop even when local has caught up.
	if err := s.Hotel.SetMeta(ctx, MetaRestoredBackupSeq, strconv.FormatInt(local-1, 10)); err != nil {
		t.Fatal(err)
	}
	if blocked, err := s.refreshPushCursor(ctx); !blocked || err == nil || s.lastChange(ctx) != link.PollStuck {
		t.Fatal("restored backup guard was bypassed", blocked, err)
	}
}

// A line so slow that a full batch never arrives in time: the same batch used
// to be sent for ever. Smaller ones get through, nothing is skipped, and the
// batches grow again once the line is better (T241).
func TestPushGetsThroughASlowLine(t *testing.T) {
	was := pushRetry
	pushRetry = 10 * time.Millisecond
	defer func() { pushRetry = was }()
	replica := openPushTestHotel(t)
	var most, largest atomic.Int64
	most.Store(60)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == link.PathState {
			seq, _ := replica.ReplicaSeq(r.Context())
			json.NewEncoder(w).Encode(link.State{LastSeq: seq})
			return
		}
		var batch link.ChangeBatch
		json.NewDecoder(r.Body).Decode(&batch)
		if n := int64(len(batch.Changes)); n > most.Load() {
			panic(http.ErrAbortHandler) // the line gives up half way
		} else {
			largest.Store(max(largest.Load(), n))
		}
		seq, err := replica.ApplyChanges(r.Context(), batch.Changes)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		json.NewEncoder(w).Encode(link.State{LastSeq: seq})
	}))
	defer remote.Close()
	s := newPushTestEdge(t, remote.URL, remote.Client())
	write := func(n int) int64 {
		for range n {
			if _, err := s.Hotel.AddExpense(t.Context(), hotel.Expense{Date: s.Hotel.Today(), Category: "Diesel", AmountKobo: 100}, hotel.Actor{Name: "Ada"}); err != nil {
				t.Fatal(err)
			}
		}
		seq, err := s.Hotel.LastChangeSeq(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	last := write(700)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.pushLoop(ctx) }()
	defer func() { cancel(); <-done }()
	waitPushPosition(t, s, last)
	if largest.Load() > 60 {
		t.Error("a batch of", largest.Load())
	}
	most.Store(0) // the line is down while staff work
	last2 := write(700)
	most.Store(1000)
	waitPushPosition(t, s, last2)
	if largest.Load() < 100 {
		t.Error("batches stayed small:", largest.Load())
	}
	if seq, err := replica.ReplicaSeq(ctx); err != nil || seq != last+700 {
		t.Error(seq, last, err)
	}
}
