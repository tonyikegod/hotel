package tuya

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestAgainstTinytuyaDevice drives a fake plug built on tinytuya's own
// framing and crypto. Needs python3 with tinytuya importable; set
// HMS_TINYTUYA_PATH to a folder containing it (pip install --target DIR tinytuya).
func TestAgainstTinytuyaDevice(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found")
	}
	env := append(os.Environ(), "PYTHONPATH="+os.Getenv("HMS_TINYTUYA_PATH"))
	if err := (&exec.Cmd{Path: py, Args: []string{py, "-c", "import tinytuya"}, Env: env}).Run(); err != nil {
		t.Skip("tinytuya not importable; set HMS_TINYTUYA_PATH")
	}
	for i, version := range []string{"3.5", "3.3", "3.4"} {
		t.Run(version, func(t *testing.T) {
			port := 17668 + i
			script, _ := filepath.Abs("testdata/fake_device.py")
			cmd := exec.Command(py, script, fmt.Sprint(port), "bf452fb1ea44e33c2cpap1", "0123456789abcdef", version)
			cmd.Env = env
			out, _ := cmd.StdoutPipe()
			cmd.Stderr = os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Process.Kill()
			bufio.NewReader(out).ReadString('\n') // "ready"

			ctx := context.Background()
			d := &Device{ID: "bf452fb1ea44e33c2cpap1", Key: "0123456789abcdef", IP: "127.0.0.1", Port: port, Version: version, Timeout: 3 * time.Second}
			state, err := d.Set(ctx, map[string]any{"1": true})
			if err != nil {
				t.Fatal(err)
			}
			if on, _ := IsOn(state, "1"); !on {
				t.Fatalf("after switching on: %v", state)
			}
			st, err := d.Status(ctx)
			if on, _ := IsOn(st, "1"); err != nil || !on {
				t.Fatalf("status: %v %v", err, st)
			}
			if _, err := d.Set(ctx, map[string]any{"1": false}); err != nil {
				t.Fatal(err)
			}
			st, _ = d.Status(ctx)
			if on, ok := IsOn(st, "1"); !ok || on {
				t.Fatalf("after switching off: %v", st)
			}
			// A wrong local key must fail cleanly, not hang.
			bad := *d
			bad.Key = "fedcba9876543210"
			if _, err := bad.Status(ctx); err == nil {
				t.Fatal("wrong key accepted")
			} else {
				t.Logf("wrong key: %v", err)
			}
		})
	}
}

func TestFramesRoundTrip(t *testing.T) {
	key := []byte("0123456789abcdef")
	f := pack6699(key, 7, cmdControlNew, []byte("hello"))
	if len(f) != 18+12+5+16+4 {
		t.Fatalf("6699 length %d", len(f))
	}
	g := pack55AA(7, cmdDPQuery, ecbEncrypt(key, []byte(`{"a":1}`)))
	if len(g) != 16+16+8 {
		t.Fatalf("55AA length %d", len(g))
	}
	dec, err := ecbDecrypt(key, ecbEncrypt(key, []byte(`{"dps":{"1":true}}`)))
	if err != nil || string(dec) != `{"dps":{"1":true}}` {
		t.Fatal("ecb round trip")
	}
}

func TestGoFakeDevice(t *testing.T) {
	for _, v := range []string{"3.5", "3.3", "3.4"} {
		f, err := StartFake("dev1", "0123456789abcdef", v)
		if err != nil {
			t.Fatal(err)
		}
		d := &Device{ID: "dev1", Key: "0123456789abcdef", IP: "127.0.0.1", Port: f.Port, Version: v, Timeout: time.Second}
		if _, err := d.Set(context.Background(), map[string]any{"1": true}); err != nil || !f.On("1") {
			t.Fatalf("%s: %v", v, err)
		}
		f.Flip("1", false)
		st, err := d.Status(context.Background())
		if on, ok := IsOn(st, "1"); err != nil || !ok || on {
			t.Fatalf("%s status: %v %v", v, err, st)
		}
		f.Close()
	}
}
