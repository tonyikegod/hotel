package backup

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
)

func init() { auth.Iterations = 1000 }

// newHotelDB creates a hotel database with rooms, staff (a password hash, a
// secret that must survive the backup), a booking with a deposit, and meta.
// The database is left open, as it is on a running server.
func newHotelDB(t *testing.T, path string) *hotel.Hotel {
	t.Helper()
	ctx := context.Background()
	h, err := hotel.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	rt, err := h.SaveRoomType(ctx, hotel.RoomType{Name: "Standard", RateKobo: 25_000_00, SellOnline: true})
	if err != nil {
		t.Fatal(err)
	}
	room, err := h.SaveRoom(ctx, hotel.Room{Number: "101", RoomTypeID: rt.ID, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.CreateStaff(ctx, "ada", "s3cret-pass", "frontdesk"); err != nil {
		t.Fatal(err)
	}
	in := time.Now().In(h.Location).AddDate(0, 0, 3)
	if _, err := h.CreateDeskBooking(ctx, hotel.DeskBooking{RoomID: room.ID, CheckIn: in.Format(DayLayout),
		CheckOut: in.AddDate(0, 0, 2).Format(DayLayout), Guest: hotel.Guest{Name: "Ada Obi", Phone: "+2348000000000"},
		DepositKobo: 10_000_00, DepositMethod: "cash"}); err != nil {
		t.Fatal(err)
	}
	if err := h.SetMeta(ctx, "link_token", "tok-123"); err != nil {
		t.Fatal(err)
	}
	return h
}

// dump reads every row of every table, so two databases can be compared.
func dump(t *testing.T, path string) map[string][]string {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		tables = append(tables, n)
	}
	rows.Close()
	out := map[string][]string{}
	for _, tbl := range tables {
		r, err := db.Query(`SELECT * FROM "` + tbl + `"`)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := r.Columns()
		for r.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := r.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			var b strings.Builder
			for i, v := range vals {
				if bs, ok := v.([]byte); ok {
					v = string(bs)
				}
				fmt.Fprintf(&b, "%s=%v|", cols[i], v)
			}
			out[tbl] = append(out[tbl], b.String())
		}
		r.Close()
		slices.Sort(out[tbl])
	}
	return out
}

