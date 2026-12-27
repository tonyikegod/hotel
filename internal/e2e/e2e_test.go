// Package e2e runs the VPS and a hotel server together and checks the rules
// that matter most: online booking works while the hotel is online, stops
// when it goes offline, and never double-books.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"hms/internal/auth"
	"hms/internal/cloud"
	"hms/internal/edge"
)

func init() { auth.Iterations = 1000 }

const (
	lease    = 400 * time.Millisecond
	pollWait = 250 * time.Millisecond
)

type client struct {
	t     *testing.T
	base  string
	token string
}

func (c *client) call(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if len(raw) > 0 && raw[0] == '{' {
		json.Unmarshal(raw, &out)
	} else {
		out = map[string]any{"raw": string(raw)}
	}
	return resp.StatusCode, out
}

func (c *client) must(method, path string, body any) map[string]any {
	c.t.Helper()
	status, out := c.call(method, path, body)
	if status != http.StatusOK {
		c.t.Fatalf("%s %s: %d %v", method, path, status, out)
	}
	return out
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

func startCloud(t *testing.T) (*httptest.Server, *cloud.Server) {
	t.Helper()
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t),
		DataDir:   t.TempDir(),
		PublicURL: ts.URL,
		Secret:    strings.Repeat("s", 40),
		Lease:     lease, PollWait: pollWait, RPCTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	t.Cleanup(func() { ts.Close(); s.Close() })
	return ts, s
}

func signup(t *testing.T, base, slug, mode string) string {
	t.Helper()
	phone := nextPhone(slug)
	c := &wizardClient{t: t, base: base}
	c.post("phone", url.Values{"phone": {phone}, "consent": {"yes"}})
	c.post("code", url.Values{"code": {smsCode(t, phone)}})
	c.details(url.Values{"owner": {"Test Owner"}, "name": {"Hotel " + slug}, "slug": {slug}, "email": {slug + "@example.com"}, "password": {"owner-password"}, "mode": {mode}})
	c.place()
	resp := c.post("review", url.Values{"confirm": {"yes"}})
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("signup: %d %s", resp.StatusCode, body)
	}
	if m := regexp.MustCompile(`class="code">([A-Z0-9-]+)<`).FindSubmatch(body); m != nil {
		return string(m[1])
	}
	return ""
}

type hotelServer struct {
	srv    *edge.Server
	http   *httptest.Server
	cancel context.CancelFunc
}

func startEdge(t *testing.T, dataDir, cloudURL, code string) *hotelServer {
	t.Helper()
	return startEdgeWith(t, dataDir, cloudURL, code, &http.Client{Timeout: 5 * time.Second})
}

