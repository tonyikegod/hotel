package cloud

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"hms/internal/guide"
)

// What search engines and link previews are told (T78). Every sentence is
// made from what we hold, so no page promises something it doesn't have.

// place is a state as people search for it: nobody looks for hotels in "FCT".
func place(state string) string {
	if state == "FCT" {
		return "Abuja (FCT)"
	}
	return state
}

func stateURL(state string) string      { return "/directory/" + url.PathEscape(state) }
func townURL(state, town string) string { return stateURL(state) + "/" + url.PathEscape(town) }

func hotelsN(n int) string {
	if n == 1 {
		return "1 hotel"
	}
	return thousands(n) + " hotels"
}

func listed(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// intro is the sentence under a state's or town's heading: "1,843 hotels in
// Lagos, 1,204 with a phone number. Many are in Ikeja, Lekki and Yaba."
func intro(f guide.Facts, where string) string {
	if f.N == 0 {
		return ""
	}
	s := hotelsN(f.N) + " in " + where
	if f.Phones == f.N && f.N > 1 {
		s += ", all with a phone number"
	} else if f.Phones > 0 && f.N > 1 {
		s += ", " + thousands(f.Phones) + " with a phone number"
	}
	s += "."
	var top []string
	for _, t := range f.Towns {
		if len(top) < 3 && t.N >= guide.TownPage && !strings.EqualFold(t.Name, f.Name) {
			top = append(top, t.Name)
		}
	}
	if len(top) > 1 {
		s += " Many are in " + listed(top) + "."
	}
	return s
}

// facilityURL is the list of a place's hotels with one facility.
func facilityURL(path string, f guide.Facility) string {
	return pageURL(path, url.Values{"has": {f.Key}}, 1)
}

// facilityLink is such a list, as a link with how many it holds.
type facilityLink struct {
	Name, URL string
	N         int
}

func facilityLinks(f guide.Facts, path string) (out []facilityLink) {
	for i, x := range guide.Facilities {
		if f.Lists(i) {
			out = append(out, facilityLink{x.Name, facilityURL(path, x), f.Has[i]})
		}
	}
	return out
}

// placeAnswers are what guests ask about a place, answered with our own
// numbers. A question we can't answer isn't asked.
func placeAnswers(f guide.Facts, where string, bookable bool) (out []Question) {
	if f.N < guide.TownPage {
		return nil
	}
	var top []string
	for _, t := range f.Towns {
		if len(top) < 5 && t.N >= guide.TownPage && !strings.EqualFold(t.Name, f.Name) {
			top = append(top, t.Name+" ("+thousands(t.N)+")")
		}
	}
	if len(top) > 1 {
		out = append(out, Question{Q: "Which parts of " + where + " have the most hotels?", A: "Of the hotels we list: " + listed(top) + "."})
	}
	var has []string
	lists := facilityLinks(f, "") // these already say it, as links
	for i, x := range guide.Facilities {
		if f.Has[i] > 0 && len(has) < 5 && len(lists) == 0 {
			has = append(has, x.With()+" ("+thousands(f.Has[i])+")")
		}
	}
	if len(has) > 0 {
		out = append(out, Question{Q: "What do hotels in " + where + " have?", A: "Other listings mention " + listed(has) + ". Please confirm with the hotel before you go."})
	}
	a := "Most hotels here are listed so you can find and contact them. "
	if bookable {
		a = "Yes, those under “Book online”. The others are listed so you can find and contact them. "
	}
	if f.Phones == 1 {
		a += "1 has a phone number you can call."
	} else if f.Phones > 1 {
		a += thousands(f.Phones) + " have a phone number you can call."
	} else {
		a += "Open a hotel to see its address."
	}
	return append(out, Question{Q: "Can I book a hotel in " + where + " here?", A: a})
}

// hotelAbout is a few plain sentences about a listed hotel, only from what
// we hold: nothing for one we know only by name and town.
func hotelAbout(h guide.Detail) string {
	var more []string
	if len(h.Has) > 0 {
		var has []string
		for _, x := range guide.Facilities {
			if slices.Contains(h.Has, x.Name) {
				has = append(has, x.With())
			}
		}
		more = append(more, "Other listings say it has "+listed(has)+".")
	}
	if len(h.Landmarks) > 0 && !h.Roughly {
		l := h.Landmarks[0]
		more = append(more, "It is "+l.Far()+" from "+l.Name+", in a straight line.")
	}
	if len(more) == 0 {
		return ""
	}
	where := place(h.State)
	if h.City != "" && !strings.EqualFold(h.City, h.State) {
		where = h.City + ", " + where
	}
	return h.Name + " is a hotel in " + where + ". " + strings.Join(more, " ")
}

// hotelWords is the title and description of a listed hotel's page. They name
// only what the page has.
func hotelWords(h guide.Detail, twin bool) (title, desc string) {
	title = h.Name
	// Two hotels of one name in one town (a chain's branches): the street
	// tells them apart (T157).
	if street, _, _ := strings.Cut(h.Address, ","); twin && strings.TrimSpace(street) != "" && !strings.EqualFold(strings.TrimSpace(street), h.City) {
		title += ", " + strings.TrimSpace(street)
	}
	for i, p := range []string{h.City, place(h.State)} {
		// The state goes when the title is long already and the town says
		// where (T157): Google shows about 60 characters.
		if i == 1 && h.City != "" && len([]rune(title+", "+p)) > 60 {
			break
		}
		if p != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(p)) {
			title += ", " + p
		}
	}
	var has []string
	if h.Phone != "" {
		has = append(has, "phone")
	}
	if h.Address != "" {
		has = append(has, "address")
	}
	if len(h.Photos) > 0 {
		has = append(has, "photos")
	}
	if h.Lat != 0 && len(has) < 3 {
		has = append(has, "map")
	}
	// Google shows about 60 characters, and " · ghms.ng" follows, so the
	// list of what the page has comes only when it fits (T154): the name and
	// the place always come first.
	if len(has) > 0 && len([]rune(title+": "+listed(has))) <= 55 {
		title += ": " + listed(has)
	}
	desc = h.Name + " is at " + h.Where() + "."
	if h.Address == "" {
		desc = h.Name + " is a hotel in " + h.Where() + "."
	}
	if h.Phone != "" {
		desc += " Call 0" + strings.TrimPrefix(h.Phone, "+234") + "."
	}
	if h.Phone == "" && len(h.Has) > 0 {
		desc += " Other listings mention " + listed(h.Has[:min(3, len(h.Has))]) + "."
	}
	var see []string
	if len(h.Photos) > 0 {
		see = append(see, "photos")
	}
	if len(h.RoomNames) > 0 {
		see = append(see, "kinds of room")
	}
	if h.Lat != 0 {
		see = append(see, "directions")
	}
	if len(see) > 0 {
		desc += " See " + listed(see) + "."
	}
	if h.Phone != "" {
		desc += " Contact the hotel directly to book."
	}
	return title, desc
}

