package edge

import (
	"context"
	"strings"
	"time"

	"hms/internal/staffapi"
)

// routes mounts the staff app (screens + API) at the root of the hotel server.
func (s *Server) routes() {
	s.api = staffapi.New(staffapi.Options{
		Hotel:  s.Hotel,
		Signer: s.signer,
		HotelName: func(ctx context.Context) string {
			name, _ := s.Hotel.Meta(ctx, "tenant_name")
			if name == "" {
				name = "My hotel"
			}
			return name
		},
		VerifyURL: func(ctx context.Context, code string) string { // T132
			slug, _ := s.Hotel.Meta(ctx, "tenant_slug")
			base, _ := s.Hotel.Meta(ctx, "cloud_url")
			if base == "" {
				base = s.cfg.CloudURL
			}
			if slug == "" || base == "" {
				return ""
			}
			return strings.TrimRight(base, "/") + "/h/" + slug + "/v/" + code
		},
		Status:   s.linkStatus,
		Computer: s.computer,
		Restart:  s.cfg.Restart, NeedsRestart: s.restarting.Load,
		Update: func(ctx context.Context) (string, error) { return s.install(ctx, true) },
		OnlineBooking: func(ctx context.Context) bool {
			v, _ := s.Hotel.Meta(ctx, "online_booking")
			return v != "off"
		},
		SetOnlineBooking: func(ctx context.Context, on bool) error {
			v := "on"
			if !on {
				v = "off"
			}
			return s.Hotel.SetMeta(ctx, "online_booking", v)
		},
		Power:   s.power,
		Backups: s.backup,
		Content: edgeContent{s}, // T63
		Help:    edgeHelp{s},    // T190
		Log:     s.log,
	})
}

// linkStatus says how this hotel server is connected to the VPS.
func (s *Server) linkStatus(ctx context.Context) map[string]any {
	url, token := s.linkConfig(ctx)
	slug, _ := s.Hotel.Meta(ctx, "tenant_slug")
	off, _ := s.Hotel.Meta(ctx, "online_booking")
	last, _ := s.Hotel.LastChangeSeq(ctx)
	s.mu.Lock()
	pending := last - s.pushedSeq
	lastPoll := s.lastPollOK
	linkErr := s.linkErr
	if s.syncBlocked != "" {
		linkErr = s.syncBlocked
	}
	s.mu.Unlock()
	var lastContact string
	if !lastPoll.IsZero() {
		lastContact = lastPoll.UTC().Format(time.RFC3339)
	}
	paired := url != "" && token != ""
	if !paired {
		pending = 0
	}
	return map[string]any{
		"guest_help":             s.helpWaiting(),
		"mode":                   "edge",
		"slug":                   slug,
		"paired":                 paired,
		"online":                 s.Online(),
		"last_contact":           lastContact,
		"link_error":             linkErr,
		"changes_waiting_upload": pending,
		"online_booking_live":    paired && off != "off" && s.Online(),
	}
}
