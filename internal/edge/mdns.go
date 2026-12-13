package edge

import (
	"context"
	"encoding/binary"
	"net"
	"strings"
)

// Advertise the staff PC on its local links only. A disabled multicast
// interface or an occupied port must never stop reception from working.
func startDiscovery(ctx context.Context, listen string) {
	if listen == "" {
		return
	}
	interfaces, _ := net.Interfaces()
	bound, _, err := net.SplitHostPort(listen)
	if err != nil {
		return
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagMulticast == 0 {
			continue
		}
		var ips []net.IP
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err != nil || !ip.IsPrivate() {
				continue
			}
			if bound != "" && !net.ParseIP(bound).IsUnspecified() && !net.ParseIP(bound).Equal(ip) {
				continue
			}
			if bound == "0.0.0.0" && ip.To4() == nil {
				continue
			}
			ips = append(ips, ip)
		}
		if len(ips) == 0 {
			continue
		}
		for _, group := range []net.UDPAddr{{IP: net.IPv4(224, 0, 0, 251), Port: 5353}, {IP: net.ParseIP("ff02::fb"), Zone: iface.Name, Port: 5353}} {
			network := "udp4"
			if group.Zone != "" {
				network = "udp6"
			}
			c, err := net.ListenMulticastUDP(network, &iface, &group)
			if err != nil {
				continue
			}
			go func() {
				stop := context.AfterFunc(ctx, func() { c.Close() })
				defer stop()
				defer c.Close()
				buf := make([]byte, 1500)
				for {
					n, src, err := c.ReadFromUDP(buf)
					if err != nil {
						return
					}
					if !(src.IP.IsPrivate() || src.IP.IsLinkLocalUnicast()) {
						continue
					}
					answer, direct := localAnswer(buf[:n], ips, src.Port != 5353)
					if len(answer) == 0 {
						continue
					}
					dest := &group
					if direct {
						dest = src
					}
					c.WriteToUDP(answer, dest)
				}
			}()
		}
	}
}

const hostName = "\x03hms\x05local\x00"

// A standalone question for hms.local has no earlier name to compress.
// Handle A, AAAA and ANY, including both families in one packet.
func localAnswer(msg []byte, ips []net.IP, legacy bool) ([]byte, bool) {
	be := binary.BigEndian
	if len(msg) < 12 || msg[2]&0xf8 != 0 {
		return nil, false
	}
	off := 12
	var a, aaaa, unicast bool
	for range be.Uint16(msg[4:]) {
		if len(msg)-off < len(hostName)+4 || !strings.EqualFold(string(msg[off:off+len(hostName)]), hostName) {
			if off == 12 || len(msg)-off < 6 || be.Uint16(msg[off:]) != 0xc00c {
				return nil, false
			}
			off += 2
		} else {
			off += len(hostName)
		}
		typ, class := be.Uint16(msg[off:]), be.Uint16(msg[off+2:])
		off += 4
		if class&0x7fff != 1 {
			continue
		}
		unicast = unicast || class&0x8000 != 0
		a = a || typ == 1 || typ == 255
		aaaa = aaaa || typ == 28 || typ == 255
	}
	out := make([]byte, 12)
	out[2] = 0x84
	ttl, class := uint32(120), uint16(0x8001)
	if legacy {
		copy(out, msg[:2])
		copy(out[4:6], msg[4:6])
		out = append(out, msg[12:off]...)
		ttl, class = 10, 1
	}
	count := uint16(0)
	for _, ip := range ips {
		kind := uint16(28)
		if v4 := ip.To4(); v4 != nil {
			if !a {
				continue
			}
			kind, ip = 1, v4
		} else if !aaaa || ip.To16() == nil {
			continue
		}
		if len(out) > 1300 {
			break
		}
		out = append(out, hostName...)
		out = be.AppendUint16(out, kind)
		out = be.AppendUint16(out, class)
		out = be.AppendUint32(out, ttl)
		out = be.AppendUint16(out, uint16(len(ip)))
		out = append(out, ip...)
		count++
	}
	if count == 0 {
		return nil, false
	}
	be.PutUint16(out[6:], count)
	return out, legacy || unicast
}