// sharePicture shows in WhatsApp, Facebook and X when a page has no photo.
const sharePicture = "/platform_web/share.jpg"

type crumb struct{ Name, URL string }

// trail is the path to a page, for the page and for search engines.
func (s *Server) trail(crumbs ...crumb) map[string]any {
	items := make([]any, len(crumbs))
	for i, c := range crumbs {
		items[i] = map[string]any{"@type": "ListItem", "position": i + 1, "name": c.Name, "item": s.cfg.PublicURL + c.URL}
	}
	return map[string]any{"@type": "BreadcrumbList", "itemListElement": items}
}

func itemList(links []string) map[string]any {
	items := make([]any, len(links))
	for i, l := range links {
		items[i] = map[string]any{"@type": "ListItem", "position": i + 1, "url": l}
	}
	return map[string]any{"@type": "ItemList", "itemListElement": items}
}

func graph(parts ...map[string]any) template.JS {
	b, _ := json.Marshal(map[string]any{"@context": "https://schema.org", "@graph": parts})
	return template.JS(b)
}

// pageSchema says what kind of page this is, for search engines (T107):
// every public page names itself, its place under the home page and the
// site it belongs to. The questions page lists its questions and answers
// exactly as shown, and the contact page says who to contact. Nothing is
// added that the page doesn't show.
func (s *Server) pageSchema(path string, d map[string]any) []map[string]any {
	names := map[string]string{"/find": "Find a hotel", "/for-hotels": "List your hotel", "/questions": "Questions",
		"/demo": "Demo", "/contact": "Contact us", "/privacy": "Privacy policy", "/terms": "Terms of use"}
	name, ok := names[path]
	if !ok {
		return nil
	}
	home, here := s.cfg.PublicURL+"/", s.cfg.PublicURL+path
	title, _ := d["Title"].(string)
	if title == "" {
		title = name
	}
	// Kept short (the page's description is already in its head, and the
	// site itself is described on the home page): lists must stay small.
	page := map[string]any{"@type": "WebPage", "@id": here + "#page", "url": here, "name": title, "isPartOf": map[string]any{"@id": home + "#site"}}
	out := []map[string]any{page, s.trail(crumb{"Home", "/"}, crumb{name, path})}
	page["breadcrumb"] = map[string]any{"@id": here + "#trail"}
	out[1]["@id"] = here + "#trail"
	switch path {
	case "/questions":
		page["@type"] = "FAQPage"
		var qs []any
		groups, _ := d["Questions"].([]QuestionGroup)
		for _, g := range groups {
			for _, q := range g.List {
				qs = append(qs, map[string]any{"@type": "Question", "name": q.Q,
					"acceptedAnswer": map[string]any{"@type": "Answer", "text": q.A}})
			}
		}
		if len(qs) > 0 {
			page["mainEntity"] = qs
		}
	case "/contact":
		page["@type"] = "ContactPage"
		who := s.whoWeAre()
		page["about"] = map[string]any{"@id": home + "#us"}
		out = append(out, who[0])
	case "/for-hotels", "/demo":
		page["about"] = map[string]any{"@type": "SoftwareApplication", "name": Brand() + " hotel management", "applicationCategory": "BusinessApplication",
			"operatingSystem": "Windows, Linux, Android, iOS (web browser)", "url": s.cfg.PublicURL + "/for-hotels"}
	}
	return out
}

