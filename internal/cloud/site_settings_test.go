package cloud

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"
)

func saveSite(t *testing.T, s *Server, boss string, v map[string]any) (int, string) {
	t.Helper()
	code, out := call(s, boss, "POST", "/site", v)
	msg, _ := out["error"].(string)
	return code, msg
}

func TestSearchWordsAreSetInTheAdmin(t *testing.T) {
	s := landingServer(t, 3)
	boss, rev := admin(t, s, "boss@x.example", "super"), admin(t, s, "rev@x.example", "reviewer")
	if c, _ := call(s, rev, "GET", "/site", nil); c != 403 && c != 401 {
		t.Errorf("a reviewer may not see these settings: %d", c)
	}
	if c, _ := call(s, "", "POST", "/site", map[string]any{}); c != 401 {
		t.Errorf("nobody signed in: %d", c)
	}
	code, msg := saveSite(t, s, boss, map[string]any{
		"pages":  map[string]any{"/": map[string]string{"title": "  Hotels you can trust ", "desc": `Say "hello" & book`}},
		"verify": map[string]string{"google": `<meta name="google-site-verification" content="abc_DEF-123456" />`, "bing": "0123456789ABCDEF"},
		"social": map[string]string{"facebook": "https://www.facebook.com/ghms"}})
	if code != 200 {
		t.Fatalf("%d %s", code, msg)
	}
	home := get(s, "/").Body.String()
	for _, want := range []string{"<title>Hotels you can trust · ghms.ng</title>", `content="Say &#34;hello&#34; &amp; book"`, `<meta name="google-site-verification" content="abc_DEF-123456">`, `<meta name="msvalidate.01" content="0123456789ABCDEF">`, `"sameAs":["https://www.facebook.com/ghms"]`} {
		if !strings.Contains(home, want) {
			t.Errorf("the home page lacks %s", want)
		}
	}
	if b := get(s, "/find").Body.String(); strings.Contains(b, "google-site-verification") || !strings.Contains(b, "<title>Search hotels in Nigeria") {
		t.Error("other pages keep our words")
	}
	for name, v := range map[string]map[string]any{
		"code in a title":    {"pages": map[string]any{"/": map[string]string{"title": "<script>x</script>"}}},
		"a long title":       {"pages": map[string]any{"/": map[string]string{"title": strings.Repeat("a", 71)}}},
		"an unknown page":    {"pages": map[string]any{"/owner/": map[string]string{"title": "x"}}},
		"a bad code":         {"verify": map[string]string{"google": `"><script>`}},
		"a strange code":     {"verify": map[string]string{"evil": "abcdefghij"}},
		"another site":       {"social": map[string]string{"facebook": "https://facebook.com.evil.example/x"}},
		"a script link":      {"social": map[string]string{"x": "javascript:alert(1)"}},
		"code as an ID":      {"track": map[string]string{"meta": `1');alert(1);//`}},
		"a wrong ID":         {"track": map[string]string{"ga": "UA-12345-1"}},
		"a strange ID":       {"track": map[string]string{"gtm": "GTM-ABC1234"}},
		"a label on its own": {"track": map[string]string{"gads_call": "AbCdEfGhIjK"}},
	} {
		if code, msg := saveSite(t, s, boss, v); code != 400 || msg == "" {
			t.Errorf("%s: %d %q", name, code, msg)
		}
	}
	if !strings.Contains(get(s, "/").Body.String(), "Hotels you can trust") {
		t.Error("a refused change must leave the old settings alone")
	}
	// Kept after a restart.
	s.siteNow.Store(nil)
	if s.loadSite(t.Context()); s.site().Verify["google"] != "abc_DEF-123456" || s.site().Updated == "" {
		t.Errorf("not kept: %+v", s.site())
	}
	var n int
	s.control.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='site_settings'`).Scan(&n)
	if n != 1 {
		t.Errorf("%d entries in the admin history, want 1", n)
	}
}

func TestTrackersStayWhereTheyBelong(t *testing.T) {
	s, _ := guideServer(t)
	t.Setenv("HMS_DIRECTORY_CLAIMS", "1")
	boss := admin(t, s, "boss@x.example", "super")
	before := get(s, "/")
	if b := before.Body.String(); strings.Contains(b, "data-ads") || strings.Contains(before.Header().Get("Content-Security-Policy"), "facebook") {
		t.Error("with no tracker set, a page has no trace of one")
	}
	// Whole snippets, as the companies give them: we keep only the IDs.
	code, msg := saveSite(t, s, boss, map[string]any{"track": map[string]string{
		"ga":     `<script async src="https://www.googletagmanager.com/gtag/js?id=G-ABCDEF1234"></script>`,
		"gads":   "AW-1234567890",
		"meta":   `fbq('init', '123456789012345'); fbq('track', 'PageView');`,
		"tiktok": `ttq.load('C0ABCDEFGHIJ12345678');ttq.page();`,
		"bing":   `o={ti:"12345678", enableAutoSpaTracking: true}`}})
	if code != 200 {
		t.Fatalf("%d %s", code, msg)
	}
	if got := s.site().Track; got["ga"] != "G-ABCDEF1234" || got["meta"] != "123456789012345" || got["tiktok"] != "C0ABCDEFGHIJ12345678" || got["bing"] != "12345678" {
		t.Errorf("IDs: %v", got)
	}
	for _, p := range []string{"/", "/find", "/find?q=lagos", "/for-hotels", "/hotels/Lagos", "/directory", "/directory/Lagos", "/directory/hotel/1/palm-court-hotel"} {
		w := get(s, p)
		csp := w.Header().Get("Content-Security-Policy")
		if w.Code != 200 || !strings.Contains(w.Body.String(), "123456789012345") || !strings.Contains(csp, "https://connect.facebook.net") {
			t.Errorf("%s should carry the trackers: %d", p, w.Code)
		}
		if strings.Contains(strings.Split(csp, "style-src")[0], "unsafe") {
			t.Errorf("%s lets inline scripts run", p)
		}
		if strings.Contains(w.Body.String(), `src="https://connect`) || strings.Contains(w.Body.String(), `src="https://www.googletag`) {
			t.Errorf("%s loads a tracker before anyone said yes", p)
		}
	}
	// Never where people type about themselves, nor with a place or a number
	// in the address.
	for _, p := range []string{"/contact", "/demo", "/signup", "/saved", "/terms", "/privacy", "/claim/1", "/admin/", "/owner/", "/find?lat=6.55&lng=3.37", "/find?q=0803+111+0001", "/find?q=me%40example.com", "/directory/hotel/999/x"} {
		w := get(s, p)
		if b := w.Body.String(); strings.Contains(b, "123456789012345") || strings.Contains(b, "G-ABCDEF1234") || strings.Contains(w.Header().Get("Content-Security-Policy"), "facebook") {
			t.Errorf("%s must not carry trackers", p)
		}
	}
	if b := get(s, "/privacy").Body.String(); !strings.Contains(b, "Google, Facebook, TikTok and Microsoft may set cookies") || !strings.Contains(b, "data-ads-choice") {
		t.Error("the privacy page must name them and let people change their answer")
	}
	if code, msg := saveSite(t, s, boss, map[string]any{}); code != 200 {
		t.Fatal(msg)
	}
	if b := get(s, "/privacy").Body.String(); strings.Contains(b, "may set cookies") || strings.Contains(get(s, "/").Body.String(), "data-ads") {
		t.Error("switched off means gone")
	}
}

