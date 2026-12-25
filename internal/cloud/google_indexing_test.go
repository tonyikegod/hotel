package cloud

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeGoogle stands in for Google's token server and Indexing API.
type fakeGoogle struct {
	mu      sync.Mutex
	pub     *rsa.PublicKey
	tokens  int
	notices []map[string]string
	refuse  int // answer every notice with this status
}

func (f *fakeGoogle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/token":
		r.ParseForm()
		parts := strings.Split(r.PostForm.Get("assertion"), ".")
		if r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || len(parts) != 3 {
			http.Error(w, "bad", 400)
			return
		}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
		if rsa.VerifyPKCS1v15(f.pub, crypto.SHA256, sum[:], sig) != nil || !strings.Contains(string(claims), `"scope":"https://www.googleapis.com/auth/indexing"`) {
			http.Error(w, `{"error_description":"bad signature"}`, 400)
			return
		}
		f.tokens++
		json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-1", "expires_in": 3600})
	case "/publish":
		if r.Header.Get("Authorization") != "Bearer tok-1" {
			http.Error(w, "no", 401)
			return
		}
		if f.refuse != 0 {
			http.Error(w, `{"error":{"message":"Permission denied"}}`, f.refuse)
			return
		}
		var n map[string]string
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &n)
		f.notices = append(f.notices, n)
		w.Write([]byte(`{}`))
	}
}

func (f *fakeGoogle) took() []map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.notices
	f.notices = nil
	return out
}

func googleJSONKey(t *testing.T, tokenURI string) (string, *rsa.PublicKey) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	p := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	b, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": "jobs@ghms-test.iam.gserviceaccount.com", "private_key": string(p), "token_uri": tokenURI})
	return string(b), &k.PublicKey
}

