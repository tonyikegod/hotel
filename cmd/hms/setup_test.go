package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hms/internal/edge"
	"hms/internal/hotel"
	"hms/internal/store"
)

// The code and first password can be handed over where no other program on
// the computer sees them, and the old flags still work (T240).
func TestSecretInput(t *testing.T) {
	for _, x := range []struct {
		name, in, code, password string
		env                      bool
		setup                    bool
		wantCode, wantPassword   string
		fails                    bool
	}{
		{name: "old flags", code: "ABCD-EFGH", password: "from a flag", wantCode: "ABCD-EFGH", wantPassword: "from a flag"},
		{name: "standard input", in: "ABCD-EFGH\r\npass word é \r\n", code: "-", wantCode: "ABCD-EFGH", wantPassword: "pass word é "},
		{name: "code only", in: "ABCD-EFGH", code: "-", wantCode: "ABCD-EFGH"},
		{name: "nothing typed", in: "\n", code: "-", fails: true},
		{name: "setup program", env: true, setup: true, wantCode: "ENVC-ODE2", wantPassword: "env password"},
		{name: "not the hotel server itself", env: true},
	} {
		t.Setenv(envCode, "")
		t.Setenv(envPassword, "")
		if x.env {
			t.Setenv(envCode, "ENVC-ODE2")
			t.Setenv(envPassword, "env password")
		}
		code, password := x.code, x.password
		err := secretInput(strings.NewReader(x.in), x.setup, &code, &password)
		if (err != nil) != x.fails || err == nil && (code != x.wantCode || password != x.wantPassword) {
			t.Errorf("%s: %q %q %v", x.name, code, password, err)
		}
		if os.Getenv(envCode) != "" || os.Getenv(envPassword) != "" {
			t.Errorf("%s: programs started from here would get the secrets", x.name)
		}
	}
}

// The setup file has a sentence for each of these numbers.
func TestExitCodesHaveWords(t *testing.T) {
	script, err := os.ReadFile("../../deploy/windows/GHMS.pas")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int]string{}
	for why, n := range exitCodes {
		if other := seen[n]; other != "" || n < 10 {
			t.Errorf("%s and %q share %d", why, other, n)
		}
		seen[n] = why
		if got := exitCode(fmt.Errorf("pairing failed: %w", &edge.SetupError{Why: why, Err: errors.New("x")})); got != n {
			t.Errorf("%s: %d, want %d", why, got, n)
		}
		if !bytes.Contains(script, fmt.Appendf(nil, "    %d: Result := '", n)) {
			t.Errorf("GHMS.pas says nothing for %d (%s)", n, why)
		}
	}
	if exitCode(errors.New("anything else")) != 1 {
		t.Error("an unknown failure must be 1")
	}
}

