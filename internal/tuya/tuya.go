// Package tuya switches Tuya smart plugs and breakers over the hotel's own
// network (no internet needed), using the device's local key.
//
// Protocols 3.5, 3.4 and 3.3 (older devices) are supported.
// The framing follows the open-source tinytuya library.
package tuya

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// Command codes.
const (
	cmdControl     = 7
	cmdStatus      = 8
	cmdHeartbeat   = 9
	cmdDPQuery     = 10
	cmdControlNew  = 13
	cmdDPQueryNew  = 16
	cmdSessStart   = 3
	cmdSessResp    = 4
	cmdSessFinish  = 5
	prefix55AA     = 0x000055AA
	suffix55AA     = 0x0000AA55
	prefix6699     = 0x00006699
	suffix6699     = 0x00009966
	versionHdrSize = 15 // "3.x" + 12 zero bytes
)

// Device is one Tuya device on the local network.
type Device struct {
	ID      string
	Key     string // 16-character local key
	IP      string
	Version string // "3.5", "3.4" or "3.3"
	Port    int    // default 6668
	Timeout time.Duration
}

// ErrUnsupported is returned for protocol versions we do not speak yet.
var ErrUnsupported = errors.New("tuya: protocol version not supported (use 3.3, 3.4 or 3.5)")

type conn struct {
	c          net.Conn
	d          *Device
	key        []byte // session key (3.4/3.5) or local key (3.3)
	seq        uint32
	version    string
	stopCancel func() bool
}

func (d *Device) dial(ctx context.Context) (*conn, error) {
	if len(d.Key) != 16 {
		return nil, errors.New("tuya: local key must be 16 characters")
	}
	if d.Version != "3.5" && d.Version != "3.4" && d.Version != "3.3" {
		return nil, ErrUnsupported
	}
	port := d.Port
	if port == 0 {
		port = 6668
	}
	timeout := d.Timeout
	if timeout == 0 {
		timeout = 5 * time.Second
	}
	var dl net.Dialer
	dctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c, err := dl.DialContext(dctx, "tcp", net.JoinHostPort(d.IP, strconv.Itoa(port)))
	if err != nil {
		return nil, fmt.Errorf("tuya: cannot reach %s: %w", d.IP, err)
	}
	deadline := time.Now().Add(2 * timeout)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	c.SetDeadline(deadline)
	cn := &conn{c: c, d: d, key: []byte(d.Key), seq: 1, version: d.Version}
	// A canceled caller must also interrupt negotiation and socket reads,
	// not just the initial TCP dial.
	cn.stopCancel = context.AfterFunc(ctx, func() { c.Close() })
	if d.Version != "3.3" {
		if err := cn.negotiate(); err != nil {
			cn.close()
			return nil, err
		}
	}
	return cn, nil
}

func (cn *conn) close() {
	if cn.stopCancel != nil {
		cn.stopCancel()
	}
	cn.c.Close()
}

// Set changes data points, e.g. {"1": true} to switch on. It returns the
// device's reported state when it sends one.
func (d *Device) Set(ctx context.Context, dps map[string]any) (map[string]any, error) {
	cn, err := d.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer cn.close()
	now := time.Now().Unix()
	var cmd uint32
	var payload []byte
	if cn.version != "3.3" {
		cmd = cmdControlNew
		body, _ := json.Marshal(map[string]any{"protocol": 5, "t": now, "data": map[string]any{"dps": dps}})
		payload = append(versionHeader(cn.version), body...)
	} else {
		cmd = cmdControl
		body, _ := json.Marshal(map[string]any{"devId": d.ID, "uid": d.ID, "t": strconv.FormatInt(now, 10), "dps": dps})
		payload = append(versionHeader("3.3"), ecbEncrypt(cn.key, body)...)
	}
	if err := cn.send(cmd, payload); err != nil {
		return nil, err
	}
	// The device acknowledges, then usually reports its new state.
	acked := false
	for range 4 {
		f, err := cn.read()
		if err != nil {
			if acked && errors.Is(err, errTimeout) {
				return nil, nil // acknowledged, no state report: fine
			}
			return nil, err
		}
		if f.retcode != 0 && f.cmd == cmd {
			return nil, fmt.Errorf("tuya: device refused the command (code %d)", f.retcode)
		}
		if dps := cn.dps(f); dps != nil {
			return dps, nil
		}
		if f.cmd == cmd {
			acked = true
			cn.c.SetReadDeadline(time.Now().Add(1500 * time.Millisecond)) // a status may follow
		}
	}
	if acked {
		return nil, nil
	}
	return nil, errors.New("tuya: no acknowledgement from the device")
}