// TestJobsToGoogle: with a service account key pasted in the admin console,
// a new job is sent to Google's Indexing API at once, a change is sent
// again, a closed job is sent as deleted, and a refusal is shown to the
// admin; IndexNow hears of jobs too (T138).
func TestJobsToGoogle(t *testing.T) {
	s, _ := guideServer(t)
	f := &fakeGoogle{}
	g := httptest.NewServer(f)
	defer g.Close()
	s.cfg.GoogleIndexingURL = g.URL + "/publish"
	s.cfg.PublicURL = "https://ghms.ng"
	key, pub := googleJSONKey(t, g.URL+"/token")
	f.pub = pub
	boss := admin(t, s, "boss@x.example", "super")
	ctx := context.Background()

	if code, _ := call(s, boss, "POST", "/delivery", map[string]any{"channel": "google", "key": `{"type":"user"}`}); code != 400 {
		t.Errorf("a wrong key: %d", code)
	}
	code, out := call(s, boss, "POST", "/delivery", map[string]any{"channel": "google", "key": key})
	if code != 200 || out["google"] != true || out["google_email"] != "jobs@ghms-test.iam.gserviceaccount.com" {
		t.Fatalf("connect: %d %v", code, out)
	}
	if b, _ := json.Marshal(out); strings.Contains(string(b), "PRIVATE KEY") {
		t.Fatal("the private key must never be shown")
	}
	// It survives a restart, sealed.
	s.delivery.google.Store(nil)
	if err := s.loadDelivery(); err != nil || s.googleIndexer() == nil {
		t.Fatalf("after a restart: %v", err)
	}

	owner := ownerSignIn(t, s, "Palm Court Hotel", "palmcourt")
	_, j := ownerCall(s, owner, "POST", "/jobs", map[string]any{"title": "Night receptionist", "role": "front_desk", "kind": "full_time", "state": "Lagos", "town": "Ikeja"})
	link := j["url"].(string)
	s.tellJobs(ctx)
	if n := f.took(); len(n) != 1 || n[0]["url"] != link || n[0]["type"] != "URL_UPDATED" {
		t.Fatalf("a new job: %v", n)
	}
	s.tellJobs(ctx)
	if n := f.took(); len(n) != 0 {
		t.Errorf("nothing changed, nothing sent: %v", n)
	}
	// A change goes again (the clock moves on so the change is later).
	later := s.now().Add(time.Minute)
	s.cfg.Now = func() time.Time { return later }
	ownerCall(s, owner, "POST", "/jobs", map[string]any{"id": 1, "title": "Night receptionist", "role": "front_desk", "kind": "full_time", "state": "Lagos", "town": "Ikeja", "details": "Nights."})
	s.tellJobs(ctx)
	if n := f.took(); len(n) != 1 || n[0]["type"] != "URL_UPDATED" {
		t.Errorf("a changed job: %v", n)
	}
	// Closed: deleted, once.
	ownerCall(s, owner, "POST", "/jobs/1/close", nil)
	s.tellJobs(ctx)
	if n := f.took(); len(n) != 1 || n[0]["type"] != "URL_DELETED" || n[0]["url"] != link {
		t.Errorf("a closed job: %v", n)
	}
	s.tellJobs(ctx)
	if n := f.took(); len(n) != 0 {
		t.Errorf("a closed job is told once: %v", n)
	}
	if f.tokens != 1 {
		t.Errorf("the access token should be kept and reused: %d sign-ins", f.tokens)
	}

	// Google refuses: the admin sees why, and it is tried again later.
	f.refuse = 403
	ownerCall(s, owner, "POST", "/jobs", map[string]any{"title": "Cook", "role": "cook", "kind": "full_time", "state": "Lagos", "town": "Ikeja"})
	s.tellJobs(ctx)
	_, out = call(s, boss, "GET", "/delivery", nil)
	if !strings.Contains(out["google_error"].(string), "add jobs@ghms-test.iam.gserviceaccount.com as an owner") || out["google_waiting"] != float64(1) {
		t.Errorf("the admin should see the refusal: %v", out["google_error"])
	}
	f.refuse = 0
	s.tellJobs(ctx)
	if n := f.took(); len(n) != 1 || !strings.Contains(n[0]["url"], "/jobs/2/cook-ikeja") {
		t.Errorf("tried again: %v", n)
	}
	if _, out = call(s, boss, "GET", "/delivery", nil); out["google_error"] != "" {
		t.Error("the error clears once it works")
	}

	// Turning it off.
	if code, out := call(s, boss, "POST", "/delivery", map[string]any{"channel": "google", "reset": true}); code != 200 || out["google"] != false {
		t.Errorf("turn off: %d %v", code, out)
	}

	// A closed job's page says it is gone for good; one that never was, not found.
	if c := get(s, "/jobs/1/night-receptionist-ikeja").Code; c != 410 {
		t.Errorf("a closed job: %d", c)
	}
	if c := get(s, "/jobs/99/nothing").Code; c != 404 {
		t.Errorf("no such job: %d", c)
	}
}

// TestJobsToIndexNow: with IndexNow on, new jobs and the jobs page are sent
// to Bing and others (T138).
func TestJobsToIndexNow(t *testing.T) {
	var lists [][]string
	f := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ URLList []string }
		json.NewDecoder(r.Body).Decode(&b)
		lists = append(lists, b.URLList)
	}))
	defer f.Close()
	s, _ := guideServer(t)
	s.cfg.IndexNowURL, s.cfg.PublicURL = f.URL, "https://ghms.ng"
	t.Setenv("HMS_INDEXNOW", "1")
	owner := ownerSignIn(t, s, "Palm Court Hotel", "palmcourt")
	ownerCall(s, owner, "POST", "/jobs", map[string]any{"title": "Bartender", "role": "bar", "kind": "part_time", "state": "Lagos", "town": "Ikeja"})
	s.tellJobs(context.Background())
	if len(lists) != 1 || !strings.Contains(strings.Join(lists[0], " "), "https://ghms.ng/jobs/1/bartender-ikeja") || !strings.Contains(strings.Join(lists[0], " "), "https://ghms.ng/jobs") {
		t.Fatalf("IndexNow: %v", lists)
	}
	s.tellJobs(context.Background())
	if len(lists) != 1 {
		t.Error("told once")
	}
}
