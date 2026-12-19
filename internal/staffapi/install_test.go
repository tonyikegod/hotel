package staffapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStaffInstall(t *testing.T) {
	read := func(file string) string {
		b, err := webFS.ReadFile("web/" + file)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var cfg struct {
		Start string `json:"start_url"`
		Scope string
		Icons []struct{ Src string }
	}
	if err := json.Unmarshal([]byte(read("manifest.webmanifest")), &cfg); err != nil || cfg.Start != "./" || cfg.Scope != "./" || len(cfg.Icons) < 2 {
		t.Fatal(cfg, err)
	}
	for _, icon := range cfg.Icons {
		read(icon.Src)
	}
	worker := read("staff-sw.js")
	if !strings.Contains(worker, "scope.pathname !== '/'") || !strings.Contains(worker, "!files.includes(r.url.split('#')[0])") || strings.Contains(worker, "api/v1") {
		t.Fatal("staff worker must use a local shell allowlist")
	}
	if !strings.Contains(read("app.css"), ".tablewrap table{overflow-wrap:normal}") || !strings.Contains(read("app.css"), ".tablewrap th{white-space:nowrap}") {
		t.Fatal("a narrow housekeeping table must scroll inside its card without breaking the Job heading")
	}
	if !strings.Contains(read("app.css"), "input,textarea,select,.btn{min-width:0;max-width:100%}") {
		t.Fatal("file inputs on the power screen must fit a phone")
	}
}