func TestSharePicture(t *testing.T) {
	s := landingServer(t, 1)
	boss := admin(t, s, "boss@x.example", "super")
	up := func(w, h int) int {
		var b bytes.Buffer
		png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)))
		return send(s, "POST", "/admin/api/site/picture", b.Bytes(), "Authorization", boss).Code
	}
	if up(300, 200) != 400 || send(s, "POST", "/admin/api/site/picture", []byte("<svg onload=x>"), "Authorization", boss).Code != 400 {
		t.Error("a small picture, or something that isn't one, must be refused")
	}
	if send(s, "POST", "/admin/api/site/picture", nil).Code != 401 {
		t.Error("only an admin may change it")
	}
	if c := up(1600, 1600); c != 200 {
		t.Fatal(c)
	}
	path := strings.TrimPrefix(s.sharePicture(), "https://ghms.ng")
	if !strings.Contains(get(s, "/").Body.String(), `property="og:image" content="https://ghms.ng`+path+`"`) {
		t.Error("the home page should use the new picture")
	}
	w := get(s, path)
	if cfg, kind, err := image.DecodeConfig(w.Body); err != nil || kind != "jpeg" || cfg.Width != 1200 || cfg.Height != 630 {
		t.Errorf("the picture: %v %s %v", cfg, kind, err)
	}
	if get(s, "/share/0000000000000000.jpg").Code != 404 {
		t.Error("only the picture in use is served")
	}
	// Saving words keeps the picture; DELETE goes back to ours.
	saveSite(t, s, boss, map[string]any{"picture": "../../etc"})
	if strings.TrimPrefix(s.sharePicture(), "https://ghms.ng") != path {
		t.Error("the picture was lost, or changed by the wrong door")
	}
	if c, _ := call(s, boss, "DELETE", "/site/picture", nil); c != 200 || !strings.HasSuffix(s.sharePicture(), "/platform_web/share.jpg") {
		t.Error("back to ours")
	}
}