// Status reads the device's data points.
func (d *Device) Status(ctx context.Context) (map[string]any, error) {
	cn, err := d.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer cn.close()
	if cn.version != "3.3" {
		err = cn.send(cmdDPQueryNew, []byte("{}"))
	} else {
		id := d.ID
		body, _ := json.Marshal(map[string]any{"gwId": id, "devId": id, "uid": id, "t": strconv.FormatInt(time.Now().Unix(), 10)})
		err = cn.send(cmdDPQuery, ecbEncrypt(cn.key, body))
	}
	if err != nil {
		return nil, err
	}
	for range 4 {
		f, err := cn.read()
		if err != nil {
			return nil, err
		}
		if dps := cn.dps(f); dps != nil {
			return dps, nil
		}
	}
	return nil, errors.New("tuya: no status in reply")
}

func versionHeader(v string) []byte {
	h := make([]byte, versionHdrSize)
	copy(h, v)
	return h
}

// ---- session key (3.4/3.5) ----

func (cn *conn) negotiate() error {
	real := []byte(cn.d.Key)
	local := make([]byte, 16)
	rand.Read(local)
	if err := cn.send(cmdSessStart, local); err != nil {
		return err
	}
	f, err := cn.read()
	if err != nil {
		return fmt.Errorf("tuya: the device refused the connection (check the local key, and that no other app is connected to it locally): %w", err)
	}
	if f.cmd != cmdSessResp || len(f.payload) < 48 {
		return errors.New("tuya: unexpected session reply (wrong local key?)")
	}
	remote := f.payload[:16]
	if !hmac.Equal(f.payload[16:48], hmacSHA256(real, local)) {
		return errors.New("tuya: session check failed (wrong local key?)")
	}
	if err := cn.send(cmdSessFinish, hmacSHA256(real, remote)); err != nil {
		return err
	}
	x := make([]byte, 16)
	for i := range x {
		x[i] = local[i] ^ remote[i]
	}
	if cn.version == "3.4" {
		cn.key = ecbEncrypt(real, x)[:16]
		return nil
	}
	block, _ := aes.NewCipher(real)
	gcm, _ := cipher.NewGCM(block)
	cn.key = gcm.Seal(nil, local[:12], x, nil)[:16]
	return nil
}

func hmacSHA256(key, msg []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(msg)
	return m.Sum(nil)
}

// ---- frames ----

type frame struct {
	cmd     uint32
	retcode uint32
	payload []byte
}

var errTimeout = errors.New("tuya: timed out waiting for the device")

func (cn *conn) send(cmd uint32, payload []byte) error {
	var out []byte
	if cn.version == "3.5" {
		out = pack6699(cn.key, cn.seq, cmd, payload)
	} else if cn.version == "3.4" {
		out = pack34(cn.key, cn.seq, cmd, payload, false)
	} else {
		out = pack55AA(cn.seq, cmd, payload)
	}
	cn.seq++
	_, err := cn.c.Write(out)
	return err
}