func TestSetupLooksWithoutChanging(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	var out bytes.Buffer
	if err := look(ctx, &out, dir); err != nil || !strings.HasPrefix(out.String(), "exists=0\n") {
		t.Fatal(out.String(), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "hotel.db")); err == nil {
		t.Fatal("looking made a database")
	}
	h, err := hotel.Open(filepath.Join(dir, "hotel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close() // it is open while setup looks, as on a hotel's computer
	h.SetMeta(ctx, "tenant_name", "Grand\nPalm")
	h.SetMeta(ctx, "edge_token", "very-secret")
	id, err := h.CreateStaff(ctx, "admin", "admin-password", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.OpenShift(ctx, 0, hotel.Actor{ID: id, Name: "admin"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := look(ctx, &out, dir); err != nil {
		t.Fatal(err)
	}
	if want := "exists=1\nlinked=1\nrestoring=0\nstaff=1\nshift=1\nnewer=0\nbuild=0\nhotel=Grand Palm\n"; out.String() != want {
		t.Fatalf("%s\nwant\n%s", out.String(), want)
	}
	// Records written by a newer version are known by its migrations.
	db, err := store.Open(filepath.Join(dir, "hotel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO schema_migrations (name, applied_at) VALUES ('9999_from_the_future.sql', '')`); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if look(ctx, &out, dir); !strings.Contains(out.String(), "newer=1") {
		t.Fatal(out.String())
	}
	// A file that isn't a database is said to be unreadable, never empty.
	bad := t.TempDir()
	os.WriteFile(filepath.Join(bad, "hotel.db"), bytes.Repeat([]byte("not a database "), 999), 0o600)
	if err := look(ctx, &out, bad); err == nil {
		t.Fatal("a damaged file passed")
	}
}

func TestSetupPortAndWaiting(t *testing.T) {
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	taken := l.Addr().(*net.TCPAddr).Port
	if free, by := freePort(taken); free <= taken || by == "" {
		t.Fatalf("%d is taken: %d %q", taken, free, by)
	}
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			fmt.Fprint(w, answer)
			return
		}
		fmt.Fprint(w, "<title>Hotel staff · ghms.ng</title>")
	}))
	defer srv.Close()
	port, ctx := srv.Listener.Addr().(*net.TCPAddr).Port, context.Background()
	for _, other := range []string{"", "ok", `{"app":"something else"}`} {
		answer = other
		if _, err := waitFor(ctx, port, 200*time.Millisecond, false); err == nil {
			t.Errorf("%q passed for the hotel system", other)
		}
	}
	if _, err := waitFor(ctx, port, time.Second, true); err != nil {
		t.Error("a version from before /healthz wasn't known:", err)
	}
	answer = `{"app":"ghms","build":12}`
	if build, err := waitFor(ctx, port, time.Second, false); err != nil || build != 12 {
		t.Error(build, err)
	}
}

// T253: what the system check says, for a good computer and for a bad one,
// and the hotel's icon from its own records.
func TestSetupChecksAndMakesTheIcon(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer up.Close()
	var out bytes.Buffer
	if err := check(ctx, &out, dir, up.URL, 0); err != nil || !strings.Contains(out.String(), "records=none\n") || !strings.Contains(out.String(), "net=ok\n") {
		t.Fatal(out.String(), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "hotel.db")); err == nil {
		t.Fatal("checking made a database")
	}
	h, err := hotel.Open(filepath.Join(dir, "hotel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.SetMeta(ctx, "tenant_name", "Eko Hotel / Annex")
	gone := httptest.NewServer(nil)
	gone.Close()
	out.Reset()
	if err := check(ctx, &out, dir, gone.URL, 0); err != nil || !strings.Contains(out.String(), "records=ok\n") || !strings.Contains(out.String(), "net=unreachable\n") {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	to := filepath.Join(dir, "hotel.ico")
	if err := icon(ctx, &out, dir, to); err != nil || out.String() != "label=Eko Hotel Annex\ninitials=EH\n" {
		t.Fatal(out.String(), err)
	}
	if b, err := os.ReadFile(to); err != nil || len(b) < 10_000 {
		t.Fatal(len(b), err)
	}
	// A name that can't be drawn has a label all the same: setup then uses GHMS's own icon.
	h.SetMeta(ctx, "tenant_name", "酒店")
	out.Reset()
	if err := icon(ctx, &out, dir, to); err == nil || out.String() != `label=\xe9\x85\x92\xe5\xba\x97`+"\ninitials=\n" {
		t.Fatal(out.String(), err)
	}
	if got := plainLetters(`Ọlá's \ 😀`); got != `\xe1\xbb\x8cl\xc3\xa1's \x5c \xf0\x9f\x98\x80` {
		t.Fatal(got)
	}
	bad := t.TempDir()
	os.WriteFile(filepath.Join(bad, "hotel.db"), bytes.Repeat([]byte("not a database "), 999), 0o600)
	out.Reset()
	if check(ctx, &out, bad, up.URL, 0); !strings.Contains(out.String(), "records=damaged\n") {
		t.Fatal(out.String())
	}
	if err := runSetup([]string{"qr", "-text", "http://192.168.1.20:8080/", "-to", filepath.Join(dir, "qr.png")}); err != nil {
		t.Fatal(err)
	}
}
