package cloud

import (
	"net/http"

	"hms/internal/auth"
	"hms/internal/link"
)

// edgeAuth checks a hotel server's token. The tenant comes from the token,
// never from the request body.
func (s *Server) edgeAuth(next func(http.ResponseWriter, *http.Request, Tenant)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := auth.BearerToken(r.Header.Get("Authorization"))
		if token == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing token"})
			return
		}
		t, err := s.control.TenantForToken(r.Context(), token)
		if err != nil || t.Mode != "edge" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unknown or revoked token"})
			return
		}
		next(w, r, t)
	}
}

func (s *Server) edgePair(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.allow("pair|" + s.network(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many attempts"})
		return
	}
	var req link.PairRequest
	if err := readJSON(w, r, &req, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	t, token, err := s.control.Pair(r.Context(), req.Code, req.Label)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.log.Info("hotel server paired", "tenant", t.Slug, "label", req.Label)
	writeJSON(w, http.StatusOK, link.PairResponse{Token: token, TenantSlug: t.Slug, TenantName: t.Name})
}

func (s *Server) edgePoll(w http.ResponseWriter, r *http.Request, t Tenant) {
	s.noteSeen(r.Context(), t.ID)
	s.hub.Told(t.ID, r.URL.Query().Get(link.PollSeq))
	s.noteTroubles(r.Context(), t, r.URL.Query().Get(link.PollTrouble))
	reqs := s.hub.Poll(r.Context(), t.ID, s.cfg.PollWait)
	if reqs == nil {
		reqs = []link.Request{}
	}
	writeJSON(w, http.StatusOK, link.PollResponse{Requests: reqs})
}

func (s *Server) edgeReply(w http.ResponseWriter, r *http.Request, t Tenant) {
	var batch link.ReplyBatch
	if err := readJSON(w, r, &batch, 4<<20); err != nil {
		s.writeErr(w, err)
		return
	}
	s.hub.Touch(t.ID)
	for _, resp := range batch.Responses {
		s.hub.Deliver(t.ID, resp)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) edgeState(w http.ResponseWriter, r *http.Request, t Tenant) {
	s.hub.Touch(t.ID)
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	seq, err := h.ReplicaSeq(r.Context())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, link.State{LastSeq: seq})
}

func (s *Server) edgeChanges(w http.ResponseWriter, r *http.Request, t Tenant) {
	// After an outage every hotel sends what it did meanwhile at once. Only so
	// much of it is read into memory at a time; the others wait their turn, or
	// are told to come back, and keep their changes until we say we have them.
	done, ok := s.pushes.enter(r.Context(), r.ContentLength)
	if !ok {
		w.Header().Set("Retry-After", "5")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "busy", "error": "many hotels are sending at once; this one's turn comes in a moment"})
		return
	}
	defer done()
	var batch link.ChangeBatch
	if err := readJSON(w, r, &batch, maxPush); err != nil {
		s.writeErr(w, err)
		return
	}
	s.hub.Touch(t.ID)
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	last, err := h.ApplyChanges(r.Context(), batch.Changes)
	if err != nil {
		s.log.Error("apply changes", "tenant", t.Slug, "err", err)
		s.writeErr(w, err)
		return
	}
	for _, ch := range batch.Changes {
		if ch.Entity == "rooms" || ch.Entity == "room_types" {
			s.markListing(t.ID)
			break
		}
	}
	s.kickEvents(t.ID) // the push may have brought hotel events (T28)
	writeJSON(w, http.StatusOK, link.State{LastSeq: last})
}

// edgeSnapshot sends the whole VPS copy to a newly paired hotel PC that is
// replacing a dead one.
func (s *Server) edgeSnapshot(w http.ResponseWriter, r *http.Request, t Tenant) {
	s.hub.Touch(t.ID)
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	rows, last, err := h.Snapshot(r.Context())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.log.Info("snapshot sent for restore", "tenant", t.Slug, "rows", len(rows), "seq", last)
	writeJSON(w, http.StatusOK, link.Snapshot{LastSeq: last, Rows: rows})
}