// pack6699: prefix | 0x0000 | seq | cmd | length | iv(12) | ciphertext | tag(16) | suffix
// The header after the prefix is the GCM additional data.
func pack6699(key []byte, seq, cmd uint32, payload []byte) []byte {
	hdr := make([]byte, 18)
	binary.BigEndian.PutUint32(hdr[0:], prefix6699)
	binary.BigEndian.PutUint16(hdr[4:], 0)
	binary.BigEndian.PutUint32(hdr[6:], seq)
	binary.BigEndian.PutUint32(hdr[10:], cmd)
	binary.BigEndian.PutUint32(hdr[14:], uint32(12+len(payload)+16))
	iv := make([]byte, 12)
	rand.Read(iv)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	sealed := gcm.Seal(nil, iv, payload, hdr[4:])
	out := append(hdr, iv...)
	out = append(out, sealed...)
	return binary.BigEndian.AppendUint32(out, suffix6699)
}

// Protocol 3.4 encrypts the entire payload, including any version header.
// Replies have a clear return code. Both directions authenticate the frame.
func pack34(key []byte, seq, cmd uint32, payload []byte, reply bool) []byte {
	if len(payload) > 0 {
		payload = ecbEncrypt(key, payload)
	}
	if reply {
		payload = append(make([]byte, 4), payload...)
	}
	be := binary.BigEndian
	out := be.AppendUint32(nil, prefix55AA)
	out = be.AppendUint32(out, seq)
	out = be.AppendUint32(out, cmd)
	out = be.AppendUint32(out, uint32(len(payload)+36))
	out = append(out, payload...)
	out = append(out, hmacSHA256(key, out)...)
	return be.AppendUint32(out, suffix55AA)
}

func unpack34(key, hdr, body []byte, reply bool) (frame, error) {
	end := len(body) - 36
	if end < 0 || binary.BigEndian.Uint32(body[end+32:]) != suffix55AA || !hmac.Equal(hmacSHA256(key, append(hdr, body[:end]...)), body[end:end+32]) {
		return frame{}, errors.New("tuya: invalid 3.4 signature")
	}
	f := frame{cmd: binary.BigEndian.Uint32(hdr[8:])}
	p := body[:end]
	if reply && len(p) >= 4 {
		f.retcode = binary.BigEndian.Uint32(p)
		p = p[4:]
	}
	if len(p) == 0 {
		return f, nil
	}
	if len(p)%16 != 0 {
		return frame{}, errors.New("tuya: invalid 3.4 length")
	}
	var err error
	f.payload, err = ecbDecrypt(key, p)
	return f, err
}

// pack55AA: prefix | seq | cmd | length | payload | crc32 | suffix
func pack55AA(seq, cmd uint32, payload []byte) []byte {
	out := make([]byte, 16, 16+len(payload)+8)
	binary.BigEndian.PutUint32(out[0:], prefix55AA)
	binary.BigEndian.PutUint32(out[4:], seq)
	binary.BigEndian.PutUint32(out[8:], cmd)
	binary.BigEndian.PutUint32(out[12:], uint32(len(payload)+8))
	out = append(out, payload...)
	out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out))
	return binary.BigEndian.AppendUint32(out, suffix55AA)
}

