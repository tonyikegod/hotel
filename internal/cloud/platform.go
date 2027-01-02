package cloud

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"hms/internal/guide"
	"hms/internal/staffapi"
	"hms/internal/websec"
)

//go:embed platform_web
var platform embed.FS
var platformPages = template.Must(template.Must(template.New("").Funcs(template.FuncMap{"naira": Naira, "brand": Brand, "year": func() int { return time.Now().In(lagos()).Year() }, "asset": asset, "dial": func(p string) string { return "0" + strings.TrimPrefix(p, "+234") }, "num": thousands, "place": place, "inc": func(i int) int { return i + 1 }, "dec": func(i int) int { return i - 1 }, "stateurl": stateURL, "townurl": townURL, "css": func() template.CSS { return pageCSS }, "wholecss": func() template.CSS { return wholeCSS }, "nearcss": func() template.CSS { return nearCSS }, "guideon": guideOn, "scene": scene, "scenealt": sceneAlt, "has": hasNames, "within": strings.Contains, "under": func(path any, dir string) bool {
	p, _ := path.(string)
	return p == dir || strings.HasPrefix(p, dir+"/")
}, "night": shortDay, "landmarks": func() []landmark { return landmarks }, "statename": stateName, "sharehotel": shareHotel, "day": day, "rich": rich, "shot": shotSize, "helplinks": helpLinks}).
		ParseFS(platform, "platform_web/*.html")).ParseFS(templatesFS, "templates/gallery.html")) // T67: the hotel pages' slideshow

// brandName is the platform's name as people see it: its domain (T65).
var brandName atomic.Value

// DefaultBrand is the platform's name when the server runs without a public
// domain (on a laptop or in tests).
const DefaultBrand = "ghms.ng"

// Brand is the platform's name in pages, SMS and emails: the domain the
// platform runs on, such as ghms.ng, so a new domain needs no code change.
func Brand() string {
	if b, _ := brandName.Load().(string); b != "" {
		return b
	}
	return DefaultBrand
}

// setBrand takes the brand from the platform's domain, unless the domain is
// a local one.
func setBrand(domain string) {
	if strings.Contains(domain, ".") && !strings.HasSuffix(domain, ".localhost") && net.ParseIP(domain) == nil &&
		!strings.HasSuffix(domain, ".example.com") && domain != "example.com" {
		brandName.Store(domain)
	}
}

func (s *Server) platformRoutes(m *http.ServeMux) {
	s.signupRoutes(m)
	s.directoryRoutes(m)
	s.featureRoutes(m)
	s.growthRoutes(m)
	m.HandleFunc("POST /contact/concierge", s.concierge)
	s.reviewRoutes(m)
	s.helpRoutes(m) // T188
	s.factRoutes(m) // T194
	for _, p := range []string{"/for-hotels", "/questions", "/demo", "/find", "/saved", "/contact", "/privacy", "/terms"} {
		m.HandleFunc("GET "+p, s.landing)
	}
	m.HandleFunc("GET /downloads", s.downloadsPage)
	m.HandleFunc("GET /compare", s.comparePage) // T191
	m.HandleFunc("GET /help", s.helpPage)       // T158
	m.HandleFunc("GET /help/{guide}", s.helpPage)
	m.Handle("GET /fonts/", keepFor(staffapi.Assets(), "public, max-age=31536000"))
	m.HandleFunc("GET /map/{version}/{z}/{x}/{y}", s.mapTile) // T75
	static := http.FileServerFS(platform)
	// Versioned copies (T72): the address changes with every build, so
	// browsers keep these files for a year and never ask again.
	m.HandleFunc("GET /platform_web/v/{build}/{file...}", func(w http.ResponseWriter, r *http.Request) {
		file := r.PathValue("file")
		if strings.HasSuffix(file, ".html") || file == "" || strings.HasSuffix(file, "/") {
			http.NotFound(w, r)
			return
		}
		keep := "public, max-age=31536000, immutable"
		if r.PathValue("build") != assetBuild { // a page from before an update
			keep = "no-cache"
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path, r2.URL.RawPath = "/platform_web/"+file, ""
		if b := scriptBundles[file]; b != nil {
			w.Header().Set("Cache-Control", keep)
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Write(b)
			return
		}
		keepFor(static, keep).ServeHTTP(w, r2)
	})
	m.HandleFunc("GET /platform_web/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".html") || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		keepFor(static, "public, max-age=3600").ServeHTTP(w, r)
	})
	for path, file := range map[string]string{"/manifest.webmanifest": "manifest.webmanifest", "/sw.js": "sw.js", "/platform_web/offline.html": "offline.html"} {
		b, _ := platform.ReadFile("platform_web/" + file)
		text := strings.ReplaceAll(string(b), "BUILD_ID", assetBuild)
		kind := map[string]string{"sw.js": "text/javascript", "manifest.webmanifest": "application/manifest+json", "offline.html": "text/html; charset=utf-8"}[file]
		m.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			platformPolicy(w)
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("Content-Type", kind)
			fmt.Fprint(w, text)
		})
	}
}

