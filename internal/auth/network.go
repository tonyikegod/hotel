package auth

import "net/netip"

// Network is who an address counts as when tries are limited (T241). One home
// or one rented server has a whole block of IPv6 addresses (a /64, more than
// anybody could use up), so those count as one; an IPv4 address counts as
// itself. Anything else is returned as it is.
func Network(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap().WithZone("")
	if a.Is4() {
		return a.String()
	}
	p, err := a.Prefix(64)
	if err != nil {
		return ip
	}
	return p.String()
}
