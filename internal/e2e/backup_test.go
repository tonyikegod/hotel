package e2e

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"hms/internal/backup"
	"hms/internal/cloud"
	"hms/internal/edge"
)

// startEdgeBackups starts a hotel server whose nightly backups go to
// backupDir. code may be "" for a machine that is already paired.
func startEdgeBackups(t *testing.T, dataDir, backupDir, cloudURL, code string) *hotelServer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s, err := edge.New(ctx, edge.Config{
		DataDir: dataDir, CloudURL: cloudURL, PairCode: code, AdminPassword: "admin-password",
		PollWait: pollWait, Client: &http.Client{Timeout: 5 * time.Second}, BackupDir: backupDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.Start(ctx)
	hs := &hotelServer{srv: s, http: httptest.NewServer(s), cancel: cancel}
	t.Cleanup(hs.stop)
	return hs
}

func login(t *testing.T, base, user, pw string) *client {
	c := &client{t: t, base: base}
	c.token = c.must("POST", "/api/v1/auth/login", map[string]string{"username": user, "password": pw})["token"].(string)
	return c
}

func lagosToday() string {
	loc, _ := time.LoadLocation("Africa/Lagos")
	return time.Now().In(loc).Format("2006-01-02")
}

func TestHotelPCBackUpNow(t *testing.T) {
	dir := t.TempDir()
	backups := filepath.Join(dir, "backups")
	pc := startEdgeBackups(t, filepath.Join(dir, "data"), backups, "", "")
	admin := login(t, pc.http.URL, "admin", "admin-password")
	admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000})

	st := admin.must("GET", "/api/v1/backup", nil)
	if st["available"] != true {
		t.Fatalf("backup status: %v", st)
	}

	// Into the nightly folder.
	res := admin.must("POST", "/api/v1/backup", map[string]any{})
	want := filepath.Join(backups, lagosToday())
	if res["dir"] != want {
		t.Fatalf("backed up into %v, want %s", res["dir"], want)
	}
	if err := backup.Check(context.Background(), filepath.Join(want, "hotel.db")); err != nil {
		t.Fatal(err)
	}

	// Into a USB drive: a subfolder is made so backups do not mix with other files.
	usb := filepath.Join(dir, "usb")
	os.MkdirAll(usb, 0o755)
	res = admin.must("POST", "/api/v1/backup", map[string]any{"folder": usb})
	copyPath := filepath.Join(usb, edge.BackupSubfolder, lagosToday(), "hotel.db")
	if res["dir"] != filepath.Dir(copyPath) {
		t.Fatalf("USB backup went to %v", res["dir"])
	}
	fi, err := os.Stat(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("backup file mode %v, want 0600", fi.Mode().Perm())
	}

	// Mistyped folders are refused, not created.
	for _, bad := range []string{"usb", filepath.Join(dir, "not-plugged-in")} {
		if status, out := admin.call("POST", "/api/v1/backup", map[string]any{"folder": bad}); status != http.StatusBadRequest {
			t.Fatalf("folder %q: %d %v", bad, status, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "not-plugged-in")); err == nil {
		t.Fatal("a missing folder was created")
	}

	// Admin only, and logged.
	if _, err := pc.srv.Hotel.CreateStaff(context.Background(), "desk", "desk-password", "frontdesk"); err != nil {
		t.Fatal(err)
	}
	desk := login(t, pc.http.URL, "desk", "desk-password")
	for _, m := range []string{"GET", "POST"} {
		if status, _ := desk.call(m, "/api/v1/backup", map[string]any{}); status != http.StatusForbidden {
			t.Fatalf("front desk %s /backup: %d", m, status)
		}
	}
	if audit := admin.must("GET", "/api/v1/audit", nil)["raw"].(string); strings.Count(audit, "backup_made") != 2 {
		t.Fatalf("audit log: %s", audit)
	}
}

