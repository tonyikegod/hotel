package hotel

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestCompactionReplayAndRestore(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	src := newTestHotel(t, c)
	dst := newTestHotel(t, c)
	seed(t, src, "101")
	list, _ := src.ListRooms(ctx)
	id := list[0].ID
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	check(src.SetDND(ctx, id, true))
	old, err := src.ChangesAfter(ctx, 0, 500)
	check(err)
	ack, err := dst.ApplyChanges(ctx, old)
	check(err)
	check(src.SetDND(ctx, id, false)) // never sent
	c.advance(14 * 24 * time.Hour)
	if n, e := src.CompactChanges(ctx, ack); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	c.advance(time.Second)
	if n, e := src.CompactChanges(ctx, ack); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	if ok, e := src.CanResume(ctx, 0); e != nil || ok {
		t.Fatal("lost history undetected")
	}
	if ok, e := src.CanResume(ctx, ack); e != nil || !ok {
		t.Fatal("cannot resume")
	}
	pending, err := src.ChangesAfter(ctx, ack, 500)
	check(err)
	if len(pending) != 1 || pending[0].Seq <= ack {
		t.Fatal("lost pending change")
	}
	last, e := dst.ApplyChanges(ctx, pending)
	check(e)
	if _, e := dst.ApplyChanges(ctx, pending); e != nil {
		t.Fatal(e)
	}
	snapshot, seq, e := dst.Snapshot(ctx)
	check(e)
	restored := newTestHotel(t, c)
	check(restored.Restore(ctx, snapshot, seq))
	want, _, e := src.Snapshot(ctx)
	check(e)
	got, _, e := restored.Snapshot(ctx)
	check(e)
	if last != seq || !reflect.DeepEqual(want, got) {
		t.Fatal("restored data differs")
	}
	check(restored.SetDND(ctx, id, true))
	next, e := restored.ChangesAfter(ctx, seq, 50)
	check(e)
	if len(next) != 1 || next[0].Seq != seq+1 {
		t.Fatal("restore sequence")
	}
}