// whoWeAre names the site and who runs it, for the home page.
func (s *Server) whoWeAre() []map[string]any {
	home := s.cfg.PublicURL + "/"
	org := map[string]any{"@type": "Organization", "@id": home + "#us", "name": Brand(), "url": home, "logo": s.cfg.PublicURL + "/platform_web/512.png"}
	c := contactDetails()
	if c["company"] != "" {
		org["legalName"] = c["company"]
	}
	var pages []string // our own pages elsewhere, so they are known to be us
	for _, k := range []string{"facebook", "instagram", "tiktok", "x", "youtube", "linkedin"} {
		if v := s.site().Social[k]; v != "" {
			pages = append(pages, v)
		}
	}
	if len(pages) > 0 {
		org["sameAs"] = pages
	}
	if c["phone"] != "" {
		org["contactPoint"] = map[string]any{"@type": "ContactPoint", "contactType": "customer service", "telephone": c["phone"], "areaServed": "NG"}
	}
	return []map[string]any{org, {"@type": "WebSite", "@id": home + "#site", "name": Brand(), "url": home, "inLanguage": "en-NG", "publisher": map[string]any{"@id": home + "#us"}}}
}

// joinedIn is the hotels in a state, or a town of it, that take bookings.
func (s *Server) joinedIn(state, town string) (out []listing) {
	for _, h := range s.current() {
		if h.State == state && (town == "" || strings.EqualFold(town, h.City) || strings.EqualFold(town, h.Area)) {
			out = append(out, h)
		}
	}
	return out
}

// guideTwin is the guide's page for the same place as /hotels/{state}/{city},
// when it has one. Two pages about one place would compete with each other,
// so search engines are sent to the fuller one, which shows both kinds of hotel.
func (s *Server) guideTwin(ctx context.Context, state, city string) string {
	if !guideOn() {
		return ""
	}
	facts, err := s.guide.Facts(ctx)
	if err != nil || facts[state].N == 0 {
		return ""
	}
	if city == "" || city == state || state == "FCT" && city == "Abuja" {
		return stateURL(state)
	}
	if t, ok := facts[state].Town(city); ok && t.Own(state) {
		return townURL(state, t.Name)
	}
	return ""
}

// ---- site maps ----

type siteMap struct{ bytes.Buffer }