func TestCloudOnlyHotelHasNoBackupButton(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "citylodge", "cloud")
	staff := login(t, ts.URL+"/h/citylodge/staff", "admin", "owner-password")
	if st := staff.must("GET", "/api/v1/backup", nil); st["available"] != false {
		t.Fatalf("cloud-only backup status: %v", st)
	}
	if status, _ := staff.call("POST", "/api/v1/backup", map[string]any{}); status != http.StatusBadRequest {
		t.Fatalf("cloud-only back up now: %d", status)
	}
}

func TestVPSNightlyBackupIncludesClosedHotels(t *testing.T) {
	data := t.TempDir()
	backups := filepath.Join(t.TempDir(), "backups")
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t), DataDir: data, PublicURL: ts.URL, Secret: strings.Repeat("s", 40),
		Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second, BackupDir: backups})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); ts.Close(); s.Close() })
	s.Start(ctx)

	// Hotel A is used (its database is open on the VPS); hotel B signs up
	// with its own server and never connects, so the VPS never opens it.
	signup(t, ts.URL, "citylodge", "cloud")
	staff := login(t, ts.URL+"/h/citylodge/staff", "admin", "owner-password")
	staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000})
	signup(t, ts.URL, "quietinn", "edge")
	tenantFiles, _ := filepath.Glob(filepath.Join(data, "tenants", "*.db"))
	// City Lodge has a cover photo on its booking page.
	if status, out := uploadPhoto(t, ownerLogin(t, ts.URL, "citylodge"), "kind=cover", phonePhoto(1200, 900, false)); status != http.StatusOK {
		t.Fatalf("photo upload: %d %v", status, out)
	}
	photos, _ := filepath.Glob(filepath.Join(data, "media", "*", "*.jpg"))
	if len(photos) == 0 {
		t.Fatal("no photo files")
	}

	res, err := s.Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Dir != filepath.Join(backups, lagosToday()) {
		t.Fatalf("dir %s", res.Dir)
	}
	if want := 2 + len(tenantFiles); res.Files != want {
		t.Fatalf("backed up %d files, want %d (control.db, guide.db and %d hotels)", res.Files, want, len(tenantFiles))
	}
	target := filepath.Join(t.TempDir(), "new-vps")
	got, err := backup.Restore(ctx, res.Dir, target)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != "cloud" || len(got.Files) != res.Files {
		t.Fatalf("restore %+v", got)
	}
	if _, err := os.Stat(filepath.Join(target, "guide", "guide.db")); err != nil { // T77
		t.Fatalf("the hotel guide was not restored: %v", err)
	}
	// The photos were copied beside the nightly folder and came back.
	if res.Media == nil || res.Media.Copied != len(photos) || got.Media != len(photos) {
		t.Fatalf("photos: backed up %+v, restored %d, want %d", res.Media, got.Media, len(photos))
	}
	for _, p := range photos {
		rel, _ := filepath.Rel(data, p)
		want, _ := os.ReadFile(p)
		if back, err := os.ReadFile(filepath.Join(target, rel)); err != nil || !bytes.Equal(back, want) {
			t.Fatalf("%s not restored: %v", rel, err)
		}
	}
}

// A hotel PC restored from a local backup that is older than the cloud copy
// must not upload: its new changes would reuse change numbers the cloud
// already has, and the copies would silently drift apart.
func TestRestoredOldBackupDoesNotOverwriteCloud(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "harbourview", "edge")
	dir := t.TempDir()
	pc := startEdgeBackups(t, filepath.Join(dir, "data"), filepath.Join(dir, "backups"), ts.URL, code)
	desk := login(t, pc.http.URL, "admin", "admin-password")
	synced := func(c *client) func() bool {
		return func() bool {
			st := c.must("GET", "/api/v1/status", nil)
			return st["online"] == true && st["changes_waiting_upload"] == float64(0) && st["link_error"] == ""
		}
	}
	desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000})
	eventually(t, "first changes uploaded", synced(desk))
	res := desk.must("POST", "/api/v1/backup", map[string]any{})
	old := filepath.Join(res["dir"].(string), "hotel.db")

	// Work goes on after the backup and reaches the cloud.
	for i := range 3 {
		desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Suite " + strconvF(float64(i)), "rate_kobo": 5000000})
	}
	eventually(t, "later changes uploaded", synced(desk))
	pc.stop()

	// The disk dies; the PC is restored from last night's local backup.
	restoredDir := filepath.Join(dir, "restored")
	if _, err := edge.RestoreBackup(context.Background(), old, restoredDir); err != nil {
		t.Fatal(err)
	}
	pc2 := startEdgeBackups(t, restoredDir, "", "", "")
	d2 := login(t, pc2.http.URL, "admin", "admin-password")
	// Enough new work to take the local count past the cloud's.
	for i := range 6 {
		d2.must("POST", "/api/v1/room-types", map[string]any{"name": "New " + strconvF(float64(i)), "rate_kobo": 100})
	}
	eventually(t, "upload refused", func() bool {
		st := d2.must("GET", "/api/v1/status", nil)
		e, _ := st["link_error"].(string)
		return strings.Contains(e, "restored from a backup that is older than the cloud copy")
	})
	time.Sleep(4 * pollWait)
	st := d2.must("GET", "/api/v1/status", nil)
	if !strings.Contains(st["link_error"].(string), "older than the cloud copy") || st["changes_waiting_upload"].(float64) == 0 {
		t.Fatalf("restored PC started uploading: %v", st)
	}
}

