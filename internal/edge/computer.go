package edge

import (
	"context"
	"fmt"
	"hms/internal/disk"
	"hms/internal/qr"
	"net"
	"sort"
	"strings"
	"time"
)

func (s *Server) computer(ctx context.Context) map[string]any {
	out := s.linkStatus(ctx)
	out["running"] = true
	if s.cfg.Restart != nil {
		out["update_at"] = s.updateTime(ctx)
	}
	addresses := staffAddresses(s.cfg.Listen)
	out["addresses"] = addresses
	codes := map[string]string{}
	for _, address := range addresses {
		codes[address], _ = qr.SVG(address)
	}
	out["codes"] = codes
	if _, port, err := net.SplitHostPort(s.cfg.Listen); err == nil {
		out["local"] = "http://hms.local:" + port + "/"
	}
	if bytes, ok := disk.Free(s.cfg.DataDir); ok {
		out["free_bytes"] = bytes
	}
	backup := s.backup.job.Status()
	out["nightly"] = backup.Dir != ""
	out["backup_error"] = backup.LastError != ""
	if !backup.LastOK.IsZero() {
		out["backup"] = backup.LastOK.UTC().Format(time.RFC3339)
		out["backup_minutes"] = max(0, int64(time.Since(backup.LastOK).Minutes()))
	}
	printers := []string{}
	outlets, err := s.Hotel.ListOutlets(ctx)
	if err == nil {
		for _, o := range outlets {
			if addr, _ := s.Hotel.Meta(ctx, fmt.Sprintf("kitchen_printer_%d", o.ID)); addr != "" {
				printers = append(printers, o.Name+" · "+addr)
			}
		}
	}
	out["printers"] = printers
	return out
}

func staffAddresses(listen string) []string {
	host, port, err := net.SplitHostPort(listen)
	out := []string{}
	if err != nil {
		return out
	}
	bound := net.ParseIP(host)
	if host != "" && bound == nil {
		return out
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		ip, _, err := net.ParseCIDR(a.String())
		if err != nil || !ip.IsPrivate() {
			continue
		}
		if bound != nil && !bound.IsUnspecified() && !ip.Equal(bound) {
			continue
		}
		if host == "0.0.0.0" && ip.To4() == nil {
			continue
		}
		out = append(out, "http://"+net.JoinHostPort(ip.String(), port)+"/")
	}
	sort.Strings(out)
	return out
}

// StaffAddress is where phones and other computers on the hotel's network
// open the staff app, or "" with no network: the address of the way out to
// the router, so that a virtual network of some program's doesn't win.
func StaffAddress(port int) string {
	list := staffAddresses(fmt.Sprintf(":%d", port))
	if c, err := net.Dial("udp4", "192.0.2.1:9"); err == nil { // sends nothing
		ip := c.LocalAddr().(*net.UDPAddr).IP
		c.Close()
		if ip.IsPrivate() {
			return fmt.Sprintf("http://%s:%d/", ip, port)
		}
	}
	for _, a := range list {
		if strings.Contains(a, "//[") {
			continue // IPv6: too long to type on a phone
		}
		return a
	}
	return ""
}
