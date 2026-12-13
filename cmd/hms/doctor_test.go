package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"hms/internal/hotel"
	"hms/internal/tuya"
)

func TestDoctorChecksOnlyOnRequest(t *testing.T) {
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/healthz" {
			t.Error("unexpected probe")
		}
		w.Write([]byte("ok"))
	}))
	defer ts.Close()
	dev, err := tuya.StartFake("test", "1234567890abcdef", "3.3")
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	t.Setenv("HMS_TUYA_PORT", strconv.Itoa(dev.Port))
	dir := t.TempDir()
	h, err := hotel.Open(filepath.Join(dir, "hotel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ctx := context.Background()
	h.SetMeta(ctx, "cloud_url", ts.URL)
	if _, err := h.SavePowerDevice(ctx, hotel.PowerDevice{Name: "demo", DeviceID: dev.ID, LocalKey: dev.Key, IP: "127.0.0.1", Version: "3.3"}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	d := doctor{out: &out}
	if err := d.pc(dir); err != nil || calls.Load() != 0 || dev.Commands() != 0 {
		t.Fatal(err)
	}
	d.live = true
	if err := d.pc(dir); err != nil || d.failed || calls.Load() != 1 || dev.Commands() != 0 || !strings.Contains(out.String(), "Power device 1 — OK") || dev.On("1") || strings.Contains(out.String(), dev.Key) {
		t.Fatal("expected private read-only device probe", err)
	}
}
