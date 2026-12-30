package guide

import "testing"

// A wrong "same hotel" is taken back whole: the record is what it was, the
// history says who and why, and until then its address leads on (T196).
func TestTakingBackADouble(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", sample())
	load(t, g, "hotels", "h.json", false)
	const basis = "Owner confirmed, 17 Dec 2026"
	// 1 and 2 may be one. 1 stays; a second pair ends at 1 through 2.
	if err := g.DecideDuplicate(ctx, "a", 1, true, 1); err != nil {
		t.Fatal(err)
	}
	if g.KeptFor(ctx, 2) != 0 {
		t.Error("a hotel that isn't public was given away")
	}
	if m, err := g.SetLifecycle(ctx, "a", []int64{1, 3}, "published", basis); err != nil || m.Changed != 2 {
		t.Fatal(m, err)
	}
	if g.KeptFor(ctx, 2) != 1 || g.KeptFor(ctx, 1) != 0 || g.KeptFor(ctx, 3) != 0 || g.KeptFor(ctx, 99) != 0 {
		t.Error("only the one put away leads on")
	}
	g.DB.Exec(`INSERT INTO duplicates(id,a,b,reason,created_at) VALUES(50,2,3,'test','x')`)
	if err := g.DecideDuplicate(ctx, "a", 50, true, 2); err != nil {
		t.Fatal(err)
	}
	if g.KeptFor(ctx, 3) != 1 {
		t.Error("3 is 2, and 2 is 1")
	}
	if l, err := g.SettledDoubles(ctx, 0); err != nil || len(l) != 2 {
		t.Fatal(l, err)
	}
	if g.UndoDuplicate(ctx, "boss", 50, " ") == nil || g.UndoDuplicate(ctx, "boss", 99, "no such pair") == nil {
		t.Error("undone without a reason, or without a decision")
	}
	if err := g.UndoDuplicate(ctx, "boss", 50, "Called both: two owners"); err != nil {
		t.Fatal(err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=3 AND lifecycle='published' AND publish_basis=?`, basis) != 1 || g.KeptFor(ctx, 3) != 0 {
		t.Error("it should be public again, as it was")
	}
	if count(t, g, `SELECT count(*) FROM audit WHERE action='duplicate_undone' AND hotel_id=3 AND who='boss' AND details LIKE '%two owners%'`) != 1 {
		t.Error("the history should say who and why")
	}
	if g.UndoDuplicate(ctx, "boss", 50, "Again, by another tab") == nil {
		t.Error("undone twice")
	}
	if err := g.UndoDuplicate(ctx, "boss", 1, "They stand on two streets"); err != nil {
		t.Fatal(err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=2 AND lifecycle='draft'`) != 1 {
		t.Error("one that was never public comes back as a draft")
	}
	// In circles, by hand: it must end.
	g.DB.Exec(`UPDATE duplicates SET status='same',kept=CASE id WHEN 1 THEN 1 ELSE 2 END`)
	g.DB.Exec(`UPDATE hotels SET lifecycle='archived' WHERE id IN (1,2,3)`)
	if g.KeptFor(ctx, 3) != 0 {
		t.Error("nothing public to lead to")
	}
}