func startEdgeWith(t *testing.T, dataDir, cloudURL, code string, web *http.Client) *hotelServer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s, err := edge.New(ctx, edge.Config{
		DataDir: dataDir, CloudURL: cloudURL, PairCode: code, AdminPassword: "admin-password",
		PollWait: pollWait, Client: web, CloseEvery: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.Start(ctx)
	hs := &hotelServer{srv: s, http: httptest.NewServer(s), cancel: cancel}
	t.Cleanup(hs.stop)
	return hs
}

func (h *hotelServer) stop() {
	h.cancel()
	h.http.Close()
	h.srv.Close()
}

func TestEdgeHotelOnlineOfflineBooking(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "grandview", "edge")
	if code == "" {
		t.Fatal("no pairing code shown after signup")
	}
	dataDir := t.TempDir()
	hotelPC := startEdge(t, dataDir, ts.URL, code)

	// Front desk sets up rooms on the hotel server.
	desk := &client{t: t, base: hotelPC.http.URL}
	desk.token = desk.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Deluxe", "rate_kobo": 4500000, "capacity": 2, "sell_online": true})
	for _, n := range []string{"201", "202"} {
		desk.must("POST", "/api/v1/rooms", map[string]any{"number": n, "room_type_id": rt["id"], "active": true})
	}

	public := &client{t: t, base: ts.URL + "/h/grandview"}
	in := time.Now().AddDate(0, 0, 10).Format("2006-01-02")
	out := time.Now().AddDate(0, 0, 12).Format("2006-01-02")
	avail := "/api/availability?check_in=" + in + "&check_out=" + out

	// The rooms reach the VPS copy and the hotel shows as online.
	eventually(t, "rooms synced and hotel online", func() bool {
		_, a := public.call("GET", avail, nil)
		opts, _ := a["options"].([]any)
		return a["booking_open"] == true && len(opts) == 1 && opts[0].(map[string]any)["free"] == float64(2)
	})

	book := func(name string) (int, map[string]any) {
		return public.call("POST", "/api/book", map[string]any{
			"room_type_id": rt["id"], "check_in": in, "check_out": out,
			"guest": map[string]string{"name": name, "phone": "+2348022222222"}, "adults": 1, "children": 1,
		})
	}

	// Online booking goes through the hotel server and is confirmed there.
	status, b := book("Guest One")
	if status != http.StatusOK || b["status"] != "confirmed" || b["source"] != "online" || b["total_kobo"] != float64(9000000) {
		t.Fatalf("online booking: %d %v", status, b)
	}
	party := desk.must("GET", "/api/v1/bookings/"+b["ref"].(string)+"/registration", nil)
	if party["children"] != float64(1) {
		t.Fatal("the hotel PC did not record the child")
	}
	onDesk := desk.must("GET", "/api/v1/bookings/"+b["ref"].(string), nil)["booking"].(map[string]any)
	if onDesk["status"] != "confirmed" {
		t.Fatalf("booking not on hotel server: %v", onDesk)
	}

	// The HTML form path works too.
	form := url.Values{"request_id": {"form-1"}, "room_type_id": {fmt.Sprint(rt["id"])}, "check_in": {in}, "check_out": {out},
		"name": {"Guest Two"}, "phone": {"+2348033333333"}}
	resp, err := http.PostForm(public.base+"/book", form)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains(page, []byte("Booking confirmed")) || !bytes.Contains(page, []byte("<svg")) {
		t.Fatalf("form booking: %d %s", resp.StatusCode, page)
	}

	// Both rooms are taken: the hotel server says sold out.
	if status, b := book("Guest Three"); status != http.StatusConflict || b["code"] != "sold_out" {
		t.Fatalf("want sold out, got %d %v", status, b)
	}

	// The owner sees the bookings remotely from the VPS copy.
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "grandview@example.com", "password": "owner-password"})["token"].(string)
	eventually(t, "owner sees both bookings", func() bool {
		_, st := owner.call("GET", "/owner/api/status", nil)
		_, list := owner.call("GET", "/owner/api/bookings?from="+in+"&to="+out, nil)
		return st["online"] == true && strings.Count(list["raw"].(string), `"status":"confirmed"`) == 2
	})
	if status, _ := owner.call("POST", "/owner/api/room-types", map[string]any{"name": "X", "rate_kobo": 1}); status != http.StatusConflict {
		t.Fatalf("owner must not edit rooms of an edge hotel from the cloud, got %d", status)
	}

	// The hotel loses internet: online booking pauses by itself.
	hotelPC.stop()
	if list := owner.callList(t, "/owner/api/bookings?code="+b["ref"].(string)[3:]); len(list) != 1 || list[0].(map[string]any)["ref"] != b["ref"] {
		t.Fatalf("offline lookup %v", list)
	}
	// Ask the page until it changes, then book once: trying to book again and
	// again runs into our own limit on a slow machine.
	paused := func() bool {
		resp, err := http.Get(public.base + "/")
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		page, _ := io.ReadAll(resp.Body)
		return bytes.Contains(page, []byte("paused because the hotel"))
	}
	eventually(t, "booking paused while hotel offline", paused)
	if status, b := book("Guest Four"); status != http.StatusServiceUnavailable || b["code"] != "offline" {
		t.Fatalf("booking while the hotel is offline: %d %v", status, b)
	}
	resp, _ = http.Get(public.base + "/")
	page, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Contains(page, []byte("paused because the hotel")) || !bytes.Contains(page, []byte("2348011111111")) {
		t.Fatalf("public page should say booking is paused and show the phone number:\n%s", page)
	}

	// Back online (same machine, same data, no new pairing): bookings resume.
	hotelPC = startEdge(t, dataDir, "", "")
	in2 := time.Now().AddDate(0, 0, 20).Format("2006-01-02")
	out2 := time.Now().AddDate(0, 0, 21).Format("2006-01-02")
	eventually(t, "the page offers booking again", func() bool { return !paused() })
	tries := 0
	eventually(t, "booking resumes", func() bool {
		if tries++; tries > 1 { // the hotel may be a moment late again: not faster than a guest would try
			time.Sleep(2 * time.Second)
		}
		status, _ := public.call("POST", "/api/book", map[string]any{
			"request_id": "resume-1", "room_type_id": rt["id"], "check_in": in2, "check_out": out2,
			"guest": map[string]string{"name": "Guest Five", "phone": "+2348044444444"},
		})
		return status == http.StatusOK
	})
}

