package hotel

import (
	"reflect"
	"testing"
	"time"
)

func TestReplicaRejectsMissingPredecessor(t *testing.T) {
	c := &clock{time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)}
	ctx := t.Context()
	src := newTestHotel(t, c)
	seed(t, src, "101", "102", "103")
	batch, err := src.ChangesAfter(ctx, 0, 500)
	if err != nil || len(batch) < 4 {
		t.Fatal(err, len(batch))
	}
	for name, broken := range map[string][]Change{
		"gap":       {batch[0], batch[2]},
		"reordered": {batch[0], batch[2], batch[1]},
		"zero":      {{Seq: 0}},
	} {
		t.Run(name, func(t *testing.T) {
			dst := newTestHotel(t, c)
			initial, _, err := dst.Snapshot(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := dst.ApplyChanges(ctx, broken); err == nil {
				t.Error("acknowledged a broken prefix")
			}
			if got, err := dst.ReplicaSeq(ctx); err != nil || got != 0 {
				t.Fatal("advanced past hole", got, err)
			}
			before, _, err := dst.Snapshot(ctx)
			if err != nil || !reflect.DeepEqual(before, initial) {
				t.Fatal("partial batch persisted", len(before), err)
			}
			if _, err := dst.ApplyChanges(ctx, batch[:2]); err != nil {
				t.Fatal(err)
			}
			last, err := dst.ApplyChanges(ctx, batch[1:])
			if err != nil || last != batch[len(batch)-1].Seq {
				t.Fatal(err)
			}
			if got, err := dst.ApplyChanges(ctx, batch); err != nil || got != last {
				t.Fatal("retry", got, err)
			}
			snapshot, revision, err := dst.Snapshot(ctx)
			if err != nil || revision != last {
				t.Fatal(err, revision)
			}
			restore := newTestHotel(t, c)
			if err := restore.Restore(ctx, snapshot, revision); err != nil {
				t.Fatal(err)
			}
			want, _, err := src.Snapshot(ctx)
			if err != nil {
				t.Fatal(err)
			}
			got, _, err := restore.Snapshot(ctx)
			if err != nil || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(snapshot, want) {
				t.Fatal("snapshot differs", err)
			}
			if seq, err := restore.LastChangeSeq(ctx); err != nil || seq != revision {
				t.Fatal(seq, err)
			}
		})
	}
}