// A backup that is not behind the cloud (nothing changed after it) is a clean
// continuation: syncing resumes and the marker is cleared.
func TestRestoredCurrentBackupResumesSync(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "harbourview", "edge")
	dir := t.TempDir()
	pc := startEdgeBackups(t, filepath.Join(dir, "data"), filepath.Join(dir, "backups"), ts.URL, code)
	desk := login(t, pc.http.URL, "admin", "admin-password")
	desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000})
	eventually(t, "uploaded", func() bool {
		st := desk.must("GET", "/api/v1/status", nil)
		return st["online"] == true && st["changes_waiting_upload"] == float64(0)
	})
	pc.stop()
	// Backed up with nothing changed since the last upload. (Pressing "Back up
	// now" would itself add an activity-log line after the copy, which puts
	// the cloud one change ahead, so this uses the copy step directly.)
	res, err := backup.Write(context.Background(), filepath.Join(dir, "backups"), lagosToday(),
		backup.HotelSources(filepath.Join(dir, "data")))
	if err != nil {
		t.Fatal(err)
	}

	restoredDir := filepath.Join(dir, "restored")
	if _, err := edge.RestoreBackup(context.Background(), res.Dir, restoredDir); err != nil {
		t.Fatal(err)
	}
	pc2 := startEdgeBackups(t, restoredDir, "", "", "")
	d2 := login(t, pc2.http.URL, "admin", "admin-password")
	d2.must("POST", "/api/v1/room-types", map[string]any{"name": "After restore", "rate_kobo": 100})
	eventually(t, "sync resumed", func() bool {
		st := d2.must("GET", "/api/v1/status", nil)
		return st["online"] == true && st["link_error"] == "" && st["changes_waiting_upload"] == float64(0)
	})
	if v, _ := pc2.srv.Hotel.Meta(context.Background(), edge.MetaRestoredBackupSeq); v != "" {
		t.Fatalf("restore marker not cleared: %q", v)
	}
}

func TestVPSBackupUploadsOffSite(t *testing.T) {
	var mu sync.Mutex
	got := map[string]int{}
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPut || !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=key-id/") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		mu.Lock()
		got[r.URL.Path] = len(body)
		mu.Unlock()
	}))
	defer s3.Close()

	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t), DataDir: t.TempDir(), PublicURL: ts.URL, Secret: strings.Repeat("s", 40),
		Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second, BackupDir: filepath.Join(t.TempDir(), "b"),
		BackupS3: &backup.S3{Endpoint: s3.URL, Region: "auto", Bucket: "hms-backups", Prefix: "vps1",
			AccessKey: "key-id", SecretKey: "secret"}})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); ts.Close(); s.Close() })
	s.Start(ctx)
	signup(t, ts.URL, "citylodge", "cloud")

	res, err := s.Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != res.Files || got["/hms-backups/vps1/"+lagosToday()+"/control.db"] == 0 {
		t.Fatalf("uploaded %v, want %d files", got, res.Files)
	}
}