func TestBackupRestoresIdenticalData(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	src := filepath.Join(dir, "data", "hotel.db")
	os.MkdirAll(filepath.Dir(src), 0o750)
	h := newHotelDB(t, src) // stays open, like on a running hotel PC

	root := filepath.Join(dir, "backups")
	res, err := Write(ctx, root, "2026-12-12", []Source{{Path: src, Name: "hotel.db"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Files != 1 || res.Bytes == 0 || res.Dir != filepath.Join(root, "2026-12-12") {
		t.Fatalf("result %+v", res)
	}
	copyPath := filepath.Join(res.Dir, "hotel.db")
	// A single self-contained file: no -wal/-shm next to it.
	entries, _ := os.ReadDir(res.Dir)
	if len(entries) != 1 {
		t.Fatalf("backup folder holds %d entries, want only hotel.db", len(entries))
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(copyPath); fi.Mode().Perm() != 0o600 {
			t.Fatalf("backup file mode %v, want 0600", fi.Mode().Perm())
		}
		if fi, _ := os.Stat(root); fi.Mode().Perm() != 0o700 {
			t.Fatalf("backup folder mode %v, want 0700", fi.Mode().Perm())
		}
	}

	// Writes after the backup must not appear in it.
	if err := h.SetMeta(ctx, "after_backup", "yes"); err != nil {
		t.Fatal(err)
	}
	want := dump(t, copyPath)

	target := filepath.Join(dir, "restored")
	got, err := Restore(ctx, copyPath, target)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != "hotel" || !reflect.DeepEqual(got.Files, []string{"hotel.db"}) {
		t.Fatalf("restored %+v", got)
	}
	restored := filepath.Join(target, "hotel.db")
	if !reflect.DeepEqual(dump(t, restored), want) {
		t.Fatal("restored database differs from the backup")
	}
	if len(want["bookings"]) != 1 || len(want["staff"]) != 1 || len(want["folio_lines"]) == 0 {
		t.Fatalf("backup is missing data: %d bookings, %d staff, %d bill lines",
			len(want["bookings"]), len(want["staff"]), len(want["folio_lines"]))
	}
	for _, row := range want["meta"] {
		if strings.Contains(row, "after_backup") {
			t.Fatal("a write made after the backup is in it")
		}
	}

	// The restored file opens as a working hotel with the same bookings.
	h2, err := hotel.Open(restored)
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	if v, _ := h2.Meta(ctx, "link_token"); v != "tok-123" {
		t.Fatalf("meta link_token = %q", v)
	}
	seq1, _ := h.LastChangeSeq(ctx)
	seq2, _ := h2.LastChangeSeq(ctx)
	if seq1 != seq2 || seq1 == 0 {
		t.Fatalf("change log position %d, want %d", seq2, seq1)
	}
}

func TestRestoreRefusesFolderWithData(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	src := filepath.Join(dir, "hotel.db")
	newHotelDB(t, src)
	res, err := Write(ctx, filepath.Join(dir, "b"), "2026-12-12", []Source{{Path: src, Name: "hotel.db"}})
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "live")
	os.MkdirAll(target, 0o750)
	os.WriteFile(filepath.Join(target, "hotel.db"), []byte("live data"), 0o600)

	if _, err := Restore(ctx, filepath.Join(res.Dir, "hotel.db"), target); err == nil || !strings.Contains(err.Error(), "already has data") {
		t.Fatalf("restore into a folder with data: err = %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(target, "hotel.db")); string(b) != "live data" {
		t.Fatal("live data was touched")
	}
	// An empty existing folder is fine; the backup folder itself is accepted too.
	empty := filepath.Join(dir, "empty")
	os.MkdirAll(empty, 0o750)
	if _, err := Restore(ctx, res.Dir, empty); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreRejectsNonHMSFile(t *testing.T) {
	dir := t.TempDir()
	junk := filepath.Join(dir, "x.db")
	os.WriteFile(junk, []byte("not a database at all, just some text"), 0o600)
	if _, err := Restore(context.Background(), junk, filepath.Join(dir, "out")); err == nil {
		t.Fatal("restored a file that is not a database")
	}
	if _, err := os.Stat(filepath.Join(dir, "out", "hotel.db")); err == nil {
		t.Fatal("wrote hotel.db from a bad backup")
	}
}

func TestCloudBackupAndRestore(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	data := filepath.Join(dir, "data-cloud")
	os.MkdirAll(filepath.Join(data, "tenants"), 0o750)
	newHotelDB(t, filepath.Join(data, "control.db")) // any HMS database will do for control
	// Hotel 1 is open; hotel 2 is closed (not used since the VPS started).
	newHotelDB(t, filepath.Join(data, "tenants", "1.db"))
	h2 := newHotelDB(t, filepath.Join(data, "tenants", "2.db"))
	h2.Close()

	srcs, err := CloudSources(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(srcs) != 3 {
		t.Fatalf("sources %+v", srcs)
	}
	res, err := Write(ctx, filepath.Join(dir, "backups"), "2026-12-12", srcs)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "new-vps")
	got, err := Restore(ctx, res.Dir, target)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != "cloud" || len(got.Files) != 3 {
		t.Fatalf("restored %+v", got)
	}
	for _, f := range []string{"control.db", "tenants/1.db", "tenants/2.db"} {
		a, b := dump(t, filepath.Join(res.Dir, f)), dump(t, filepath.Join(target, f))
		if !reflect.DeepEqual(a, b) || len(a["bookings"]) != 1 {
			t.Fatalf("%s differs after restore", f)
		}
	}
}

func TestPartialFailureKeepsOthersAndSkipsPrune(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	good := filepath.Join(dir, "good.db")
	newHotelDB(t, good)
	root := filepath.Join(dir, "b")
	res, err := Write(ctx, root, "2026-12-12", []Source{{Path: good, Name: "tenants/1.db"}, {Path: filepath.Join(dir, "gone.db"), Name: "tenants/2.db"}})
	if err == nil {
		t.Fatal("expected an error for the missing database")
	}
	if _, err := os.Stat(filepath.Join(res.Dir, "tenants", "1.db")); err != nil {
		t.Fatal("the good database was not kept")
	}
	if b, _ := os.ReadFile(filepath.Join(res.Dir, "ERRORS.txt")); !strings.Contains(string(b), "tenants/2.db") {
		t.Fatalf("ERRORS.txt = %q", b)
	}
	// The source that does not exist must not have been created.
	if _, err := os.Stat(filepath.Join(dir, "gone.db")); err == nil {
		t.Fatal("backup created an empty source database")
	}
}

func TestWriteReplacesSameDayAndCleansTemp(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	src := filepath.Join(dir, "hotel.db")
	h := newHotelDB(t, src)
	root := filepath.Join(dir, "b")
	os.MkdirAll(filepath.Join(root, ".tmp-2026-12-11-123"), 0o700) // left by a power cut
	if _, err := Write(ctx, root, "2026-12-12", []Source{{Path: src, Name: "hotel.db"}}); err != nil {
		t.Fatal(err)
	}
	h.SetMeta(ctx, "second", "run")
	res, err := Write(ctx, root, "2026-12-12", []Source{{Path: src, Name: "hotel.db"}})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range dump(t, filepath.Join(res.Dir, "hotel.db"))["meta"] {
		found = found || strings.Contains(row, "second")
	}
	if !found {
		t.Fatal("same-day backup was not replaced by the newer one")
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 || entries[0].Name() != "2026-12-12" {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("backup root holds %v", names)
	}
}

// days returns n consecutive dates ending at last, newest first.
func days(last string, n int) []string {
	t, _ := time.Parse(DayLayout, last)
	out := make([]string, n)
	for i := range out {
		out[i] = t.AddDate(0, 0, -i).Format(DayLayout)
	}
	return out
}

func TestKeepSevenDailyFourWeekly(t *testing.T) {
	// 60 nightly backups ending Saturday 2026-12-12.
	all := days("2026-12-12", 60)
	keep := Keep(all, 7, 4)
	var kept []string
	for _, d := range all {
		if keep[d] {
			kept = append(kept, d)
		}
	}
	want := []string{
		// the last 7 nights
		"2026-12-12", "2026-12-11", "2026-12-10", "2026-12-09", "2026-12-08", "2026-12-07", "2026-12-06",
		// then the newest backup of each of the 4 weeks before
		"2026-12-05", // week of Mon 30 Nov (its Sunday, 6 Dec, is already a daily)
		"2026-11-29", // week of Mon 23 Nov
		"2026-11-22", // week of Mon 16 Nov
		"2026-11-15", // week of Mon 9 Nov
	}
	if !reflect.DeepEqual(kept, want) {
		t.Fatalf("kept %v\nwant %v", kept, want)
	}
}

func TestKeepWithGaps(t *testing.T) {
	// The PC was often off: only a few backups exist.
	all := []string{"2026-12-12", "2026-12-01", "2026-11-20", "2026-11-19", "2026-10-01"}
	if keep := Keep(all, 7, 4); len(keep) != 5 {
		t.Fatalf("with fewer than 7 backups everything is kept, got %v", keep)
	}
	all = days("2026-12-12", 7)
	all = append(all, "2026-11-30", "2026-11-29", "2026-11-28", "2026-10-31", "2026-09-30", "2026-08-31", "2026-07-31")
	keep := Keep(all, 7, 4)
	for _, d := range []string{"2026-11-30", "2026-11-29", "2026-10-31", "2026-09-30"} {
		if !keep[d] {
			t.Errorf("%s should be kept as a weekly copy", d)
		}
	}
	for _, d := range []string{"2026-11-28", "2026-08-31", "2026-07-31"} {
		if keep[d] {
			t.Errorf("%s should be deleted", d)
		}
	}
}

func TestPruneDeletesOnlyOldDatedFolders(t *testing.T) {
	root := t.TempDir()
	for _, d := range days("2026-12-12", 40) {
		os.MkdirAll(filepath.Join(root, d), 0o700)
		os.WriteFile(filepath.Join(root, d, "hotel.db"), []byte("x"), 0o600)
	}
	// Things that are not backups must never be deleted.
	os.MkdirAll(filepath.Join(root, "my-notes"), 0o700)
	os.WriteFile(filepath.Join(root, "README.txt"), []byte("x"), 0o600)
	os.MkdirAll(filepath.Join(root, "2026-13-45"), 0o700)

	removed, err := Prune(root, 7, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 40-11 {
		t.Fatalf("removed %d folders, want %d", len(removed), 40-11)
	}
	left, _ := Days(root)
	if len(left) != 11 || left[0] != "2026-12-12" {
		t.Fatalf("left %v", left)
	}
	for _, keep := range []string{"my-notes", "README.txt", "2026-13-45"} {
		if _, err := os.Stat(filepath.Join(root, keep)); err != nil {
			t.Fatalf("%s was deleted", keep)
		}
	}
	// Running again changes nothing.
	if removed, _ := Prune(root, 7, 4); len(removed) != 0 {
		t.Fatalf("second prune removed %v", removed)
	}
}

func TestNextRunCatchesUpMissedNight(t *testing.T) {
	lagos, _ := time.LoadLocation("Africa/Lagos")
	j := &Job{At: 3 * time.Hour, Loc: lagos, CatchUp: 2 * time.Minute}
	at := func(s string) time.Time { t, _ := time.ParseInLocation("2006-01-02 15:04", s, lagos); return t }

	// Before 03:00: wait for tonight's slot.
	if got := j.Next(at("2026-12-12 01:00"), "2026-12-11"); !got.Equal(at("2026-12-12 03:00")) {
		t.Fatalf("got %v", got)
	}
	// After 03:00 and today's backup exists: tomorrow at 03:00.
	if got := j.Next(at("2026-12-12 09:00"), "2026-12-12"); !got.Equal(at("2026-12-13 03:00")) {
		t.Fatalf("got %v", got)
	}
	// PC was off at 03:00 and switched on at 08:00: back up in 2 minutes.
	if got := j.Next(at("2026-12-12 08:00"), "2026-12-10"); !got.Equal(at("2026-12-12 08:02")) {
		t.Fatalf("got %v", got)
	}
	// No backups at all yet, started in the afternoon: catch up too.
	if got := j.Next(at("2026-12-12 15:00"), ""); !got.Equal(at("2026-12-12 15:02")) {
		t.Fatalf("got %v", got)
	}
}

func TestJobNightlyPrunesAndInto(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	src := filepath.Join(dir, "hotel.db")
	newHotelDB(t, src)
	root := filepath.Join(dir, "backups")
	for _, d := range days("2026-12-11", 30) {
		os.MkdirAll(filepath.Join(root, d), 0o700)
	}
	now := time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC) // 03:00 in Lagos
	j := &Job{Dir: root, Now: func() time.Time { return now },
		Sources: func() ([]Source, error) { return []Source{{Path: src, Name: "hotel.db"}}, nil }}
	res, err := j.Nightly(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(res.Dir) != "2026-12-12" {
		t.Fatalf("dir %s", res.Dir)
	}
	if left, _ := Days(root); len(left) != 11 {
		t.Fatalf("after nightly, %d backups left, want 11", len(left))
	}
	st := j.Status()
	if st.LastDir != res.Dir || st.LastError != "" || st.LastOK.IsZero() {
		t.Fatalf("status %+v", st)
	}

	// "Back up now" to a USB folder never deletes anything there.
	usb := filepath.Join(dir, "usb")
	for _, d := range days("2026-12-11", 20) {
		os.MkdirAll(filepath.Join(usb, d), 0o700)
	}
	if _, err := j.Into(ctx, usb); err != nil {
		t.Fatal(err)
	}
	if left, _ := Days(usb); len(left) != 21 {
		t.Fatalf("USB folder has %d backups, want 21", len(left))
	}
}
