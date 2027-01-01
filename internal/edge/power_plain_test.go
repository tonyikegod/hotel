package edge

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"hms/internal/hotel"
	"hms/internal/tuya"
)

const fakeKey = "0123456789abcdef"

// site is a hotel with a room and a pretend switch for each, on 127.0.2.x.
type site struct {
	h     *hotel.Hotel
	db    string
	p     *power
	plugs []*tuya.FakeDevice
	devs  []hotel.PowerDevice
	rooms []hotel.Room
}

func newSite(t testing.TB, n int) *site {
	t.Helper()
	ctx := context.Background()
	db := filepath.Join(t.TempDir(), "power.db")
	h, err := hotel.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	s := &site{h: h, db: db}
	port := 0
	for i := range n {
		addr := fmt.Sprintf("127.0.%d.%d", 2+i/250, 1+i%250)
		f, err := tuya.StartFakeOn(net.JoinHostPort(addr, fmt.Sprint(port)), fmt.Sprint("room-", i), fakeKey, "3.5")
		if err != nil {
			t.Skipf("no such address on this computer: %v", err) // only Linux has all of 127.x
		}
		t.Cleanup(f.Close)
		port = f.Port
		s.plugs = append(s.plugs, f)
	}
	s.p = newPower(&Server{Hotel: h, log: slog.New(slog.DiscardHandler), cfg: Config{TuyaPort: port}}, time.Hour, time.Hour)
	rt, err := h.SaveRoomType(ctx, hotel.RoomType{Name: "Standard", RateKobo: 1_000_000})
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		r, err := h.SaveRoom(ctx, hotel.Room{Number: fmt.Sprint(101 + i), RoomTypeID: rt.ID, Active: true})
		if err != nil {
			t.Fatal(err)
		}
		d, err := h.SavePowerDevice(ctx, hotel.PowerDevice{Name: "AC " + r.Number, DeviceID: fmt.Sprint("room-", i), LocalKey: fakeKey,
			IP: fmt.Sprintf("127.0.%d.%d", 2+i/250, 1+i%250), RoomID: &r.ID, Auto: true, Kind: "ac"})
		if err != nil {
			t.Fatal(err)
		}
		s.rooms, s.devs = append(s.rooms, r), append(s.devs, d)
	}
	return s
}

