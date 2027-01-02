package cloud

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"hms/internal/imageutil"
	"hms/internal/websec"
)

// Search and adverts, set in the admin console (T80).
//
// Trackers (Google, Facebook, TikTok, Microsoft) are the one thing on public
// pages that comes from outside, so:
//   - the admin gives IDs, never code, and each is checked;
//   - nothing loads until a visitor says yes (Nigeria's data protection rules);
//   - they run only on pages for finding a hotel: never where somebody types
//     a name, phone number, code, password or card, and never on a hotel's own
//     booking pages;
//   - an address holding a position or a phone number never reaches them.

// PageWords are a page's title and description in search results.
type PageWords struct {
	Title string `json:"title"`
	Desc  string `json:"desc"`
}

// SiteSettings is all the admin can set. Empty means ours, or off.
type SiteSettings struct {
	Pages    map[string]PageWords `json:"pages"`
	Verify   map[string]string    `json:"verify"`
	Track    map[string]string    `json:"track"`
	Social   map[string]string    `json:"social"`
	IndexNow bool                 `json:"indexnow"`
	// KeepBare keeps hotels we know only by name and town out of search
	// engines, as before T136. Off (the default) offers every hotel.
	KeepBare bool   `json:"keep_bare"`
	Picture  string `json:"picture"` // part of its address; "" is ours
	Updated  string `json:"updated"`
}

// wordPages are the pages whose words can be set, in the order shown.
var wordPages = [][2]string{{"/", "Home"}, {"/find", "Search"}, {"/directory", "Hotels by state"}, {"/for-hotels", "List your hotel"}, {"/questions", "Questions"}, {"/demo", "Demo"}, {"/contact", "Contact"}}

// verifyTags are the tags that prove to each company that the site is ours.
var verifyTags = [][2]string{{"google", "google-site-verification"}, {"bing", "msvalidate.01"}, {"facebook", "facebook-domain-verification"}, {"yandex", "yandex-verification"}, {"pinterest", "p:domain_verify"}}

// An ID may be given alone or inside the code a company tells people to paste.
type idKind struct{ alone, inside *regexp.Regexp }

var trackIDs = map[string]idKind{
	"ga":        {regexp.MustCompile(`^G-[A-Z0-9]{6,14}$`), regexp.MustCompile(`\b(G-[A-Z0-9]{6,14})\b`)},
	"gads":      {regexp.MustCompile(`^AW-[0-9]{8,12}$`), regexp.MustCompile(`\b(AW-[0-9]{8,12})\b`)},
	"gads_list": {regexp.MustCompile(`^[A-Za-z0-9_-]{8,40}$`), regexp.MustCompile(`AW-[0-9]+/([A-Za-z0-9_-]{8,40})`)},
	"gads_call": {regexp.MustCompile(`^[A-Za-z0-9_-]{8,40}$`), regexp.MustCompile(`AW-[0-9]+/([A-Za-z0-9_-]{8,40})`)},
	"meta":      {regexp.MustCompile(`^[0-9]{14,18}$`), regexp.MustCompile(`fbq\(\s*['"]init['"]\s*,\s*['"]([0-9]{14,18})['"]`)},
	"tiktok":    {regexp.MustCompile(`^[A-Z0-9]{18,24}$`), regexp.MustCompile(`ttq\.load\(\s*['"]([A-Z0-9]{18,24})['"]`)},
	"bing":      {regexp.MustCompile(`^[0-9]{6,12}$`), regexp.MustCompile(`\bti\s*:\s*['"]([0-9]{6,12})['"]`)},
}

var trackNames = map[string]string{"ga": "Google Analytics ID", "gads": "Google Ads ID", "gads_list": "Google Ads label for “List your hotel”", "gads_call": "Google Ads label for “Call”", "meta": "Facebook pixel ID", "tiktok": "TikTok pixel ID", "bing": "Microsoft (Bing) UET tag ID"}