func newSiteMap() *siteMap {
	m := &siteMap{}
	m.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:image="http://www.google.com/schemas/sitemap-image/1.1">`)
	return m
}

// add lists a page. updated is left out when we don't truly know it: search
// engines stop trusting dates that are wrong.
func (m *siteMap) add(address, updated string, images ...string) {
	fmt.Fprintf(m, "<url><loc>%s</loc>", html.EscapeString(address))
	if updated != "" {
		fmt.Fprintf(m, "<lastmod>%s</lastmod>", html.EscapeString(updated))
	}
	for _, image := range images {
		if image == "" {
			continue
		}
		fmt.Fprintf(m, "<image:image><image:loc>%s</image:loc></image:image>", html.EscapeString(image))
	}
	m.WriteString("</url>")
}

func (m *siteMap) send(w http.ResponseWriter) {
	m.WriteString("</urlset>")
	sendXML(w, m.Bytes())
}

func sendXML(w http.ResponseWriter, b []byte) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Write(b)
}

// sitemapMain is /sitemap.xml. With the guide on it points to the other maps,
// so one address is all a search engine ever needs.
func (s *Server) sitemapMain(w http.ResponseWriter, r *http.Request) {
	if !guideOn() {
		s.sitemapPages(w, r)
		return
	}
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	one := func(path, updated string) {
		if updated != "" {
			updated = "<lastmod>" + html.EscapeString(updated) + "</lastmod>"
		}
		fmt.Fprintf(&b, "<sitemap><loc>%s</loc>%s</sitemap>", s.cfg.PublicURL+path, updated)
	}
	one("/sitemap-pages.xml", "") // jobs and hotels that joined: no one true date
	dates := s.guide.PartDates(r.Context())
	for i := 0; i < max(1, s.guide.Parts(r.Context())); i++ {
		one(fmt.Sprintf("/sitemap-directory/%d.xml", i), dates[i])
	}
	b.WriteString("</sitemapindex>")
	sendXML(w, b.Bytes())
}

// sitemapPages is our own pages, the hotels that take bookings and the places
// that have any. Places with none are left out: an empty page helps nobody.
func (s *Server) sitemapPages(w http.ResponseWriter, r *http.Request) {
	m := newSiteMap()
	for _, p := range []string{"/", "/find", "/for-hotels", "/questions", "/demo", "/contact", "/privacy", "/terms"} {
		m.add(s.cfg.PublicURL+p, "", "")
	}
	for _, p := range helpPaths() { // T158
		m.add(s.cfg.PublicURL+p, "", "")
	}
	// Hotel jobs (T137): the list and every open advert.
	m.add(s.cfg.PublicURL+"/jobs", "", "")
	if rows, err := s.jobRows(r.Context(), `SELECT `+jobCols+` FROM job_ads a JOIN tenants t ON t.id=a.tenant_id LEFT JOIN listings l ON l.tenant_id=t.id WHERE `+liveJob+` ORDER BY a.id LIMIT 5000`, vals{"today": s.today()}); err == nil {
		for rows.Next() {
			if a, err := s.scanJob(rows); err == nil {
				m.add(s.cfg.PublicURL+a.URL(), a.UpdatedAt, "")
			}
		}
		rows.Close()
	}
	s.directory.RLock()
	list := s.directory.list
	s.directory.RUnlock()
	seen := map[string]bool{}
	listed := map[string]bool{}
	for _, h := range list {
		listed[h.Link] = true
	}
	// Every registered hotel's own page, also one not yet in the directory
	// (no rooms or prices yet), so a new hotel is found early (T136).
	if rows, err := s.control.db.QueryContext(r.Context(), `SELECT t.slug,max(t.created_at,coalesce(l.refreshed_at,'')) FROM tenants t LEFT JOIN listings l ON l.tenant_id=t.id WHERE `+publicHotel+` ORDER BY t.id`); err == nil {
		for rows.Next() {
			var slug, mod string
			if rows.Scan(&slug, &mod) == nil && !listed[s.HotelURL(slug)] {
				if _, err := time.Parse(time.RFC3339, mod); err != nil {
					mod = ""
				}
				m.add(s.HotelURL(slug), mod, "")
			}
		}
		rows.Close()
	}
	for _, h := range list {
		m.add(h.Link, "", s.cfg.PublicURL+h.CoverBig)
		for _, city := range []string{"", h.City} {
			p := "/hotels/" + url.PathEscape(h.State)
			if city != "" {
				p += "/" + url.PathEscape(city)
			}
			if !seen[p] && s.guideTwin(r.Context(), h.State, city) == "" {
				m.add(s.cfg.PublicURL+p, "", "")
			}
			seen[p] = true
		}
	}
	m.send(w)
}

// offerAll says every published hotel in the guide goes to search engines,
// also one we know only by name and town (T136). A super admin can keep
// those back in the admin console (Google and adverts).
func (s *Server) offerAll() bool { return !s.site().KeepBare }

// ---- telling search engines at once (IndexNow) ----

// indexNowURL passes each address to every engine that takes part: Bing (and
// so Copilot and others that use Bing), Yandex and more. Google doesn't; it
// reads the site map.
const indexNowURL = "https://api.indexnow.org/indexnow"

func (s *Server) indexNowOn() bool {
	return guideOn() && (s.site().IndexNow || os.Getenv("HMS_INDEXNOW") == "1")
}

// indexNowKey proves the pages are ours. It is public: anyone can read the
// file it names. It is made from the server's secret, which it doesn't reveal.
func (s *Server) indexNowKey() string {
	m := hmac.New(sha256.New, []byte(s.cfg.Secret))
	m.Write([]byte("indexnow key"))
	return hex.EncodeToString(m.Sum(nil))[:32]
}

type indexNow struct {
	busy atomic.Bool
	next atomic.Int64
	rev  atomic.Int64 // nothing more to tell as of this change
}

// tellSearch sends the guide pages that changed, 500 at a time and at most
// every ten minutes, so 12,000 new hotels go out over about four hours and
// not as one burst that looks like spam.
func (s *Server) tellSearch(ctx context.Context) {
	if !s.indexNowOn() || !strings.HasPrefix(s.cfg.PublicURL, "https://") || s.now().Unix() < s.indexNow.next.Load() || !s.indexNow.busy.CompareAndSwap(false, true) {
		return
	}
	defer s.indexNow.busy.Store(false)
	s.indexNow.next.Store(s.now().Add(10 * time.Minute).Unix())
	s.tellHotels(ctx)
	s.tellGuide(ctx)
}

// tellGuide sends the guide pages that changed since last time.
func (s *Server) tellGuide(ctx context.Context) {
	rev := s.guide.Rev(ctx)
	if rev == s.indexNow.rev.Load() {
		return
	}
	after, id := s.guide.Told(ctx)
	list, err := s.guide.Changed(ctx, after, id, 500)
	if err != nil {
		s.log.Error("pages to tell search engines about", "err", err)
		return
	}
	if len(list) == 0 {
		s.indexNow.rev.Store(rev)
		return
	}
	links := make([]string, len(list))
	for i, l := range list {
		links[i] = s.cfg.PublicURL + l.URL
	}
	if !s.sendIndexNow(ctx, links) {
		return // the same pages are sent again next time
	}
	last := list[len(list)-1]
	if err := s.guide.SetTold(ctx, last.Updated, last.ID); err != nil {
		s.log.Error("IndexNow", "err", err)
	}
}

// tellHotels tells search engines about registered hotels' own pages (such
// as dannywhite.ghms.ng) that are new, or changed since they were last told
// (at most once a day each), so a new hotel is found within minutes (T136).
func (s *Server) tellHotels(ctx context.Context) {
	dayAgo := s.now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	rows, err := s.control.db.QueryContext(ctx, `SELECT t.id,t.slug FROM tenants t LEFT JOIN listings l ON l.tenant_id=t.id
 WHERE `+publicHotel+` AND (t.search_told_at='' OR (coalesce(l.refreshed_at,'')>t.search_told_at AND t.search_told_at<?))
 ORDER BY t.search_told_at, t.id LIMIT 100`, dayAgo)
	if err != nil {
		s.log.Error("hotels to tell search engines about", "err", err)
		return
	}
	var ids []int64
	byHost := map[string][]string{}
	for rows.Next() {
		var id int64
		var slug string
		if rows.Scan(&id, &slug) == nil {
			ids = append(ids, id)
			l := s.HotelURL(slug)
			if u, err := url.Parse(l); err == nil {
				byHost[u.Host] = append(byHost[u.Host], l)
			}
		}
	}
	rows.Close()
	for _, links := range byHost {
		if !s.sendIndexNow(ctx, links) {
			return // all of them go again next time
		}
	}
	now := s.now().UTC().Format(time.RFC3339)
	for _, id := range ids {
		s.control.db.ExecContext(ctx, `UPDATE tenants SET search_told_at=? WHERE id=?`, now, id)
	}
}

// publicHotel picks registered hotels whose page anyone may open and that a
// search engine may be offered: not suspended, held or hidden.
const publicHotel = `t.suspended=0 AND t.ownership_hold='' AND t.billing_state!='suspended' AND coalesce(l.hidden_reason,'')=''`

// sendIndexNow sends one host's pages. IndexNow wants the key file on that
// same host, so a hotel's own address serves it too.
func (s *Server) sendIndexNow(ctx context.Context, links []string) bool {
	u, err := url.Parse(links[0])
	if err != nil {
		return true
	}
	base := u.Scheme + "://" + u.Host
	body, _ := json.Marshal(map[string]any{"host": u.Host, "key": s.indexNowKey(), "keyLocation": base + "/indexnow-" + s.indexNowKey() + ".txt", "urlList": links})
	to := s.cfg.IndexNowURL
	if to == "" {
		to = indexNowURL
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", to, bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.log.Warn("IndexNow", "err", err)
		return false
	}
	res.Body.Close()
	if res.StatusCode != 200 && res.StatusCode != 202 {
		s.log.Warn("IndexNow", "status", res.StatusCode, "host", u.Host)
		return false
	}
	return true
}
