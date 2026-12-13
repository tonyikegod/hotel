package tuya

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"net"
)

// Announcement is a device's own LAN advert. It is not proof of identity.
type Announcement struct {
	ID      string `json:"gwId"`
	Name    string `json:"name"`
	IP      string `json:"ip"`
	Version string `json:"version"`
}

// This is the fixed broadcast key from the Tuya LAN protocol.
var broadcastKey = md5.Sum([]byte("yGAdlopoPVldABfn"))

func announcement(packet []byte) (Announcement, bool) {
	be := binary.BigEndian
	if len(packet) < 28 {
		return Announcement{}, false
	}
	var payload []byte
	switch be.Uint32(packet) {
	case prefix55AA:
		end := len(packet) - 8
		if int(be.Uint32(packet[12:])) != len(packet)-16 || be.Uint32(packet[end+4:]) != suffix55AA || be.Uint32(packet[end:]) != crc32.ChecksumIEEE(packet[:end]) {
			return Announcement{}, false
		}
		payload = packet[20:end]
		if len(payload) > 0 && payload[0] != '{' && len(payload)%16 == 0 {
			payload, _ = ecbDecrypt(broadcastKey[:], payload)
		}
	case prefix6699:
		if len(packet) < 50 || int(be.Uint32(packet[14:])) != len(packet)-22 || be.Uint32(packet[len(packet)-4:]) != suffix6699 {
			return Announcement{}, false
		}
		b, _ := aes.NewCipher(broadcastKey[:])
		g, _ := cipher.NewGCM(b)
		payload, _ = g.Open(nil, packet[18:30], packet[30:len(packet)-4], packet[4:18])
		payload = bytes.TrimPrefix(payload, []byte{0, 0, 0, 0})
	default:
		return Announcement{}, false
	}
	var a Announcement
	if json.Unmarshal(bytes.TrimRight(payload, "\x00"), &a) != nil || a.ID == "" || len(a.ID) > 64 || len(a.Name) > 96 {
		return Announcement{}, false
	}
	switch a.Version {
	case "3.1", "3.3", "3.4", "3.5":
		return a, true
	}
	return Announcement{}, false
}

// Listen hears broadcasts only. It never polls unknown devices.
func Listen(ctx context.Context, port int, heard func(Announcement)) error {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{Port: port})
	if err != nil {
		return err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	buf := make([]byte, 4096)
	for {
		n, from, err := c.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if !from.IP.IsPrivate() {
			continue
		}
		if a, ok := announcement(buf[:n]); ok && from.IP.String() == a.IP {
			heard(a)
		}
	}
}