var socialHosts = map[string][]string{"facebook": {"facebook.com"}, "instagram": {"instagram.com"}, "tiktok": {"tiktok.com"}, "x": {"x.com", "twitter.com"}, "youtube": {"youtube.com"}, "linkedin": {"linkedin.com"}}

var (
	verifyCode   = regexp.MustCompile(`^[A-Za-z0-9_=.-]{8,120}$`)
	verifyInside = regexp.MustCompile(`content\s*=\s*["']([A-Za-z0-9_=.-]{8,120})["']`)
)

// words tidies a title or description: one line, no code.
func words(s string, most int, what string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	if !utf8.ValidString(s) || strings.ContainsAny(s, "<>") || strings.ContainsFunc(s, unicode.IsControl) {
		return "", bad("%s must be plain words, without < or >", what)
	}
	if n := utf8.RuneCountInString(s); n > most {
		return "", bad("%s is %d characters; keep it to %d", what, n, most)
	}
	return s, nil
}

// checked is the settings with every value tidied, or why one can't be used.
// Anything we don't know is refused, not kept.
func (in SiteSettings) checked() (SiteSettings, error) {
	out := SiteSettings{Pages: map[string]PageWords{}, Verify: map[string]string{}, Track: map[string]string{}, Social: map[string]string{}, IndexNow: in.IndexNow, KeepBare: in.KeepBare, Picture: in.Picture, Updated: in.Updated}
	known := map[string]string{}
	for _, p := range wordPages {
		known[p[0]] = p[1]
	}
	for k, v := range in.Pages {
		if known[k] == "" {
			return out, bad("there is no such page: %s", clip(k, 40))
		}
		title, err := words(v.Title, 70, known[k]+" title")
		if err != nil {
			return out, err
		}
		desc, err := words(v.Desc, 200, known[k]+" description")
		if err != nil {
			return out, err
		}
		if title+desc != "" {
			out.Pages[k] = PageWords{title, desc}
		}
	}
	tags := map[string]bool{}
	for _, t := range verifyTags {
		tags[t[0]] = true
	}
	for k, v := range in.Verify {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		if m := verifyInside.FindStringSubmatch(v); m != nil {
			v = m[1]
		}
		if !tags[k] || !verifyCode.MatchString(v) {
			return out, bad("the %s verification code doesn't look right. Copy the code, or the whole line they give you", clip(k, 20))
		}
		out.Verify[k] = v
	}
	for k, v := range in.Track {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		kind, ok := trackIDs[k]
		if !ok {
			return out, bad("we don't know that tracker: %s", clip(k, 40))
		}
		if m := kind.inside.FindStringSubmatch(v); m != nil {
			v = m[1]
		}
		if !kind.alone.MatchString(v) {
			return out, bad("the %s doesn't look right. Copy just the ID, or the whole code they give you", trackNames[k])
		}
		out.Track[k] = v
	}
	if out.Track["gads"] == "" && out.Track["gads_list"]+out.Track["gads_call"] != "" {
		return out, bad("add your Google Ads ID (AW-…) as well as its labels")
	}
	for k, v := range in.Social {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		u, err := url.Parse(v)
		good := false
		if err == nil && u.Scheme == "https" && u.User == nil && len(v) <= 200 && len(u.Path) > 1 {
			for _, h := range socialHosts[k] {
				good = good || u.Host == h || u.Host == "www."+h
			}
		}
		if !good {
			return out, bad("the %s address should be the full link to your page, starting with https://", clip(k, 20))
		}
		out.Social[k] = u.String()
	}
	return out, nil
}

func (c *Control) siteSettings(ctx context.Context) (out SiteSettings, err error) {
	var text string
	if err = c.db.QueryRowContext(ctx, `SELECT settings, updated_at FROM site_settings WHERE id = 1`).Scan(&text, &out.Updated); err != nil {
		return out, err
	}
	at := out.Updated
	err = json.Unmarshal([]byte(text), &out)
	out.Updated = at
	return out, err
}

