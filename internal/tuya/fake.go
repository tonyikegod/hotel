package tuya

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"io"
	"net"
	"strconv"
	"sync"
	"time"
)

// FakeDevice emulates a Tuya plug on 127.0.0.1 for tests (3.5, 3.4 or 3.3).
// The client side is checked against tinytuya in tuya_test.go; this fake
// exists so other packages can test power control without hardware.
type FakeDevice struct {
	ID, Key, Version string
	Port             int

	mu   sync.Mutex
	dps  map[string]any
	ln   net.Listener
	hits int
	wait time.Duration
	deaf bool
}

// Slow makes it take a while over each answer, like a switch far from the
// Wi-Fi. Deaf makes it take the connection and never answer, like one that
// hangs. Slow(0) and Deaf(false) make it well again.
func (f *FakeDevice) Slow(d time.Duration) { f.mu.Lock(); f.wait = d; f.mu.Unlock() }
func (f *FakeDevice) Deaf(on bool)         { f.mu.Lock(); f.deaf = on; f.mu.Unlock() }

// StartFake listens on a free local port.
func StartFake(id, key, version string) (*FakeDevice, error) {
	return StartFakeOn("127.0.0.1:0", id, key, version)
}

// StartFakeOn listens on addr, so several fake devices can share one port
// on different loopback addresses (127.0.0.2:port...), as real devices
// share port 6668 on different IPs.
func StartFakeOn(addr, id, key, version string) (*FakeDevice, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	f := &FakeDevice{ID: id, Key: key, Version: version, Port: ln.Addr().(*net.TCPAddr).Port,
		dps: map[string]any{"1": false}, ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f, nil
}

func (f *FakeDevice) Close() { f.ln.Close() }

// On reports a switch data point.
func (f *FakeDevice) On(dp string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, _ := f.dps[dp].(bool)
	return v
}

// Flip sets a data point as if someone pressed the button.
func (f *FakeDevice) Flip(dp string, on bool) {
	f.mu.Lock()
	f.dps[dp] = on
	f.mu.Unlock()
}

// Commands counts control commands received.
func (f *FakeDevice) Commands() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

func (f *FakeDevice) serve(c net.Conn) {
	defer c.Close()
	real := []byte(f.Key)
	key := real
	var seq uint32 = 100
	var local, remote []byte
	reply := func(cmd uint32, payload []byte) {
		seq++
		body := append([]byte{0, 0, 0, 0}, payload...) // return code 0
		if f.Version == "3.5" {
			c.Write(pack6699(key, seq, cmd, body))
		} else if f.Version == "3.4" {
			c.Write(pack34(key, seq, cmd, payload, true))
		} else {
			c.Write(pack55AA(seq, cmd, body))
		}
	}
	for {
		cmd, p, ok := f.readClient(c, key)
		if !ok {
			return
		}
		f.mu.Lock()
		wait, deaf := f.wait, f.deaf
		f.mu.Unlock()
		if deaf {
			continue
		}
		time.Sleep(wait)
		switch cmd {
		case cmdSessStart:
			local, remote = p[:16], make([]byte, 16)
			rand.Read(remote)
			reply(cmdSessResp, append(append([]byte{}, remote...), hmacSHA256(real, local)...))
		case cmdSessFinish:
			if !hmac.Equal(p, hmacSHA256(real, remote)) {
				return
			}
			x := make([]byte, 16)
			for i := range x {
				x[i] = local[i] ^ remote[i]
			}
			if f.Version == "3.4" {
				key = ecbEncrypt(real, x)[:16]
				continue
			}
			block, _ := aes.NewCipher(real)
			gcm, _ := cipher.NewGCM(block)
			key = gcm.Seal(nil, local[:12], x, nil)[:16]
		case cmdControlNew, cmdControl:
			if len(p) >= versionHdrSize && p[0] == '3' {
				p = p[versionHdrSize:]
			}
			if f.Version == "3.3" {
				var err error
				if p, err = ecbDecrypt(real, p); err != nil {
					return
				}
			}
			var req struct {
				DPS  map[string]any `json:"dps"`
				Data struct {
					DPS map[string]any `json:"dps"`
				} `json:"data"`
			}
			json.Unmarshal(p, &req)
			set := req.DPS
			if set == nil {
				set = req.Data.DPS
			}
			f.mu.Lock()
			f.hits++
			for k, v := range set {
				f.dps[k] = v
			}
			f.mu.Unlock()
			reply(cmd, nil)
			reply(cmdStatus, append(versionHeader(f.Version), f.statusBody()...))
		case cmdDPQueryNew, cmdDPQuery:
			reply(cmd, f.statusBody())
		case cmdHeartbeat:
			reply(cmdHeartbeat, nil)
		}
	}
}

func (f *FakeDevice) statusBody() []byte {
	f.mu.Lock()
	b, _ := json.Marshal(map[string]any{"dps": f.dps})
	f.mu.Unlock()
	if f.Version == "3.3" {
		return ecbEncrypt([]byte(f.Key), b)
	}
	return b
}

// readClient reads one client frame (client frames carry no return code).
func (f *FakeDevice) readClient(c net.Conn, key []byte) (uint32, []byte, bool) {
	if f.Version == "3.5" {
		hdr := make([]byte, 18)
		if _, err := io.ReadFull(c, hdr); err != nil {
			return 0, nil, false
		}
		n := binary.BigEndian.Uint32(hdr[14:])
		body := make([]byte, n+4)
		if _, err := io.ReadFull(c, body); err != nil {
			return 0, nil, false
		}
		block, _ := aes.NewCipher(key)
		gcm, _ := cipher.NewGCM(block)
		plain, err := gcm.Open(nil, body[:12], body[12:n], hdr[4:])
		if err != nil {
			return 0, nil, false
		}
		return binary.BigEndian.Uint32(hdr[10:]), plain, true
	}
	hdr := make([]byte, 16)
	if _, err := io.ReadFull(c, hdr); err != nil {
		return 0, nil, false
	}
	n := binary.BigEndian.Uint32(hdr[12:])
	body := make([]byte, n)
	if _, err := io.ReadFull(c, body); err != nil {
		return 0, nil, false
	}
	if f.Version == "3.4" {
		msg, err := unpack34(key, hdr, body, false)
		return msg.cmd, msg.payload, err == nil
	}
	if crc32.ChecksumIEEE(append(hdr, body[:n-8]...)) != binary.BigEndian.Uint32(body[n-8:]) {
		return 0, nil, false
	}
	return binary.BigEndian.Uint32(hdr[8:]), body[:n-8], true
}

// Addr is "127.0.0.1:port" (handy in logs).
func (f *FakeDevice) Addr() string { return "127.0.0.1:" + strconv.Itoa(f.Port) }