// assetBuild names this build's platform files: a hash of all of them.
var assetBuild = func() string {
	h := sha256.New()
	fs.WalkDir(platform, ".", func(p string, d fs.DirEntry, e error) error {
		if e == nil && !d.IsDir() {
			b, _ := platform.ReadFile(p)
			h.Write(b)
		}
		return e
	})
	return fmt.Sprintf("%x", h.Sum(nil)[:8])
}()

// pageCSS is the home page's part of the stylesheet, without its comments,
// written into the page itself so a first visit needs one trip to the server
// before it shows, not two.
var pageCSS = smallCSS("app.css", "/*-- the home page stops here")

// wholeCSS and nearCSS are the stylesheets in full, for the first page of a
// visit (T249). Somebody who comes from Google to a town or a hotel waits for
// one trip to the server before the page shows, like on the home page; the
// offline helper then keeps the files, and every later page asks for none.
var wholeCSS, nearCSS = smallCSS("app.css", ""), smallCSS("near.css", "")

// firstPage says whether the browser itself says that somebody comes from
// another site, or from no page at all (a link in WhatsApp), without this
// site's offline helper: then its files aren't here yet. Anybody else gets the
// page as before.
func firstPage(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	return r.Header.Get("Sec-Fetch-Mode") == "navigate" && (site == "cross-site" || site == "none") && r.Header.Get("Service-Worker-Navigation-Preload") == ""
}

func smallCSS(file, until string) template.CSS {
	b, _ := platform.ReadFile("platform_web/" + file)
	if until != "" {
		b, _, _ = bytes.Cut(b, []byte(until))
	}
	b = regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAll(b, nil)
	return template.CSS(regexp.MustCompile(`\n\s*`).ReplaceAll(b, nil))
}

// scriptBundles keeps one request per map type and ships the stay picker
// with nearby search without adding another request to the landing page.
var scriptBundles = func() map[string][]byte {
	join := func(names ...string) []byte {
		var out []byte
		for _, n := range names {
			b, _ := platform.ReadFile("platform_web/" + n)
			b, _, _ = bytes.Cut(b, []byte("\n//# sourceMappingURL"))
			out = append(append(out, b...), "\n;\n"...)
		}
		return out
	}
	return map[string][]byte{
		"near.js":        join("near.js", "trip.js"),
		"map-own.js":     join("leaflet.js", "protomaps-leaflet.js", "map.js"),
		"map-outside.js": join("leaflet.js", "map.js"),
	}
}()

// asset is the versioned address of a platform file.
func asset(file string) string { return "/platform_web/v/" + assetBuild + "/" + file }

// keepFor sets how long browsers may keep a file that is found.
func keepFor(h http.Handler, value string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(&keepWriter{ResponseWriter: w, value: value}, r)
	})
}

type keepWriter struct {
	http.ResponseWriter
	value string
	done  bool
}