func (c *Control) saveSiteSettings(ctx context.Context, v SiteSettings) error {
	b, _ := json.Marshal(v)
	_, err := c.db.ExecContext(ctx, `UPDATE site_settings SET settings = ?, updated_at = ? WHERE id = 1`, string(b), c.ts())
	return err
}

// site is the settings in use, kept in memory so a page never waits for them.
func (s *Server) site() SiteSettings {
	if v := s.siteNow.Load(); v != nil {
		return *v
	}
	return SiteSettings{}
}

func (s *Server) loadSite(ctx context.Context) error {
	v, err := s.control.siteSettings(ctx)
	if err == nil {
		s.siteNow.Store(&v)
	}
	return err
}

func (s *Server) sharePicture() string {
	if p := s.site().Picture; p != "" {
		return s.cfg.PublicURL + "/share/" + p + ".jpg"
	}
	return s.cfg.PublicURL + sharePicture
}

// ownWords are our words for a page, used until the admin writes others.
func (s *Server) ownWords(ctx context.Context, path string) PageWords {
	switch path {
	case "/":
		return PageWords{"Find hotels near you in Nigeria", "Find a hotel near you in Nigeria, get directions and book directly. Own a hotel? Get your own page and accept bookings."}
	case "/find":
		return PageWords{"Search hotels in Nigeria by town, price and distance", "Search by hotel, town or state. See photos, prices and how far each hotel is, and book directly."}
	case "/directory":
		return PageWords{"Hotels in Nigeria by state", "Find hotels in every state of Nigeria: addresses, phone numbers and the closest ones to you."}
	case "/for-hotels":
		w := PageWords{Title: "List your hotel and take online bookings in Nigeria", Desc: "Get a booking page for your hotel, take payments and run the front desk, even when the internet is down."}
		if b, err := s.control.BillingSettings(ctx); err == nil && b.FreeDays() > 0 {
			w.Desc += " " + freeWords(b.FreeDays()) + ", no card needed."
		}
		return w
	case "/questions":
		return PageWords{"Questions from hotel owners in Nigeria", "Short answers on price, bookings, getting paid, working without internet, and staying in control of your hotel."}
	case "/demo":
		return PageWords{"Hotel management and booking demo", "See the hotel page, front desk and owner's dashboard, with sample data. Made for hotels in Nigeria, and it works offline."}
	case "/contact":
		return PageWords{"Contact us", "Questions about a booking, your account or putting your hotel on " + Brand() + "? Call or send us a message."}
	}
	return PageWords{}
}

// dress puts the admin's words, tags and trackers on a page that is ready to
// be drawn. It comes after platformPolicy, whose policy it may widen.
func (s *Server) dress(w http.ResponseWriter, r *http.Request, d map[string]any) {
	set, path := s.site(), r.URL.Path
	d["Lite"], d["First"] = lite(r), firstPage(r)
	if own := set.Pages[path]; r.URL.RawQuery == "" || path == "/" {
		if own.Title != "" {
			d["Title"] = own.Title
		}
		if own.Desc != "" {
			d["Desc"] = own.Desc
		}
	}
	d["Share"] = s.sharePicture()
	if path == "/" && len(set.Verify) > 0 {
		tags := [][2]string{}
		for _, t := range verifyTags {
			if v := set.Verify[t[0]]; v != "" {
				tags = append(tags, [2]string{t[1], v})
			}
		}
		d["VerifyTags"] = tags
	}
	names := set.trackers()
	if len(names) == 0 {
		return
	}
	d["Trackers"] = listed(names)
	ads := map[string]any{"names": listed(names)}
	if trackable(r) && d["Private"] == nil {
		for k, v := range set.Track {
			ads[k] = v
		}
		websec.Widen(w, set.hosts())
	} else if path != "/privacy" { // the privacy page has the button to change one's mind
		return
	}
	b, _ := json.Marshal(ads)
	d["Ads"] = string(b)
}

