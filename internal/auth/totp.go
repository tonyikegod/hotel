package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"time"
)

// Codes from an authenticator app (RFC 6238: SHA-1, 6 digits, 30 seconds),
// which is what Google Authenticator and the others use.

// NewTOTPSecret makes the key to put in the app.
func NewTOTPSecret() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b), nil
}

// TOTP is the code for one 30-second step.
func TOTP(secret string, step int64) (string, error) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	h := hmac.New(sha1.New, key)
	h.Write(msg[:])
	sum := h.Sum(nil)
	at := sum[19] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[at:])&0x7fffffff)%1000000), nil
}

// CheckTOTP accepts the code of now, the step before or the step after, if it
// is newer than the last one used. It returns the step, to be remembered.
func CheckTOTP(secret, code string, now time.Time, last int64) (int64, bool) {
	step := now.Unix() / 30
	for _, s := range []int64{step, step - 1, step + 1} {
		want, err := TOTP(secret, s)
		if err == nil && s > last && subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return s, true
		}
	}
	return 0, false
}