func (k *keepWriter) WriteHeader(status int) {
	if !k.done {
		k.done = true
		if status < 400 {
			k.Header().Set("Cache-Control", k.value)
		} else {
			k.Header().Set("Cache-Control", "no-store")
		}
	}
	k.ResponseWriter.WriteHeader(status)
}

func (k *keepWriter) Write(b []byte) (int, error) {
	if !k.done {
		k.WriteHeader(http.StatusOK)
	}
	return k.ResponseWriter.Write(b)
}

// sendPage sends a public page with a fingerprint of its content. A browser
// that has the same page is told so (304) instead of downloading it again;
// it always asks first, so a hotel that stops taking bookings shows at once.
func sendPage(w http.ResponseWriter, r *http.Request, body []byte) {
	tag := fmt.Sprintf(`W/"%x"`, sha256.Sum256(body))[:21] + `"`
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", tag)
	if r.Header.Get("If-None-Match") == "" {
		w.Write(body)
		return
	}
	for _, have := range strings.Split(r.Header.Get("If-None-Match"), ",") {
		// Caddy adds "-gzip" or "-zstd" inside the quotes when it compresses.
		have = strings.TrimPrefix(strings.TrimSpace(have), "W/")
		have = strings.NewReplacer(`-gzip"`, `"`, `-zstd"`, `"`).Replace(have)
		if have == strings.TrimPrefix(tag, "W/") {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Write(body)
}

func platformPolicy(w http.ResponseWriter) string {
	tile := os.Getenv("HMS_MAP_TILE_URL")
	u, e := url.Parse(tile)
	if e != nil || u.Scheme != "https" || u.Host == "" || strings.ContainsAny(u.Host, ";' ") {
		tile = "https://tile.openstreetmap.org/{z}/{x}/{y}.png"
		u, _ = url.Parse(tile)
	}
	websec.Platform(w, "https://"+u.Host)
	w.Header().Set("Cache-Control", "no-store")
	return tile
}

// contactDetails is what the Contact page shows (T70), from the VPS settings
// HMS_CONTACT_COMPANY, _PHONE, _WHATSAPP, _EMAIL, _ADDRESS and _HOURS. Any left
// empty is left out.
func contactDetails() map[string]string {
	c := map[string]string{}
	for _, k := range []string{"company", "phone", "whatsapp", "email", "address", "hours"} {
		if v := strings.TrimSpace(os.Getenv("HMS_CONTACT_" + strings.ToUpper(k))); v != "" {
			c[k] = v
		}
	}
	if p := mobile(c["phone"]); p != "" { // digits to dial: 0803..., as Nigerians write it
		c["phone_dial"] = "0" + strings.TrimPrefix(p, "+234")
	} else if c["phone"] != "" {
		c["phone_dial"] = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(c["phone"])
	}
	if wa := mobile(c["whatsapp"]); wa != "" {
		c["whatsapp_link"] = "https://wa.me/" + strings.TrimPrefix(wa, "+")
	}
	return c
}

func (s *Server) landing(w http.ResponseWriter, r *http.Request) {
	d := map[string]any{"Title": "", "Path": r.URL.Path, "Canonical": s.cfg.PublicURL + r.URL.EscapedPath(), "Tile": platformPolicy(w), "Credit": os.Getenv("HMS_MAP_ATTRIBUTION"), "Routing": routeURL() != "", "Own": s.ourMap(), "Guide": guideOn()}
	if r.URL.Path == "/for-hotels" || r.URL.Path == "/demo" {
		d["Checks"] = s.signupChecks(r.Context())
	}
	if r.URL.Path == "/for-hotels" || r.URL.Path == "/questions" {
		if e := s.addQuestions(r, d); e != nil {
			s.writeErr(w, e)
			return
		}
	}
	if r.URL.Path == "/" {
		var open int // T137: the jobs band's count
		s.jobRow(r.Context(), `SELECT count(*) FROM job_ads a JOIN tenants t ON t.id=a.tenant_id LEFT JOIN listings l ON l.tenant_id=t.id WHERE `+liveJob, vals{"today": s.today()}).Scan(&open)
		d["JobsOpen"] = open
		b, e := s.control.BillingSettings(r.Context())
		if e != nil {
			s.writeErr(w, e)
			return
		}
		d["Free"], d["Tiles"] = freeWords(b.FreeDays()), firstPlaces
	}
	own := s.ownWords(r.Context(), r.URL.Path)
	if d["Title"] = own.Title; own.Title == "" {
		d["Title"] = Brand()
	}
	if own.Desc != "" && r.URL.Path != "/" {
		d["Desc"] = own.Desc
	}
	// Set by near.js on a phone that lets us see its location (a yes, never a
	// place), so the page leaves room for the nearest hotel from the start.
	if c, e := r.Cookie("near"); e == nil && c.Value == "1" {
		d["Here"] = true
	}
	switch r.URL.Path {
	case "/saved": // kept on the phone: nothing for a search engine
		d["Title"], d["NoIndex"] = "Saved hotels", true
	case "/contact": // T70
		d["Contact"] = contactDetails()
		d["Concierge"], d["ConciergeStates"] = conciergeView{}, guide.States
	case "/questions":
		d["Title"], d["Desc"] = "Frequently asked questions", "Answers about booking hotels, payments, hotel management, jobs, privacy and support."
	case "/privacy": // T71
		d["Title"], d["Contact"], d["Desc"] = "Privacy policy", contactDetails(), "What "+Brand()+" keeps about guests and hotels, why, and how to ask us to delete it."
	case "/terms":
		d["Title"], d["Contact"], d["Desc"] = "Terms of use", contactDetails(), "The terms for guests and hotels that use "+Brand()+"."
	}
	if !s.directoryPage(w, r, d) {
		return
	}
	// The page's own schema.org data (T107), on its first page only: later
	// pages keep just their list.
	parts, _ := d["SchemaParts"].([]map[string]any)
	if d["NoIndex"] != true && r.URL.Query().Get("page") == "" {
		parts = append(parts, s.pageSchema(r.URL.Path, d)...)
	}
	if len(parts) > 0 {
		d["Schema"] = graph(parts...)
	}
	s.dress(w, r, d)
	s.visited(r, map[string]string{"/": "Home", "/find": "Search", "/for-hotels": "List your hotel", "/questions": "Questions", "/demo": "Demo", "/saved": "Saved hotels", "/contact": "Contact"}[r.URL.Path])
	page := pageBuffers.Get().(*bytes.Buffer)
	defer releasePage(page)
	if e := platformPages.ExecuteTemplate(page, "index.html", d); e != nil {
		s.writeErr(w, e)
		return
	}
	sendPage(w, r, page.Bytes())
}

// downloadsPage uses the same verified installer as the owner dashboard. It
// never contacts the release host synchronously or advertises an unverified file.
func (s *Server) downloadsPage(w http.ResponseWriter, r *http.Request) {
	f, ready := s.setupReady()
	d := map[string]any{
		"Title":        "Downloads",
		"Path":         "/downloads",
		"Canonical":    strings.TrimRight(s.cfg.PublicURL, "/") + "/downloads",
		"Desc":         "Download the GHMS Windows installer and set up your hotel computer.",
		"SetupReady":   ready,
		"SetupVersion": f.Version,
		"SetupSize":    fmt.Sprintf("%.1f MB", float64(f.Size)/(1024*1024)),
		"SetupURL":     setupAddress,
	}
	platformPolicy(w)
	page := pageBuffers.Get().(*bytes.Buffer)
	defer releasePage(page)
	if e := platformPages.ExecuteTemplate(page, "index.html", d); e != nil {
		s.writeErr(w, e)
		return
	}
	sendPage(w, r, page.Bytes())
}

// Reuse only scratch capacity. No response, availability or identity is cached.
var pageBuffers = sync.Pool{New: func() any { return new(bytes.Buffer) }}

func releasePage(page *bytes.Buffer) {
	if page.Cap() <= 128<<10 {
		clear(page.Bytes())
		page.Reset()
		pageBuffers.Put(page)
	}
}
