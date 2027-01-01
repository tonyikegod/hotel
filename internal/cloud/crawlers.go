package cloud

// Search engines may read the directory faster than a person (T154).
//
// The directory allows each address 90 pages a minute, which protects the
// small VPS from scrapers but turned Googlebot away after a few seconds of
// reading: a crawl simulation of 3,000 hotels got "429 Too Many Requests"
// for 97% of them. Anyone can call themselves Googlebot, so the claim is
// checked the way Google and Bing say to: the address must look up to one of
// their names, and that name must look up to the same address. A confirmed
// crawler gets a much larger allowance; everyone else keeps the usual one.
// Each answer is kept for a day, so it costs two lookups per crawler address.

import (
	"context"
	"net"
	"strings"
	"sync"
	"time"

	"hms/internal/auth"
)

// crawlerNames are the names a real search engine's address looks up to.
var crawlerNames = []string{".googlebot.com.", ".google.com.", ".googleusercontent.com.", ".search.msn.com."}

// crawlerAgents are what search engines put in User-Agent. Only a request
// that says it is one of these is checked at all.
var crawlerAgents = []string{"googlebot", "google-inspectiontool", "googleother", "adsbot-google", "mediapartners-google", "storebot-google", "bingbot", "adidxbot"}

const crawlerAllowance = 1200 // pages a minute for a confirmed crawler address

type crawlerCheck struct {
	mu   sync.Mutex
	seen map[string]crawlerSeen
	// For tests: how names are looked up. Nil is the real DNS.
	lookupAddr func(ctx context.Context, addr string) ([]string, error)
	lookupHost func(ctx context.Context, host string) ([]string, error)
}

type crawlerSeen struct {
	real  bool
	until time.Time
}

func saysCrawler(agent string) bool {
	a := strings.ToLower(agent)
	for _, c := range crawlerAgents {
		if strings.Contains(a, c) {
			return true
		}
	}
	return false
}

// confirmed says the address really belongs to a search engine. The first
// time it looks the address up (at most two seconds); after that it answers
// from what it kept.
func (c *crawlerCheck) confirmed(ctx context.Context, ip string, now time.Time) bool {
	c.mu.Lock()
	if v, ok := c.seen[ip]; ok && now.Before(v.until) {
		c.mu.Unlock()
		return v.real
	}
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	addr, host := c.lookupAddr, c.lookupHost
	if addr == nil {
		addr = net.DefaultResolver.LookupAddr
	}
	if host == nil {
		host = net.DefaultResolver.LookupHost
	}
	real := false
	names, err := addr(ctx, ip)
	if err == nil {
	names:
		for _, n := range names {
			n = strings.ToLower(n)
			if !strings.HasSuffix(n, ".") {
				n += "."
			}
			for _, want := range crawlerNames {
				if strings.HasSuffix(n, want) {
					ips, err := host(ctx, strings.TrimSuffix(n, "."))
					if err == nil {
						for _, back := range ips {
							if back == ip {
								real = true
								break names
							}
						}
					}
				}
			}
		}
	}
	keep := 24 * time.Hour
	if err != nil && !real {
		keep = 10 * time.Minute // a failed lookup is asked again soon
	}
	c.mu.Lock()
	if c.seen == nil || len(c.seen) > 20_000 {
		c.seen = map[string]crawlerSeen{}
	}
	c.seen[ip] = crawlerSeen{real, now.Add(keep)}
	c.mu.Unlock()
	return real
}

// pageAllowed is the directory's limit on how fast one address may read:
// the usual allowance, or a search engine's once it is confirmed.
func (s *Server) pageAllowed(ctx context.Context, ip, agent string) bool {
	if s.guideLimit.allow(auth.Network(ip)) {
		return true
	}
	if !saysCrawler(agent) || !s.crawlers.confirmed(ctx, ip, s.now()) {
		return false
	}
	return s.crawlerLimit.allow(ip)
}
