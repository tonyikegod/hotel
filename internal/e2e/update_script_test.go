package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// An update must wait while an import runs (T88): the script asks before it
// builds and again before it backs up, stops the program or migrates.
func TestUpdateWaitsForImport(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the server runs Linux")
	}
	b, err := os.ReadFile("../../deploy/linux/install-vps.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(b)
	from := strings.Index(script, "importing() {")
	fn := script[from : from+strings.Index(script[from:], "\n}\n")+3]
	dir := t.TempDir()
	for state, busy := range map[string]bool{"activating": true, "active": true, "deactivating": true, "inactive": false, "failed": false, "unknown": false} {
		for _, hand := range []bool{false, true} { // started by hand, outside the service
			code := "1"
			if hand {
				code = "0"
			}
			os.WriteFile(filepath.Join(dir, "systemctl"), []byte("#!/bin/sh\necho "+state+"\n"), 0o755)
			os.WriteFile(filepath.Join(dir, "pgrep"), []byte("#!/bin/sh\nexit "+code+"\n"), 0o755)
			cmd := exec.Command("bash", "-c", "set -euo pipefail\n"+fn+"if importing; then echo busy; else echo free; fi")
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			want := map[bool]string{true: "busy", false: "free"}[busy || hand]
			if err != nil || strings.TrimSpace(string(out)) != want {
				t.Fatalf("worker %s, by hand %v: %s %v, want %s", state, hand, out, err, want)
			}
		}
	}
	order := []string{"if importing; then", `say "3. Code`, "stop hms-directory.timer", "if importing; then", ".backup", "mv /usr/local/bin/hms.new", "systemctl restart hms", "enable -q --now hms-directory.timer"}
	at := 0
	for _, x := range order {
		i := strings.Index(script[at:], x)
		if i < 0 {
			t.Fatalf("%q is missing, or comes too early", x)
		}
		at += i + len(x)
	}
	if !strings.Contains(script, `"$DATA"/guide/guide.db; do`) {
		t.Fatal("the directory isn't in the backup before an update")
	}
}
