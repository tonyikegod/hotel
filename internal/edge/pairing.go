package edge

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hms/internal/hotel"
	"hms/internal/link"
)

// Why a computer could not be connected. The Windows setup program shows a
// message of its own for each (deploy/windows/GHMS.iss), so these are part of
// what "hms edge -setup-only" promises (cmd/hms/setup.go).
const (
	WhyCodeWrong   = link.PairWrong   // no such code
	WhyCodeUsed    = link.PairUsed    // it has connected a computer already
	WhyCodeExpired = link.PairExpired // more than 24 hours old
	WhyTooMany     = "too_many"       // too many tries from this address
	WhyNoInternet  = "no_internet"
	WhyUnreachable = "unreachable" // there is internet, but the platform doesn't answer
	WhyClock       = "clock"       // this computer's date or time is wrong
	WhyDataInUse   = "data_in_use" // the folder has a hotel's records in it
	WhyPassword    = "password"    // the first password is too short
	WhyRestore     = "restore"     // connected, but the records did not all come
)

// SetupError is a failure the person installing can do something about.
type SetupError struct {
	Why string
	Err error
}

func (e *SetupError) Error() string { return e.Err.Error() }
func (e *SetupError) Unwrap() error { return e.Err }

func why(code string, err error) error { return &SetupError{code, err} }

// Why is the reason err carries, or "".
func Why(err error) string {
	var e *SetupError
	if errors.As(err, &e) {
		return e.Why
	}
	return ""
}

// clockSlack is how far this computer's clock may be from the platform's.
// Bookings, bills and codes all go by the clock, so half an hour is a lot.
const clockSlack = 30 * time.Minute

// NormalCode is a connection code the way the platform wrote it, however it
// was typed: small letters, spaces, and with or without the hyphen.
func NormalCode(code string) string { return link.NormalCode(code) }

// Reach says whether this computer can reach the platform now, for the
// system check of the setup program (T253). Nothing is sent but the question.
func Reach(ctx context.Context, cloudURL string) error {
	s := &Server{cfg: Config{CloudURL: cloudURL}, client: &http.Client{Timeout: 12 * time.Second}}
	return s.reach(ctx)
}

// reach looks at the platform before a code is spent on it. A code works
// once, so what can be found wrong first is.
func (s *Server) reach(ctx context.Context) error {
	base := strings.TrimRight(s.cfg.CloudURL, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/healthz", nil)
	if err != nil {
		return why(WhyUnreachable, err)
	}
	res, err := s.client.Do(req)
	if err != nil {
		return whyNot(ctx, base, err)
	}
	res.Body.Close()
	if at, err := http.ParseTime(res.Header.Get("Date")); err == nil {
		if off := time.Since(at).Abs(); off > clockSlack {
			return why(WhyClock, errors.New("this computer's date or time is wrong: it is "+off.Round(time.Minute).String()+" away from the right time"))
		}
	}
	if res.StatusCode != http.StatusOK {
		// A hotel Wi-Fi that wants a sign-in first answers for everyone.
		return why(WhyUnreachable, errors.New(base+" does not answer as it should"))
	}
	return nil
}

// whyNot tells a computer without internet from a platform that is down.
func whyNot(ctx context.Context, base string, err error) error {
	var cert x509.CertificateInvalidError
	if errors.As(err, &cert) && cert.Reason == x509.Expired {
		return why(WhyClock, err)
	}
	var name *net.DNSError
	if errors.As(err, &name) && !knows(ctx, otherName) {
		return why(WhyNoInternet, err)
	}
	return why(WhyUnreachable, err)
}

// otherName is the address Windows itself looks up to see if there is
// internet. Only its name is asked for; nothing is sent to it.
const otherName = "dns.msftncsi.com"

var knows = func(ctx context.Context, name string) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := net.DefaultResolver.LookupHost(ctx, name)
	return err == nil
}

// pairFailed reads the platform's answer to a code.
func pairFailed(ctx context.Context, base string, err error) error {
	var said *cloudError
	if errors.As(err, &said) {
		switch said.code {
		case link.PairWrong, link.PairUsed, link.PairExpired:
			return why(said.code, errors.New(said.msg))
		}
		switch said.status {
		case http.StatusTooManyRequests:
			return why(WhyTooMany, err)
		case http.StatusBadRequest: // a platform from before the reasons were told apart
			return why(WhyCodeWrong, err)
		}
		return why(WhyUnreachable, err)
	}
	var u *url.Error
	if errors.As(err, &u) {
		return whyNot(ctx, base, err)
	}
	return why(WhyUnreachable, err)
}

// forget removes the empty records a failed first try made, so that the next
// try starts clean: the folder is as it was before.
func forget(dir string, h *hotel.Hotel, madeDir bool) {
	h.Close()
	for _, end := range []string{"", "-wal", "-shm"} {
		os.Remove(filepath.Join(dir, "hotel.db"+end))
	}
	if madeDir {
		os.Remove(dir) // only if it is empty
	}
}
