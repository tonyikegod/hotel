package edge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hms/internal/hotel"
	"hms/internal/link"
)

var errUnauthorized = errors.New("the VPS rejected this hotel server's token (was another machine paired?)")

// cloudError is the platform's refusal.
type cloudError struct {
	msg    string
	status int
	code   string
}

func (e *cloudError) Error() string { return e.msg }

func (s *Server) linkConfig(ctx context.Context) (string, string) {
	url, _ := s.Hotel.Meta(ctx, "cloud_url")
	token, _ := s.Hotel.Meta(ctx, "edge_token")
	return url, token
}

// do calls the VPS. body and out may be nil.
func (s *Server) do(ctx context.Context, method, path string, body, out any) error {
	base, token := s.linkConfig(ctx)
	if base == "" {
		base = s.cfg.CloudURL
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized && path != link.PathPair {
		return errUnauthorized
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
		return &cloudError{fmt.Sprintf("%s %s: %d %s", method, path, resp.StatusCode, e.Error), resp.StatusCode, e.Code}
	}
	if path != link.PathPair {
		s.setLink(true, nil) // any answer from the VPS means we are reachable
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	io.Copy(io.Discard, resp.Body)
	return nil
}

func (s *Server) pair(ctx context.Context) error {
	if err := s.reach(ctx); err != nil {
		return err
	}
	var pr link.PairResponse
	err := s.do(ctx, http.MethodPost, link.PathPair, link.PairRequest{Code: NormalCode(s.cfg.PairCode), Label: s.cfg.Label}, &pr)
	if err != nil {
		return pairFailed(ctx, s.cfg.CloudURL, err)
	}
	if s.cfg.Restore {
		// Until the records are here, this computer must not start as the
		// hotel's: it would be an empty one.
		if err := s.Hotel.SetMeta(ctx, hotel.MetaRestoring, "1"); err != nil {
			return err
		}
	}
	for k, v := range map[string]string{
		"cloud_url":   strings.TrimRight(s.cfg.CloudURL, "/"),
		"edge_token":  pr.Token,
		"tenant_slug": pr.TenantSlug,
		"tenant_name": pr.TenantName,
	} {
		if err := s.Hotel.SetMeta(ctx, k, v); err != nil {
			return err
		}
	}
	s.log.Info("paired with the cloud", "hotel", pr.TenantName, "slug", pr.TenantSlug)
	return nil
}

// restore downloads the VPS copy into this empty machine.
func (s *Server) restore(ctx context.Context) error {
	client := *s.client
	client.Timeout = 5 * time.Minute // a big hotel can be a few MB
	saved := s.client
	s.client = &client
	defer func() { s.client = saved }()
	var snap link.Snapshot
	if err := s.do(ctx, http.MethodGet, link.PathSnapshot, nil, &snap); err != nil {
		return err
	}
	if err := s.Hotel.Restore(ctx, snap.Rows, snap.LastSeq); err != nil {
		return err
	}
	s.log.Info("restored from the cloud copy", "rows", len(snap.Rows), "seq", snap.LastSeq)
	return nil
}

func (s *Server) setLink(ok bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ok {
		s.lastPollOK = time.Now()
		s.linkErr = ""
	} else if err != nil {
		s.linkErr = err.Error()
	}
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// backoff grows to max with jitter, so 200 hotels coming back after an ISP
// outage do not all reconnect in the same second.
func backoff(attempt int, max time.Duration) time.Duration {
	d := time.Second << min(attempt, 6)
	if d > max {
		d = max
	}
	return d/2 + rand.N(d/2+1)
}

// pollLoop keeps one request open to the VPS. That open request is what
// makes the VPS treat the hotel as online; the VPS also uses it to pass
// online booking requests here.
func (s *Server) pollLoop(ctx context.Context) {
	fails := 0
	for ctx.Err() == nil {
		var pr link.PollResponse
		err := s.do(ctx, http.MethodGet, link.PathPoll+"?"+link.PollSeq+"="+s.lastChange(ctx), nil, &pr)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.setLink(false, err)
			fails++
			wait := backoff(fails, 30*time.Second)
			if errors.Is(err, errUnauthorized) {
				wait = time.Minute
			}
			s.log.Warn("cloud unreachable; online booking paused", "err", err, "retry_in", wait.Round(time.Second))
			sleep(ctx, wait)
			continue
		}
		if fails > 0 {
			s.log.Info("cloud reachable again; online booking resumed")
		}
		fails = 0
		s.setLink(true, nil)
		if len(pr.Requests) == 0 {
			continue
		}
		resps := make([]link.Response, 0, len(pr.Requests))
		for _, req := range pr.Requests {
			resps = append(resps, s.handle(ctx, req))
		}
		// The work is done here, so a lost answer is worth a second try: the
		// guest is waiting for it. The VPS ignores one it already has.
		err = s.do(ctx, http.MethodPost, link.PathReply, link.ReplyBatch{Responses: resps}, nil)
		if err != nil && !errors.Is(err, errUnauthorized) {
			sleep(ctx, 500*time.Millisecond)
			err = s.do(ctx, http.MethodPost, link.PathReply, link.ReplyBatch{Responses: resps}, nil)
		}
		if err != nil {
			// The VPS caller will time out; any hold we made expires by itself.
			s.log.Warn("could not send replies", "err", err)
		}
	}
}

// lastChange is what a poll says about this hotel's records.
func (s *Server) lastChange(ctx context.Context) string {
	s.mu.Lock()
	stuck := s.syncBlocked != ""
	s.mu.Unlock()
	seq, err := s.Hotel.LastChangeSeq(ctx)
	if stuck || err != nil {
		return link.PollStuck
	}
	return strconv.FormatInt(seq, 10)
}

// handle runs one request from the VPS against the local database.
func (s *Server) handle(ctx context.Context, req link.Request) link.Response {
	var result any
	var err error
	switch req.Method {
	case link.MethodHold, link.MethodHoldParty:
		var p hotel.HoldRequest
		if err = json.Unmarshal(req.Params, &p); err == nil {
			if off, _ := s.Hotel.Meta(ctx, "online_booking"); off == "off" {
				err = hotel.ErrClosed
			} else {
				result, err = s.Hotel.Hold(ctx, p, s.cfg.HoldTTL)
			}
		}
	case link.MethodHoldRooms:
		var p hotel.HoldRoomsRequest
		if err = json.Unmarshal(req.Params, &p); err == nil {
			if off, _ := s.Hotel.Meta(ctx, "online_booking"); off == "off" {
				err = hotel.ErrClosed
			} else {
				result, err = s.Hotel.HoldRooms(ctx, p, s.cfg.HoldTTL)
			}
		}
	case link.MethodConfirm:
		var p link.ConfirmParams
		if err = json.Unmarshal(req.Params, &p); err == nil {
			by := p.By
			if by == "" {
				by = "online"
			}
			result, err = s.Hotel.ConfirmBy(ctx, p.Ref, p.PaymentRef, p.AmountKobo, hotel.Actor{Name: by})
		}
	case link.MethodRelease:
		var p link.RefParams
		if err = json.Unmarshal(req.Params, &p); err == nil {
			result, err = s.Hotel.Release(ctx, p.Ref)
		}
	case link.MethodSyncBlocks:
		var p hotel.FeedBlocks
		if err = json.Unmarshal(req.Params, &p); err == nil {
			result, err = s.Hotel.SyncBlocks(ctx, p)
		}
	case link.MethodAvailability:
		var p link.AvailabilityParams
		if err = json.Unmarshal(req.Params, &p); err == nil {
			result, err = s.Hotel.Availability(ctx, p.CheckIn, p.CheckOut, true)
		}
	default:
		err = &hotel.Error{Code: "invalid", Msg: "unknown method " + req.Method}
	}
	resp := link.Response{ID: req.ID}
	if err != nil {
		resp.Code = hotel.CodeOf(err)
		resp.Error = err.Error()
		if resp.Code == "internal" {
			s.log.Error("online request failed", "method", req.Method, "err", err)
			resp.Error = "the hotel's system had an internal error"
		}
		return resp
	}
	resp.Result, _ = json.Marshal(result)
	return resp
}

// refreshPushCursor reads the VPS checkpoint before sending or resuming after
// an uncertain upload. A restored VPS may be behind the running hotel PC.
// Replay is safe only when the local change log still covers that position.
func (s *Server) refreshPushCursor(ctx context.Context) (blocked bool, err error) {
	var st struct {
		LastSeq *int64 `json:"last_seq"`
	}
	if err := s.do(ctx, http.MethodGet, link.PathState, nil, &st); err != nil {
		return false, err
	}
	block := func(err error) (bool, error) {
		s.mu.Lock()
		s.syncBlocked = err.Error()
		s.mu.Unlock()
		return true, err
	}
	if st.LastSeq == nil || *st.LastSeq < 0 {
		return block(errors.New("the cloud copy returned an invalid change position; not uploading"))
	}
	seq := *st.LastSeq
	local, err := s.Hotel.LastChangeSeq(ctx)
	if err != nil {
		return block(fmt.Errorf("could not check the local change position: %w", err))
	}
	if err := s.checkRestoredBackup(ctx, seq); err != nil {
		return block(err)
	}
	if seq > local {
		// A replaced or restored older PC must not overwrite the VPS copy.
		return block(fmt.Errorf("the cloud copy is ahead of this machine (cloud %d, local %d). If this PC replaced another, "+
			"run: hms edge -data <new empty folder> -cloud <url> -pair <new code> -restore", seq, local))
	}
	if ok, err := s.Hotel.CanResume(ctx, seq); err != nil || !ok {
		if err != nil {
			return block(fmt.Errorf("could not check the retained change log: %w", err))
		}
		return block(errors.New("The VPS copy predates the retained changes. Restore a newer VPS backup before syncing."))
	}
	s.mu.Lock()
	s.pushedSeq = seq
	s.syncBlocked = ""
	s.mu.Unlock()
	return false, nil
}

// How many changes go up at once.
const pushMost, pushLeast = 500, 20

// pushRetry is the pause after a batch that didn't arrive; tests shorten it.
var pushRetry = 5 * time.Second

// pushLoop ships the change log to the VPS copy, oldest first. Each batch is
// acknowledged with the last change the VPS has applied. After an uncertain
// reply or rejected batch, read the durable checkpoint again rather than
// retrying an obsolete cursor forever. No extra state requests while idle.
func (s *Server) pushLoop(ctx context.Context) {
	fails := 0
	needState := true
	most := pushMost
	var nextCompact time.Time
	compact := func(ack int64) {
		// Compact only after freshly confirming the remote position, not from
		// a possibly stale cursor after an outage.
		if ack <= 0 || time.Now().Before(nextCompact) {
			return
		}
		nextCompact = time.Now().Add(24 * time.Hour)
		if _, err := s.Hotel.CompactChanges(ctx, ack); err != nil && ctx.Err() == nil {
			s.log.Warn("change log cleanup failed", "err", err)
		}
	}
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		if needState {
			blocked, err := s.refreshPushCursor(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				fails++
				wait := backoff(fails, 30*time.Second)
				if blocked {
					s.log.Error("not pushing", "err", err)
					wait = 5 * time.Minute
				}
				sleep(ctx, wait)
				continue
			}
			needState = false
			fails = 0
			s.mu.Lock()
			ack := s.pushedSeq
			s.mu.Unlock()
			compact(ack)
		}
		for ctx.Err() == nil {
			s.mu.Lock()
			after := s.pushedSeq
			s.mu.Unlock()
			batch, err := s.Hotel.ChangesAfter(ctx, after, most)
			if err != nil || len(batch) == 0 {
				break
			}
			var st link.State
			if err := s.do(ctx, http.MethodPost, link.PathChanges, link.ChangeBatch{Changes: batch}, &st); err != nil {
				// On a slow line a full batch may never arrive in time, however
				// often it is sent; a smaller one does.
				most = max(most/2, pushLeast)
				needState = true
				break
			}
			most = min(most*2, pushMost)
			if st.LastSeq <= after || st.LastSeq > batch[len(batch)-1].Seq {
				// Never compact or advance beyond a batch we actually sent.
				needState = true
				break
			}
			s.mu.Lock()
			s.pushedSeq = st.LastSeq
			s.mu.Unlock()
			compact(st.LastSeq)
		}
		if needState {
			// Rate-limit state checks and retries even if desk writes keep
			// waking this process during an outage.
			// Not all hotels in the same moment after the VPS was away.
			sleep(ctx, pushRetry+rand.N(pushRetry*3/5))
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-s.notify:
		case <-tick.C:
		}
	}
}
