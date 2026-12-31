package main

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Only a loopback origin can be a test cloud. Use an SSH tunnel for the
// two-machine drill. Never follow a redirect or a saved pairing off-origin.
func localOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.User == nil && (u.Scheme == "http" || u.Scheme == "https") && net.ParseIP(u.Hostname()).IsLoopback() && u.Port() != "" && raw == u.Scheme+"://"+u.Host
}

func validateLoad() error {
	if !localOrigin(*cloudURL) {
		return errors.New("use an isolated numeric loopback origin with a port")
	}
	if *hotels < 1 || *hotels > 5000 || *light < 0 || *light > *hotels || *idleOnly < 0 || *idleOnly > 20000-*hotels || *rooms < 1 || *rooms > 500 || *activity <= 0 || *duration <= 0 || *duration > 72*time.Hour || *signups < 1 || *signups > 64 {
		return errors.New("invalid population, duration or concurrency")
	}
	for _, rate := range []float64{*views, *searches, *bookings} {
		if math.IsNaN(rate) || rate < 0 || rate > 1000 {
			return errors.New("invalid arrival rate")
		}
	}
	return nil
}

func sameOrigin(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 || !allowed(req) {
		return errors.New("load redirect refused")
	}
	return nil
}

func allowed(r *http.Request) bool {
	return r.URL.User == nil && r.URL.Scheme+"://"+r.URL.Host == *cloudURL
}

// The former negative check missed error pages and a renamed pause notice.
func readyPage(status int, body string) bool {
	return status == 200 && strings.Contains(body, `id="rooms"`) && strings.Contains(body, "✓ Book online") && !strings.Contains(body, "Booking is paused") && !strings.Contains(body, "system is offline")
}

const sampleLimit = 32768

type series struct {
	n       int
	slowest time.Duration
	samples []time.Duration
}

// Uniform reservoir. Counts and maximum stay exact during a 72-hour run.
func (s *series) add(d time.Duration) {
	s.n++
	s.slowest = max(s.slowest, d)
	if len(s.samples) < sampleLimit {
		s.samples = append(s.samples, d)
	} else if i := rand.IntN(s.n); i < sampleLimit {
		s.samples[i] = d
	}
}

func (s *stats) failed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.errs) > 0 || s.counts["desk booking: error"] > 0 || s.counts["desk payment: error"] > 0 || s.counts["load generator saturated"] > 0
}

func (s *stats) errorKey(kind string, status int, err error) string {
	switch {
	case err != nil:
		return kind + ": transport or cancellation"
	case kind == "booking: failed":
		return fmt.Sprintf("booking not confirmed (HTTP %d)", status)
	default:
		return fmt.Sprintf("%s: HTTP %d", kind, status)
	}
}
