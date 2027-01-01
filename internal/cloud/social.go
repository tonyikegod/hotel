package cloud

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// The hotel's own social pages (T239): set by the owner under Settings, shown
// on the hotel's page and given to search engines as "sameAs". WhatsApp is not
// here: it has its own number and button on the page.

// socialSite is one network. Name typed alone goes after Prefix.
type socialSite struct {
	Key, Name, Prefix, Hint string
	Hosts                   []string // with or without "www."
}

var socialSites = []socialSite{
	{"facebook", "Facebook", "https://www.facebook.com/", "facebook.com/yourhotel", []string{"facebook.com", "m.facebook.com", "web.facebook.com", "fb.com", "fb.me"}},
	{"instagram", "Instagram", "https://www.instagram.com/", "@yourhotel", []string{"instagram.com"}},
	{"x", "X (Twitter)", "https://x.com/", "@yourhotel", []string{"x.com", "twitter.com", "mobile.twitter.com"}},
	{"tiktok", "TikTok", "https://www.tiktok.com/@", "@yourhotel", []string{"tiktok.com", "vm.tiktok.com", "vt.tiktok.com"}},
	{"youtube", "YouTube", "https://www.youtube.com/@", "@yourhotel", []string{"youtube.com", "m.youtube.com"}},
	{"linkedin", "LinkedIn", "https://www.linkedin.com/company/", "linkedin.com/company/yourhotel", []string{"linkedin.com", "ng.linkedin.com"}},
	{"threads", "Threads", "https://www.threads.com/@", "@yourhotel", []string{"threads.com", "threads.net"}},
	{"snapchat", "Snapchat", "https://www.snapchat.com/add/", "yourhotel", []string{"snapchat.com"}},
	{"pinterest", "Pinterest", "https://www.pinterest.com/", "yourhotel", []string{"pinterest.com", "pin.it"}},
	{"telegram", "Telegram", "https://t.me/", "t.me/yourhotel", []string{"t.me", "telegram.me"}},
}

var socialName = regexp.MustCompile(`^@?[A-Za-z0-9._-]{2,60}$`)

// link is the full address for what an owner typed: a name, "@name", or a
// link copied from the app. Only the network's own address is taken, so a
// button that says Facebook can lead nowhere else.
func (n socialSite) link(typed string) (string, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return "", nil
	}
	wrong := bad("%s: type your page's name, or paste its full link, for example %s", n.Name, n.Hint)
	bare := strings.TrimPrefix(strings.ToLower(typed), "www.")
	if socialName.MatchString(typed) && !slices.Contains(n.Hosts, bare) {
		return n.Prefix + strings.TrimPrefix(typed, "@"), nil
	}
	if !strings.Contains(typed, "://") {
		typed = "https://" + typed
	}
	u, err := url.Parse(typed)
	if err != nil || len(typed) > 300 || u.Scheme != "https" && u.Scheme != "http" || u.User != nil || u.Port() != "" || strings.Trim(u.Path, "/") == "" {
		return "", wrong
	}
	host := strings.ToLower(u.Hostname())
	if !slices.Contains(n.Hosts, strings.TrimPrefix(host, "www.")) {
		return "", wrong
	}
	out := url.URL{Scheme: "https", Host: host, Path: u.Path}
	if id := u.Query().Get("id"); n.Key == "facebook" && id != "" { // profile.php?id=…; the rest only tracks who shared it
		out.RawQuery = url.Values{"id": {id}}.Encode()
	}
	if out.Path == "/profile.php" && out.RawQuery == "" {
		return "", wrong
	}
	return out.String(), nil
}

// socialLink is one button on the hotel's page.
type socialLink struct{ Key, Name, URL string }

// socialLinks is the page's buttons, in our order. Each address is checked
// again: nothing but the network's own ever reaches a guest.
func socialLinks(saved map[string]string) (out []socialLink) {
	for _, n := range socialSites {
		if u, err := n.link(saved[n.Key]); err == nil && u != "" {
			out = append(out, socialLink{n.Key, n.Name, u})
		}
	}
	return out
}

func (c *Control) saveSocial(ctx context.Context, tenantID int64, links map[string]string) error {
	b, err := json.Marshal(links)
	if err != nil {
		return err
	}
	_, err = c.db.ExecContext(ctx, `INSERT INTO public_pages (tenant_id, social, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(tenant_id) DO UPDATE SET social = excluded.social, updated_at = excluded.updated_at`, tenantID, string(b), c.ts())
	return err
}

// ownerSocial shows and saves the links: GET and POST /owner/api/social.
func (s *Server) ownerSocial(w http.ResponseWriter, r *http.Request, t Tenant) {
	if r.Method == http.MethodPost {
		var in struct {
			Links map[string]string `json:"links"`
		}
		if err := readJSON(w, r, &in, 8<<10); err != nil {
			s.writeErr(w, err)
			return
		}
		links := map[string]string{}
		for _, n := range socialSites { // one we don't know is left out
			u, err := n.link(in.Links[n.Key])
			if err != nil {
				s.writeErr(w, err)
				return
			}
			if u != "" {
				links[n.Key] = u
			}
		}
		if err := s.control.saveSocial(r.Context(), t.ID, links); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	p, err := s.control.PublicPage(r.Context(), t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	type row struct {
		Key  string `json:"key"`
		Name string `json:"name"`
		Hint string `json:"hint"`
		Link string `json:"link"`
		Icon string `json:"icon"`
	}
	rows := []row{}
	for _, n := range socialSites {
		rows = append(rows, row{n.Key, n.Name, n.Hint, p.Social[n.Key], pageIcons[n.Key]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": s.HotelURL(t.Slug), "networks": rows})
}