// trackers names the companies in use, for the question and the privacy page.
func (v SiteSettings) trackers() (names []string) {
	if v.Track["ga"]+v.Track["gads"] != "" {
		names = append(names, "Google")
	}
	for _, x := range [][2]string{{"meta", "Facebook"}, {"tiktok", "TikTok"}, {"bing", "Microsoft"}} {
		if v.Track[x[0]] != "" {
			names = append(names, x[1])
		}
	}
	return names
}

// hosts are the addresses each company says its tracker needs.
func (v SiteSettings) hosts() websec.Outside {
	var o websec.Outside
	add := func(script, data, frame string) {
		o.Script += " " + script
		o.Data += " " + data
		o.Frame += " " + frame
	}
	if v.Track["ga"]+v.Track["gads"] != "" {
		add("https://www.googletagmanager.com", "https://www.googletagmanager.com https://*.google-analytics.com https://*.google.com https://*.google.com.ng https://*.g.doubleclick.net https://pagead2.googlesyndication.com", "https://www.googletagmanager.com")
	}
	if v.Track["gads"] != "" {
		add("https://www.googleadservices.com https://www.google.com", "https://www.googleadservices.com https://ad.doubleclick.net", "")
	}
	if v.Track["meta"] != "" {
		add("https://connect.facebook.net", "https://connect.facebook.net https://www.facebook.com", "")
	}
	if v.Track["tiktok"] != "" {
		add("https://analytics.tiktok.com", "https://analytics.tiktok.com https://*.tiktok.com https://*.tiktokw.us", "")
	}
	if v.Track["bing"] != "" {
		add("https://bat.bing.com", "https://bat.bing.com https://bat.bing.net", "")
	}
	return o
}

// trackable says a page may carry trackers: one for finding a hotel, whose
// address holds nobody's place, phone number or email.
func trackable(r *http.Request) bool {
	p := r.URL.Path
	if !(p == "/" || p == "/find" || p == "/for-hotels" || p == "/questions" || p == "/directory" || strings.HasPrefix(p, "/directory/") || strings.HasPrefix(p, "/hotels/")) {
		return false
	}
	q := r.URL.Query()
	return !q.Has("lat") && !q.Has("lng") && !private(q.Get("q"))
}

// private says words could be a phone number or an email.
func private(s string) bool {
	digits := 0
	for _, c := range s {
		if unicode.IsDigit(c) {
			digits++
		}
	}
	return digits >= 6 || strings.Contains(s, "@")
}

// ---- admin console ----

func (s *Server) siteRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /admin/api/site", s.adminMay("marketing", s.adminSite))
	m.HandleFunc("POST /admin/api/site", s.adminMay("marketing", s.adminSaveSite))
	m.HandleFunc("POST /admin/api/site/picture", s.adminMay("marketing", s.adminSharePicture))
	m.HandleFunc("DELETE /admin/api/site/picture", s.adminMay("marketing", s.adminSharePicture))
	m.HandleFunc("GET /share/{picture}", func(w http.ResponseWriter, r *http.Request) {
		now := s.site().Picture
		if now == "" || r.PathValue("picture") != now+".jpg" {
			http.NotFound(w, r)
			return
		}
		var b []byte
		if err := s.control.db.QueryRowContext(r.Context(), `SELECT picture FROM site_settings WHERE id = 1`).Scan(&b); err != nil || len(b) == 0 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Write(b)
	})
}

