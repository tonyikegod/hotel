package e2e

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hms/internal/cloud"
)

// T65: the platform is ghms.ng. A hotel's address is made from its name,
// and its own address (firsthotel.ghms.ng) has its owner login and
// dashboard with its name, and refuses other hotels' owners.
func TestHotelsOwnAddressAndLogins(t *testing.T) {
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t), DataDir: t.TempDir(), BaseDomain: "ghms.ng",
		PublicURL: "https://ghms.ng", Secret: strings.Repeat("s", 40)})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	t.Cleanup(func() { ts.Close(); s.Close() })
	if cloud.Brand() != "ghms.ng" {
		t.Fatalf("brand: %q", cloud.Brand())
	}

	// The address from the name; a taken one gets the city or a number.
	var sug map[string]string
	_, body := send(t, "GET", ts.URL+"/signup/suggest?name="+"First%20Hotel", "", "", "", nil)
	json.Unmarshal([]byte(body), &sug)
	if sug["slug"] != "firsthotel" || sug["address"] != "firsthotel.ghms.ng" {
		t.Fatalf("suggested: %v", sug)
	}
	signup(t, ts.URL, "firsthotel", "cloud")
	signup(t, ts.URL, "palmview", "cloud")
	_, body = send(t, "GET", ts.URL+"/signup/suggest?name=First%20Hotel&city=Ikeja", "", "", "", nil)
	json.Unmarshal([]byte(body), &sug)
	if sug["slug"] != "firsthotelikeja" {
		t.Fatalf("taken name: %v", sug)
	}

	host := "firsthotel.ghms.ng"
	if res, page := send(t, "GET", ts.URL+"/owner/", host, "", "", nil); res.StatusCode != 200 || !strings.Contains(page, "owner.js") {
		t.Fatalf("owner dashboard at the hotel's address: %d", res.StatusCode)
	}
	var brand map[string]string
	_, body = send(t, "GET", ts.URL+"/owner/api/brand", host, "", "", nil)
	json.Unmarshal([]byte(body), &brand)
	if brand["hotel"] != "Hotel firsthotel" || brand["platform"] != "ghms.ng" {
		t.Fatalf("brand at the hotel's address: %v", brand)
	}
	login := func(host, slug string) (int, string) {
		b, _ := json.Marshal(map[string]string{"email": slug + "@example.com", "password": "owner-password"})
		res, body := send(t, "POST", ts.URL+"/owner/api/login", host, "", "", b)
		return res.StatusCode, body
	}
	if code, _ := login(host, "firsthotel"); code != 200 {
		t.Fatalf("the hotel's own owner: %d", code)
	}
	if code, body := login(host, "palmview"); code != http.StatusForbidden || !strings.Contains(body, "the login for Hotel firsthotel") {
		t.Fatalf("another hotel's owner at this address: %d %s", code, body)
	}
	if code, _ := login("ghms.ng", "palmview"); code != 200 {
		t.Fatalf("the main address takes every owner: %d", code)
	}

	// The hotel's login page, linked from its booking page.
	if res, page := send(t, "GET", ts.URL+"/", host, "", "", nil); res.StatusCode != 200 || !strings.Contains(page, `href="/login"`) ||
		!strings.Contains(page, "Powered by ghms.ng") {
		t.Fatalf("booking page: %d", res.StatusCode)
	}
	if res, page := send(t, "GET", ts.URL+"/login", host, "", "", nil); res.StatusCode != 200 ||
		!strings.Contains(page, `href="/owner/"`) || !strings.Contains(page, `href="/staff/"`) {
		t.Fatalf("login page: %d %s", res.StatusCode, page)
	}
	// The staff sign-in there shows the hotel's name.
	var welcome map[string]any
	_, body = send(t, "GET", ts.URL+"/staff/api/v1/welcome", host, "", "", nil)
	json.Unmarshal([]byte(body), &welcome)
	if welcome["hotel"] != "Hotel firsthotel" || welcome["logo"] != false {
		t.Fatalf("staff welcome: %v", welcome)
	}
	// Another hotel's booking page isn't served under this one's address.
	if res, _ := send(t, "GET", ts.URL+"/h/palmview/", host, "", "", nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("another hotel's page at this address: %d", res.StatusCode)
	}
}

func TestSlugFromName(t *testing.T) {
	for name, want := range map[string]string{"First Hotel": "firsthotel", "Eko Hotels & Suites": "ekohotelssuites",
		"Hôtel Élégance": "hotelelegance", "  OK ": "okhotel", "Ọ̀nà Lodge 2": "onalodge2"} {
		if got := cloud.SlugFromName(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}
