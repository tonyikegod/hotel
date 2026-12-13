package edge

import (
	"context"
	"encoding/json"
	"hms/internal/hotel"
	"hms/internal/tuya"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

type projectTransport struct{ target *url.URL }

func (t projectTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme = t.target.Scheme
	r.URL.Host = t.target.Host
	return http.DefaultTransport.RoundTrip(r)
}

func TestProjectSecretsStayLocal(t *testing.T) {
	ctx := context.Background()
	h, err := hotel.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	p := newPower(&Server{Hotel: h}, 0, 0)
	project := tuya.Project{Region: "eu", ClientID: "test-access-id", Secret: "test-project-secret"}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("client_id") != project.ClientID || len(r.Header.Get("sign")) != 64 || r.Header.Get("t") == "" {
			t.Error("signature missing")
			w.WriteHeader(400)
			return
		}
		switch r.URL.Path {
		case "/v1.0/token":
			io.WriteString(w, `{"success":true,"result":{"access_token":"test-token"}}`)
		case "/v1.0/iot-01/associated-users/devices":
			if r.Header.Get("access_token") != "test-token" {
				t.Error("token missing")
			}
			if r.URL.Query().Get("last_row_key") == "" {
				io.WriteString(w, `{"success":true,"result":{"has_more":true,"last_row_key":"page2","devices":[{"id":"dev1","name":"light","local_key":"fake-12345678901","ip":"1.2.3.4"}]}}`)
			} else {
				io.WriteString(w, `{"success":true,"result":{"has_more":false,"devices":[{"id":"dev2","name":"plug","local_key":"fake-12345678902"}]}}`)
			}
		default:
			t.Error("unknown endpoint")
			w.WriteHeader(404)
		}
	}))
	defer fake.Close()
	target, _ := url.Parse(fake.URL)
	tr := projectTransport{target}
	for _, login := range []tuya.Project{project, {}} {
		if n, err := p.importProject(ctx, login, tr); err != nil || n != 2 {
			t.Fatal(n, err)
		}
	}
	saved, err := h.PowerDeviceWithKey(ctx, 1)
	if err != nil || saved.LocalKey != "fake-12345678901" || saved.Auto || saved.IP != "" {
		t.Fatal("bad device import")
	}
	list, err := h.ListPowerDevices(ctx)
	if err != nil || len(list) != 2 {
		t.Fatal(err)
	}
	snap, _, err := h.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := h.ChangesAfter(ctx, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal([]any{list, snap, changes})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{project.ClientID, project.Secret, "test-token", "fake-12345678901", "fake-12345678902"} {
		if strings.Contains(string(b), secret) {
			t.Fatal("secret in listing, replication or restore")
		}
	}
	if err := p.ForgetProject(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := p.importProject(ctx, tuya.Project{}, tr); err == nil {
		t.Fatal("login survived deletion")
	}
	if d, err := h.PowerDeviceWithKey(ctx, 1); err != nil || d.LocalKey != saved.LocalKey {
		t.Fatal("device lost its key")
	}
}
