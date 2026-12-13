package edge

import (
	"context"
	"fmt"
	"net"
	"sort"
	"time"
)

func (s *Server) computer(ctx context.Context) map[string]any {
	out := s.linkStatus(ctx)
	out["running"] = true
	out["addresses"] = staffAddresses(s.cfg.Listen)
	if bytes, ok := diskSpace(s.cfg.DataDir); ok {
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
