package tuya

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
)

func TestBroadcasts(t *testing.T) {
	data, err := os.ReadFile("testdata/broadcast.json")
	if err != nil {
		t.Fatal(err)
	}
	if dir := os.Getenv("HMS_TINYTUYA_PATH"); dir != "" {
		c := exec.Command("python3", "testdata/broadcast.py")
		c.Env = append(os.Environ(), "PYTHONPATH="+dir)
		raw, err := c.Output()
		if err != nil || !bytes.HasSuffix(raw, data) {
			t.Fatalf("tinytuya fixtures changed: %v", err)
		}
	}
	frames := map[string]string{}
	if err := json.Unmarshal(data, &frames); err != nil || len(frames) != 4 {
		t.Fatal("fixtures", err)
	}
	for v, s := range frames {
		b, err := hex.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		a, ok := announcement(b)
		if !ok || a.Version != v || a.IP != "192.168.2.7" || a.ID != "fixture" || a.Name != "Room 102 lights" {
			t.Fatal(v, a)
		}
		for i := range b {
			if _, ok := announcement(b[:i]); ok {
				t.Fatal("truncated frame")
			}
		}
		b[len(b)-5] ^= 1
		if _, ok := announcement(b); ok {
			t.Fatal("damaged frame")
		}
	}
}
