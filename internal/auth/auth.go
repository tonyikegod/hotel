// Package auth has password hashing and signed session tokens, using only
// the Go standard library.
package auth

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Iterations for PBKDF2-HMAC-SHA256 (OWASP guidance). Tests lower it.
var Iterations = 600_000

var b64 = base64.RawURLEncoding

// HashPassword returns "pbkdf2-sha256$iter$salt$hash".
func HashPassword(password string) (string, error) {
	if err := PasswordRule(password); err != nil {
		return "", err
	}
	return HashSecret(password)
}

// PasswordRule says what is wrong with a new password, if anything.
func PasswordRule(password string) error {
	if len(password) < 8 {
		return errors.New("password must be at least 8 characters")
	}
	return nil
}

// HashSecret hashes a short secret the same way, with no length rule: a
// supervisor PIN, whose wrong tries are limited by the caller.
func HashSecret(password string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	key, err := pbkdf2.Key(sha256.New, password, salt, Iterations, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", Iterations, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// CheckPassword reports whether password matches the stored hash.
func CheckPassword(stored, password string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 {
		return false
	}
	salt, err1 := b64.DecodeString(parts[2])
	want, err2 := b64.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

var nobody = sync.OnceValue(func() string { h, _ := HashSecret("nobody has this password"); return h })

// CheckNobody does the work of CheckPassword for a login that doesn't exist,
// so that the time an answer takes doesn't say which logins do.
func CheckNobody(password string) { CheckPassword(nobody(), password) }

// RandomToken returns n random bytes, base64url encoded.
func RandomToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return b64.EncodeToString(b)
}

// HashToken is used to store API tokens and pairing codes: only the hash is
// kept, so a leaked database does not leak working tokens.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Claims carried in a session token.
type Claims struct {
	Kind     string `json:"k"`           // "owner" or "staff"
	TenantID int64  `json:"t,omitempty"` // which hotel (owners)
	UserID   int64  `json:"u"`
	Role     string `json:"r,omitempty"`
	Version  int64  `json:"v,omitempty"` // staff token version; older tokens are refused
	Expires  int64  `json:"e"`
}

// Signer signs and verifies session tokens with HMAC-SHA256.
type Signer struct {
	key []byte
	// old keys still verify tokens (signed before a secret was rotated) until
	// those tokens expire; nothing new is signed with them.
	old [][]byte
}

// NewSigner refuses short or missing secrets, so a forgotten setting can
// never fall back to a guessable default key. Previous secrets, if given,
// keep existing sessions working while the secret is rotated.
func NewSigner(secret string, previous ...string) (*Signer, error) {
	if len(secret) < 32 {
		return nil, errors.New("secret must be at least 32 characters")
	}
	s := &Signer{key: []byte(secret)}
	for _, p := range previous {
		if p == "" || p == secret {
			continue
		}
		if len(p) < 32 {
			return nil, errors.New("previous secret must be at least 32 characters")
		}
		s.old = append(s.old, []byte(p))
	}
	return s, nil
}

// Sign returns a token valid for ttl.
func (s *Signer) Sign(c Claims, ttl time.Duration) string {
	c.Expires = time.Now().Add(ttl).Unix()
	body, _ := json.Marshal(c)
	payload := b64.EncodeToString(body)
	return payload + "." + b64.EncodeToString(s.mac(payload))
}

// Verify checks the signature and expiry.
func (s *Signer) Verify(token string) (Claims, error) {
	var c Claims
	payload, sig, ok := strings.Cut(token, ".")
	if !ok {
		return c, errors.New("malformed token")
	}
	got, err := b64.DecodeString(sig)
	if err != nil || !s.signedByUs(payload, got) {
		return c, errors.New("bad signature")
	}
	body, err := b64.DecodeString(payload)
	if err != nil || json.Unmarshal(body, &c) != nil {
		return c, errors.New("malformed token")
	}
	if time.Now().Unix() > c.Expires {
		return c, errors.New("token expired")
	}
	return c, nil
}

func (s *Signer) mac(payload string) []byte { return macWith(s.key, payload) }

func (s *Signer) signedByUs(payload string, sig []byte) bool {
	if hmac.Equal(sig, s.mac(payload)) {
		return true
	}
	for _, k := range s.old {
		if hmac.Equal(sig, macWith(k, payload)) {
			return true
		}
	}
	return false
}

func macWith(key []byte, payload string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(payload))
	return m.Sum(nil)
}

// BearerToken extracts the token from an Authorization header value.
func BearerToken(header string) string {
	if t, ok := strings.CutPrefix(header, "Bearer "); ok {
		return strings.TrimSpace(t)
	}
	return ""
}