func TestPairingNewMachineRevokesOld(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "seaside", "edge")
	first := startEdge(t, t.TempDir(), ts.URL, code)

	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "seaside@example.com", "password": "owner-password"})["token"].(string)
	code2 := owner.must("POST", "/owner/api/pairing-code", nil)["code"].(string)
	startEdge(t, t.TempDir(), ts.URL, code2)

	desk := &client{t: t, base: first.http.URL}
	desk.token = desk.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	eventually(t, "old machine is told it was replaced", func() bool {
		st := desk.must("GET", "/api/v1/status", nil)
		return strings.Contains(fmt.Sprint(st["link_error"]), "rejected")
	})
}

func TestCloudOnlyHotel(t *testing.T) {
	ts, _ := startCloud(t)
	if code := signup(t, ts.URL, "citylodge", "cloud"); code != "" {
		t.Fatal("cloud-only hotels should not get a pairing code")
	}
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "citylodge@example.com", "password": "owner-password"})["token"].(string)
	// The staff app runs on the VPS for cloud-only hotels; the first admin
	// uses the owner's password.
	staff := &client{t: t, base: ts.URL + "/h/citylodge/staff"}
	staff.token = staff.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "owner-password"})["token"].(string)
	rt := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000, "capacity": 2, "sell_online": true})
	staff.must("POST", "/api/v1/rooms", map[string]any{"number": "1", "room_type_id": rt["id"], "active": true})

	// A staff token from one hotel must not work at another hotel.
	signup(t, ts.URL, "otherinn", "cloud")
	other := &client{t: t, base: ts.URL + "/h/otherinn/staff", token: staff.token}
	if status, _ := other.call("GET", "/api/v1/rooms", nil); status != http.StatusUnauthorized {
		t.Fatalf("token crossed hotels: %d", status)
	}
	// The staff screens themselves are served.
	if status, page := staff.call("GET", "/", nil); status != 200 || !strings.Contains(page["raw"].(string), "alpine.min.js") {
		t.Fatalf("staff app page: %d", status)
	}

	public := &client{t: t, base: ts.URL + "/h/citylodge"}
	in := time.Now().AddDate(0, 0, 3).Format("2006-01-02")
	out := time.Now().AddDate(0, 0, 4).Format("2006-01-02")
	status, b := public.call("POST", "/api/book", map[string]any{
		"room_type_id": rt["id"], "check_in": in, "check_out": out,
		"guest": map[string]string{"name": "Guest", "email": "g@example.com"},
	})
	if status != http.StatusOK || b["status"] != "confirmed" {
		t.Fatalf("cloud-only booking: %d %v", status, b)
	}
	rep := owner.must("GET", "/owner/api/report?from="+in+"&to="+out, nil)
	if rep["revenue_kobo"] != float64(2000000) || rep["occupancy_pct"] != float64(100) {
		t.Fatalf("report: %v", rep)
	}
}

func TestSubdomainRouting(t *testing.T) {
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t), DataDir: t.TempDir(), BaseDomain: "hms.example.com",
		PublicURL: "https://hms.example.com", Secret: strings.Repeat("s", 40)})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	t.Cleanup(func() { ts.Close(); s.Close() })
	signup(t, ts.URL, "palmview", "cloud")

	get := func(host string) (int, string) {
		req, _ := http.NewRequest("GET", ts.URL+"/", nil)
		req.Host = host
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, body := get("palmview.hms.example.com"); code != 200 || !strings.Contains(body, "<h1>Hotel palmview</h1>") {
		t.Fatalf("subdomain page: %d", code)
	}
	if code, _ := get("nosuchhotel.hms.example.com"); code != 404 {
		t.Fatalf("unknown hotel: %d", code)
	}
	if code, body := get("hms.example.com"); code != 200 || !strings.Contains(body, "Use my location") {
		t.Fatalf("platform landing: %d", code)
	}
}