// becomes waits for a switch to be on or off: some things happen in the
// background.
func (s *site) becomes(i int, on bool) bool {
	for range 100 {
		if s.plugs[i].On("1") == on {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func (s *site) checkIn(t testing.TB, i int) hotel.Booking {
	t.Helper()
	today := s.h.Today()
	out, _ := time.Parse("2006-01-02", today)
	b, err := s.h.CreateDeskBooking(context.Background(), hotel.DeskBooking{RoomID: s.rooms[i].ID, CheckIn: today,
		CheckOut: out.AddDate(0, 0, 1).Format("2006-01-02"), CheckInNow: true, Guest: hotel.Guest{Name: "Guest", Phone: "08031234567"}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A switch that hangs takes four seconds to give up on. It used to hold up
// every other room meanwhile.
func TestOneDeadSwitchHoldsUpNobodyElse(t *testing.T) {
	s := newSite(t, 3)
	s.plugs[0].Deaf(true)
	going := make(chan struct{})
	go func() { s.p.Check(context.Background(), s.devs[0].ID); close(going) }()
	time.Sleep(200 * time.Millisecond)
	s.checkIn(t, 1)
	began := time.Now()
	s.p.roomEvent(s.rooms[1].ID, "check_in")
	if took := time.Since(began); took > 2*time.Second || !s.plugs[1].On("1") {
		t.Errorf("a guest's power came on: %v, after %v", s.plugs[1].On("1"), took)
	}
	select {
	case <-going:
		t.Error("the dead one had given up already: this proves nothing")
	default:
	}
	<-going
}

// Once known to be silent it is asked less often, and again at once when it
// is heard on the network.
func TestASilentSwitchIsAskedLessOften(t *testing.T) {
	ctx := context.Background()
	s := newSite(t, 1)
	s.plugs[0].Close()
	for range hotel.UnreachableAfter + 1 {
		s.p.healthSweep(ctx)
	}
	if !s.p.turns.resting(s.devs[0].ID) {
		t.Fatal("still asked every time")
	}
	back, err := tuya.StartFakeOn(fmt.Sprintf("127.0.2.1:%d", s.plugs[0].Port), "room-0", fakeKey, "3.5")
	if err != nil {
		t.Fatal(err)
	}
	defer back.Close()
	s.p.healthSweep(ctx)
	if d, _ := s.h.PowerDeviceWithKey(ctx, s.devs[0].ID); d.Health != "unreachable" {
		t.Error("it was asked while it should rest")
	}
	s.p.hear(ctx, tuya.Announcement{ID: "room-0", IP: "127.0.2.1", Version: "3.5"})
	s.p.healthSweep(ctx)
	if d, _ := s.h.PowerDeviceWithKey(ctx, s.devs[0].ID); d.Health == "unreachable" || d.State != "off" {
		t.Errorf("heard again: %+v", d)
	}
}

// What must stay on gets no command at all, from any way in.
func TestMustStayOnGetsNoOffCommand(t *testing.T) {
	ctx := context.Background()
	s := newSite(t, 1)
	d := s.devs[0]
	d.MustStayOn = true
	if _, err := s.h.SavePowerDevice(ctx, d); err != nil {
		t.Fatal(err)
	}
	s.plugs[0].Flip("1", true)
	by := hotel.Actor{Name: "Ada"}
	if err := s.p.Switch(ctx, d.ID, false, by, "x", 0); err != hotel.ErrMustStayOn {
		t.Errorf("by hand: %v", err)
	}
	res, err := s.p.RoomOff(ctx, s.rooms[0].ID, by, "x", 0)
	if err != nil || len(res) != 1 || !res[0].Kept || res[0].OK {
		t.Errorf("the whole room: %+v %v", res, err)
	}
	if res, err = s.p.Bulk(ctx, []int64{d.ID}, false, by, "x", 0); err != nil || !res[0].Kept {
		t.Errorf("several: %+v %v", res, err)
	}
	s.p.sweep(ctx)
	s.p.healthSweep(ctx)
	if n := s.plugs[0].Commands(); n != 0 || !s.plugs[0].On("1") {
		t.Errorf("%d commands were sent", n)
	}
}

// Several at once: each says for itself whether it confirmed.
func TestSeveralSayWhichConfirmed(t *testing.T) {
	s := newSite(t, 8)
	s.plugs[2].Close()
	s.plugs[5].Close()
	var ids []int64
	for _, d := range s.devs {
		ids = append(ids, d.ID)
	}
	res, err := s.p.Bulk(context.Background(), ids, true, hotel.Actor{Name: "Ada"}, "test", time.Hour)
	if err != nil || len(res) != 8 {
		t.Fatalf("%+v %v", res, err)
	}
	for i, r := range res {
		if dead := i == 2 || i == 5; r.OK == dead || s.plugs[i].On("1") == dead || (r.Error == "") == dead {
			t.Errorf("%d: %+v, really on: %v", i, r, s.plugs[i].On("1"))
		}
	}
}

// A permission taken away, or a person suspended, while their request waits
// its turn: nothing more is switched.
func TestPermissionTakenAwayWhileWaiting(t *testing.T) {
	ctx := context.Background()
	s := newSite(t, 2)
	if _, err := s.h.CreateStaff(ctx, "boss", "a-long-password", "admin"); err != nil {
		t.Fatal(err)
	}
	for i, take := range []func(id int64) error{
		func(id int64) error {
			_, err := s.h.SetStaffPerms(ctx, id, []hotel.Perm{hotel.PermPowerView})
			return err
		},
		func(id int64) error {
			st, err := s.h.GetStaff(ctx, id)
			st.Active = false
			if err == nil {
				err = s.h.UpdateStaff(ctx, st, "")
			}
			return err
		},
	} {
		id, err := s.h.CreateStaff(ctx, fmt.Sprint("person", i), "a-long-password", "frontdesk")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.h.SetStaffPerms(ctx, id, []hotel.Perm{hotel.PermPowerView, hotel.PermPowerOverride}); err != nil {
			t.Fatal(err)
		}
		// Somebody else is talking to the switch.
		end := s.p.turns.take(s.devs[i].ID)
		got := make(chan error, 1)
		go func() { got <- s.p.Switch(ctx, s.devs[i].ID, true, hotel.Actor{ID: id, Name: "person"}, "test", 0) }()
		time.Sleep(50 * time.Millisecond)
		if err := take(id); err != nil {
			t.Fatal(err)
		}
		end()
		if err := <-got; err == nil || s.plugs[i].On("1") || s.plugs[i].Commands() != 0 {
			t.Errorf("%d: %v, switched: %v", i, err, s.plugs[i].On("1"))
		}
	}
}

// One guest leaves and the next comes in before the power was to go off: the
// old check-out must not cut them off.
func TestAnOldCheckOutNeverCutsTheNextGuest(t *testing.T) {
	ctx := context.Background()
	s := newSite(t, 1)
	s.p.offDelay = 300 * time.Millisecond
	b := s.checkIn(t, 0)
	s.p.roomEvent(s.rooms[0].ID, "check_in")
	if _, err := s.h.CheckOut(ctx, b.Ref, true); err != nil {
		t.Fatal(err)
	}
	s.p.roomEvent(s.rooms[0].ID, "check_out")
	if _, err := s.h.SetHousekeeping(ctx, s.rooms[0].ID, "clean", ""); err != nil {
		t.Fatal(err)
	}
	s.checkIn(t, 0)
	s.p.roomEvent(s.rooms[0].ID, "check_in")
	s.p.roomEvent(s.rooms[0].ID, "check_out") // arrives late, or twice
	time.Sleep(800 * time.Millisecond)
	s.p.healthSweep(ctx)
	if !s.plugs[0].On("1") {
		t.Error("the new guest sits in the dark")
	}
}

// Cleaning: one at a time in a room, longer when asked, over when told, and
// it never cuts a guest who has come in.
func TestCleaningPowerMoreAndDone(t *testing.T) {
	ctx := context.Background()
	s := newSite(t, 1)
	by, room := hotel.Actor{Name: "Bisi"}, s.rooms[0].ID
	first, err := s.p.Clean(ctx, room, by)
	if err != nil || !s.becomes(0, true) {
		t.Fatalf("%+v %v", first, err)
	}
	s.p.Clean(ctx, room, hotel.Actor{Name: "Tola"})
	if list, _ := s.h.RunningAllowances(ctx); len(list) != 1 {
		t.Errorf("%d running in one room", len(list))
	}
	if more, err := s.p.MoreCleaning(ctx, room, by); err != nil || more.EndsAt < first.EndsAt {
		t.Errorf("longer: %+v %v", more, err)
	}
	if err := s.p.CleaningDone(ctx, room, by); err != nil || !s.becomes(0, false) {
		t.Errorf("done, and still on: %v", err)
	}
	if err := s.p.CleaningDone(ctx, room, by); err == nil {
		t.Error("finished twice")
	}
	if _, err := s.p.Clean(ctx, room, by); err != nil {
		t.Fatal(err)
	}
	s.checkIn(t, 0)
	s.p.roomEvent(room, "check_in")
	s.p.CleaningDone(ctx, room, by)
	time.Sleep(300 * time.Millisecond)
	if !s.plugs[0].On("1") {
		t.Error("the end of cleaning cut the guest's power")
	}
}

// Two rounds, a person and a check-in at the same time: each switch still has
// one conversation at a time and ends up right.
func TestEverythingAtOnceEndsRight(t *testing.T) {
	ctx := context.Background()
	s := newSite(t, 12)
	for i := range 6 {
		s.checkIn(t, i)
	}
	var wg sync.WaitGroup
	do := func(f func()) { wg.Add(1); go func() { defer wg.Done(); f() }() }
	for range 2 {
		do(func() { s.p.healthSweep(ctx) })
		do(func() { s.p.sweep(ctx) })
	}
	for i := range 6 {
		do(func() { s.p.roomEvent(s.rooms[i].ID, "check_in") })
	}
	wg.Wait()
	s.p.healthSweep(ctx)
	for i, f := range s.plugs {
		if f.On("1") != (i < 6) {
			t.Errorf("room %s is on: %v", s.rooms[i].Number, f.On("1"))
		}
	}
}
