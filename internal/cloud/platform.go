package cloud

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"hms/internal/staffapi"
	"hms/internal/websec"
	"html/template"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

//go:embed platform_web
var platform embed.FS
var platformPages = template.Must(template.Must(template.New("").Funcs(template.FuncMap{"naira": Naira, "brand": Brand, "year": func() int { return time.Now().In(lagos()).Year() }}).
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
	s.reviewRoutes(m)
	for _, p := range []string{"/for-hotels", "/find", "/saved", "/contact", "/privacy", "/terms"} {
		m.HandleFunc("GET "+p, s.landing)
	}
	m.Handle("GET /fonts/", staffapi.Assets())
	static := http.FileServerFS(platform)
	m.HandleFunc("GET /platform_web/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/platform_web/offline.html" {
			platformPolicy(w)
		} else if strings.HasSuffix(r.URL.Path, ".html") || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		static.ServeHTTP(w, r)
	})
	h := sha256.New()
	fs.WalkDir(platform, ".", func(p string, d fs.DirEntry, e error) error {
		if e == nil && !d.IsDir() {
			b, _ := platform.ReadFile(p)
			h.Write(b)
		}
		return e
	})
	for _, p := range []string{"manifest.webmanifest", "sw.js"} {
		b, _ := platform.ReadFile("platform_web/" + p)
		m.HandleFunc("GET /"+p, func(w http.ResponseWriter, r *http.Request) {
			platformPolicy(w)
			w.Header().Set("Content-Type", map[string]string{"sw.js": "text/javascript", "manifest.webmanifest": "application/manifest+json"}[p])
			fmt.Fprint(w, strings.ReplaceAll(string(b), "BUILD_ID", fmt.Sprintf("%x", h.Sum(nil)[:8])))
		})
	}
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
	d := map[string]any{"Title": "Find a hotel near you", "Path": r.URL.Path, "Canonical": s.cfg.PublicURL + r.URL.EscapedPath(), "Tile": platformPolicy(w), "Credit": os.Getenv("HMS_MAP_ATTRIBUTION")}
	if r.URL.Path == "/for-hotels" {
		b, e := s.control.BillingSettings(r.Context())
		if e != nil {
			s.writeErr(w, e)
			return
		}
		d["Billing"] = b
		d["Title"] = "Hotel management for Nigerian hotels"
	}
	switch r.URL.Path {
	case "/contact": // T70
		d["Title"], d["Contact"] = "Contact us", contactDetails()
	case "/privacy": // T71
		d["Title"], d["Contact"] = "Privacy policy", contactDetails()
	case "/terms":
		d["Title"], d["Contact"] = "Terms of use", contactDetails()
	}
	if !s.directoryPage(w, r, d) {
		return
	}
	if e := platformPages.ExecuteTemplate(w, "index.html", d); e != nil {
		s.log.Error("platform page", "err", e)
	}
}
