package cloud

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestHandbookServer is not a test. tools/uicheck/handbook.py starts it to
// take the pictures of the help pages from the real site with invented hotels
// (T157): HMS_SHOTS is a folder where it leaves its address and the last SMS,
// and it runs until a file called stop appears there.
func TestHandbookServer(t *testing.T) {
	dir := os.Getenv("HMS_SHOTS")
	if dir == "" {
		t.Skip("only for tools/uicheck/handbook.py")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g, sms := guideServer(t)
	g.Close()
	s, err := New(Config{DataDir: g.cfg.DataDir, PublicURL: "http://" + l.Addr().String(), BaseDomain: "ghms.ng", Secret: strings.Repeat("x", 40), OTP: sms})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Start(t.Context())
	go http.Serve(l, s)
	os.WriteFile(filepath.Join(dir, "address"), []byte(s.cfg.PublicURL), 0o644)
	for {
		if _, err := os.Stat(filepath.Join(dir, "stop")); err == nil {
			return
		}
		sms.Lock()
		if n := len(sms.text); n > 0 {
			os.WriteFile(filepath.Join(dir, "sms"), []byte(sms.text[n-1]), 0o644)
		}
		sms.Unlock()
		time.Sleep(100 * time.Millisecond)
	}
}
