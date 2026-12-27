package cloud

// Ready for Cloudflare's proxy (T156). With the orange cloud on, every
// request reaches Caddy from a Cloudflare address, so the address Caddy
// passes on is Cloudflare's, not the visitor's: every visitor would share one
// allowance in the rate limits. Cloudflare puts the visitor's address in
// CF-Connecting-IP. That header is believed only when the request really came
// from one of Cloudflare's published addresses, or anyone could set it.

import (
	"net"
	"net/http"
	"strings"
)

// cloudflareNets are Cloudflare's published addresses
// (https://www.cloudflare.com/ips/, 27 Dec 2026). They change rarely.
var cloudflareNets = func() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range []string{
		"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18", "108.162.192.0/18",
		"190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13",
		"104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
		"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32",
	} {
		if _, n, err := net.ParseCIDR(c); err == nil {
			out = append(out, n)
		}
	}
	return out
}()

func fromCloudflare(ip string) bool {
	a := net.ParseIP(ip)
	if a == nil {
		return false
	}
	for _, n := range cloudflareNets {
		if n.Contains(a) {
			return true
		}
	}
	return false
}

// behindCloudflare gives the visitor's address when the hop is Cloudflare's
// and it says whose request it is; otherwise the hop itself.
func behindCloudflare(r *http.Request, hop string) string {
	if fromCloudflare(hop) {
		if v := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); net.ParseIP(v) != nil {
			return v
		}
	}
	return hop
}