func (cn *conn) read() (frame, error) {
	head := make([]byte, 4)
	if _, err := io.ReadFull(cn.c, head); err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return frame{}, errTimeout
		}
		return frame{}, fmt.Errorf("tuya: read: %w", err)
	}
	switch binary.BigEndian.Uint32(head) {
	case prefix6699:
		if cn.version != "3.5" {
			return frame{}, ErrUnsupported
		}
		rest := make([]byte, 14)
		if _, err := io.ReadFull(cn.c, rest); err != nil {
			return frame{}, err
		}
		hdr := append(head, rest...)
		n := binary.BigEndian.Uint32(hdr[14:])
		if n < 28 || n > 1<<20 {
			return frame{}, errors.New("tuya: bad frame length")
		}
		body := make([]byte, n+4)
		if _, err := io.ReadFull(cn.c, body); err != nil {
			return frame{}, err
		}
		key := cn.key
		cmd := binary.BigEndian.Uint32(hdr[10:])
		block, _ := aes.NewCipher(key)
		gcm, _ := cipher.NewGCM(block)
		plain, err := gcm.Open(nil, body[:12], body[12:n], hdr[4:])
		if err != nil {
			return frame{}, errors.New("tuya: could not decrypt reply (wrong local key?)")
		}
		f := frame{cmd: cmd}
		if len(plain) >= 4 {
			f.retcode = binary.BigEndian.Uint32(plain)
			f.payload = plain[4:]
		}
		return f, nil
	case prefix55AA:
		rest := make([]byte, 12)
		if _, err := io.ReadFull(cn.c, rest); err != nil {
			return frame{}, err
		}
		hdr := append(head, rest...)
		n := binary.BigEndian.Uint32(hdr[12:])
		if n < 8 || n > 1<<20 {
			return frame{}, errors.New("tuya: bad frame length")
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(cn.c, body); err != nil {
			return frame{}, err
		}
		if cn.version == "3.4" {
			return unpack34(cn.key, hdr, body, true)
		}
		if cn.version != "3.3" {
			return frame{}, ErrUnsupported
		}
		if crc32.ChecksumIEEE(append(hdr, body[:n-8]...)) != binary.BigEndian.Uint32(body[n-8:]) {
			return frame{}, errors.New("tuya: bad checksum")
		}
		f := frame{cmd: binary.BigEndian.Uint32(hdr[8:])}
		payload := body[:n-8]
		if len(payload) >= 4 {
			f.retcode = binary.BigEndian.Uint32(payload)
			f.payload = payload[4:]
		}
		return f, nil
	}
	return frame{}, errors.New("tuya: unknown frame")
}

// dps extracts {"dps": {...}} from a status-carrying frame.
func (cn *conn) dps(f frame) map[string]any {
	p := f.payload
	if bytes.HasPrefix(p, []byte("3.")) && len(p) >= versionHdrSize {
		p = p[versionHdrSize:]
	}
	if cn.version == "3.3" && len(p) > 0 && len(p)%16 == 0 {
		dec, err := ecbDecrypt(cn.key, p)
		if err != nil {
			return nil
		}
		p = dec
	}
	p = bytes.TrimSpace(p)
	if len(p) == 0 || p[0] != '{' {
		return nil
	}
	var msg struct {
		DPS  map[string]any `json:"dps"`
		Data struct {
			DPS map[string]any `json:"dps"`
		} `json:"data"`
	}
	if json.Unmarshal(p, &msg) != nil {
		return nil
	}
	if msg.DPS != nil {
		return msg.DPS
	}
	return msg.Data.DPS
}

// ---- AES-ECB for 3.3 ----

func ecbEncrypt(key, plain []byte) []byte {
	block, _ := aes.NewCipher(key)
	pad := 16 - len(plain)%16
	buf := append(append([]byte{}, plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	out := make([]byte, len(buf))
	for i := 0; i < len(buf); i += 16 {
		block.Encrypt(out[i:i+16], buf[i:i+16])
	}
	return out
}

func ecbDecrypt(key, enc []byte) ([]byte, error) {
	block, _ := aes.NewCipher(key)
	out := make([]byte, len(enc))
	for i := 0; i < len(enc); i += 16 {
		block.Decrypt(out[i:i+16], enc[i:i+16])
	}
	pad := int(out[len(out)-1])
	if pad == 0 || pad > 16 {
		return nil, errors.New("bad padding")
	}
	return out[:len(out)-pad], nil
}

// IsOn reads a switch data point (default "1").
func IsOn(dps map[string]any, dp string) (bool, bool) {
	if dp == "" {
		dp = "1"
	}
	v, ok := dps[dp].(bool)
	return v, ok
}

// SwitchDP returns the data point that switches a device, from the tinytuya
// wizard's mapping (switch_1, switch, switch_led), defaulting to "1".
func SwitchDP(mapping map[string]struct {
	Code string `json:"code"`
}) string {
	for _, want := range []string{"switch_1", "switch", "switch_led"} {
		for dp, m := range mapping {
			if strings.EqualFold(m.Code, want) {
				return dp
			}
		}
	}
	return "1"
}