func (s *Server) adminSite(w http.ResponseWriter, r *http.Request, a Admin) {
	type page struct {
		Path string    `json:"path"`
		Name string    `json:"name"`
		Own  PageWords `json:"own"`
	}
	set, pages := s.site(), []page{}
	for _, p := range wordPages {
		if p[0] != "/directory" || guideOn() {
			pages = append(pages, page{p[0], p[1], s.ownWords(r.Context(), p[0])})
		}
	}
	for _, m := range []*map[string]string{&set.Verify, &set.Track, &set.Social} {
		if *m == nil {
			*m = map[string]string{}
		}
	}
	if set.Pages == nil {
		set.Pages = map[string]PageWords{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": set, "pages": pages, "brand": Brand(), "home": s.cfg.PublicURL, "picture": s.sharePicture(),
		"guide": guideOn(), "indexnow_server": os.Getenv("HMS_INDEXNOW") == "1"})
}

func (s *Server) adminSaveSite(w http.ResponseWriter, r *http.Request, a Admin) {
	var in SiteSettings
	if err := readJSON(w, r, &in, 32<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	s.siteSave.Lock()
	defer s.siteSave.Unlock()
	old := s.site()
	in.Picture = old.Picture // set on its own
	v, err := in.checked()
	if err == nil {
		err = s.control.saveSiteSettings(r.Context(), v)
	}
	if err == nil {
		err = s.loadSite(r.Context())
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	trackers := listed(v.trackers())
	if trackers == "" {
		trackers = "none"
	}
	s.control.RecordAdmin(r.Context(), a, "site_settings", 0, fmt.Sprintf("trackers: %s; pages with own words: %d; IndexNow: %t; name-only hotels kept from search engines: %t", trackers, len(v.Pages), v.IndexNow, v.KeepBare))
	s.adminSite(w, r, a)
}

// adminSharePicture keeps the picture shown when a link is shared, cut to the
// 1200 x 630 that Facebook, WhatsApp and X show. DELETE goes back to ours.
func (s *Server) adminSharePicture(w http.ResponseWriter, r *http.Request, a Admin) {
	var jpg []byte
	name := ""
	if r.Method == http.MethodPost {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			s.writeErr(w, bad("that picture is too large; use one under 8 MB"))
			return
		}
		img, err := imageutil.Decode(raw)
		if err != nil {
			if errors.Is(err, imageutil.ErrNotImage) {
				err = errors.New("that isn't a JPG or PNG picture")
			}
			s.writeErr(w, bad("%s", err.Error()))
			return
		}
		if b := img.Bounds(); b.Dx() < 600 || b.Dy() < 315 {
			s.writeErr(w, bad("that picture is too small; use one at least 1200 by 630"))
			return
		}
		jpg = imageutil.JPEG(imageutil.Fit(middle(img, 1200, 630), 1200, 630), 84)
		sum := sha256.Sum256(jpg)
		name = hex.EncodeToString(sum[:8])
	}
	s.siteSave.Lock()
	defer s.siteSave.Unlock()
	v := s.site()
	v.Picture = name
	b, _ := json.Marshal(v)
	_, err := s.control.db.ExecContext(r.Context(), `UPDATE site_settings SET settings = ?, picture = ?, updated_at = ? WHERE id = 1`, string(b), jpg, s.control.ts())
	if err == nil {
		err = s.loadSite(r.Context())
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.control.RecordAdmin(r.Context(), a, "share_picture", 0, map[bool]string{true: "changed", false: "back to ours"}[name != ""])
	s.adminSite(w, r, a)
}

// middle takes the middle of a picture in the shape w by h.
func middle(img image.Image, w, h int) image.Image {
	b := img.Bounds()
	cw, ch := b.Dx(), b.Dx()*h/w
	if ch > b.Dy() {
		cw, ch = b.Dy()*w/h, b.Dy()
	}
	out := image.NewRGBA(image.Rect(0, 0, cw, ch))
	draw.Draw(out, out.Bounds(), img, image.Pt(b.Min.X+(b.Dx()-cw)/2, b.Min.Y+(b.Dy()-ch)/2), draw.Src)
	return out
}
