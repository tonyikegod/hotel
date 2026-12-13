package edge

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"hms/internal/hotel"
	"hms/internal/update"
)

func TestAutoUpdateSkipsOpenShift(t *testing.T) {
	ctx := context.Background()
	key, secret, _ := ed25519.GenerateKey(nil)
	old := update.PublicKey
	t.Cleanup(func() { update.PublicKey = old })
	update.PublicKey = base64.StdEncoding.EncodeToString(key)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(update.Sign(secret, update.Target(), 2, []byte("release")))
	}))
	defer ts.Close()
	server, err := New(ctx, Config{DataDir: t.TempDir(), AdminPassword: "admin-password", Restart: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	server.Hotel.SetMeta(ctx, "cloud_url", ts.URL)
	server.Hotel.SetMeta(ctx, "edge_token", "example")
	if _, err := server.Hotel.OpenShift(ctx, 0, hotel.Actor{ID: 1, Name: "staff"}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.install(ctx, false); err != nil || server.restarting.Load() {
		t.Fatal("should wait", err)
	}
	if _, err := server.install(ctx, true); err != nil || !server.restarting.Load() {
		t.Fatal("manual update", err)
	}
}
