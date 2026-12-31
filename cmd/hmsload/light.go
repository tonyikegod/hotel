package main

// A light stand-in for a hotel PC (T104). A real one (internal/edge) costs
// this tool about a megabyte and four files, so one machine can't run
// thousands. A light one speaks the same protocol over the same connections:
// it signs up, pairs, keeps its long poll open and pushes a batch of changes
// about once per -activity. To the VPS it looks the same, with two
// differences: it has no rooms of its own to book, so guests only look at
// its page, and its pushes after the first are activity-log lines, not
// bookings.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hms/internal/hotel"
	"hms/internal/link"
)

type lightPC struct {
	token, ip string
	seq       int64
	client    *http.Client
}

// One pool for all of them: each holds one connection open for its poll.
var lightHTTP = &http.Transport{MaxIdleConnsPerHost: 1 << 20, MaxIdleConns: 0, IdleConnTimeout: 5 * time.Minute}

// firstSync is what every light hotel sends first: a room type and its
// rooms, taken from a real hotel database.
func firstSync(ctx context.Context) ([]hotel.Change, error) {
	if *light == 0 {
		return nil, nil
	}
	dir, err := os.MkdirTemp("", "hmsload")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	h, err := hotel.Open(filepath.Join(dir, "hotel.db"))
	if err != nil {
		return nil, err
	}
	defer h.Close()
	rt, err := h.SaveRoomType(ctx, hotel.RoomType{Name: "Standard", RateKobo: 25_000_00, Capacity: 2, SellOnline: true})
	if err != nil {
		return nil, err
	}
	for n := 1; n <= *rooms; n++ {
		if _, err := h.SaveRoom(ctx, hotel.Room{Number: strconv.Itoa(100 + n), RoomTypeID: rt.ID, Active: true}); err != nil {
			return nil, err
		}
	}
	return h.ChangesAfter(ctx, 0, 500)
}

func registerOnly(ctx context.Context, i int) (*simHotel, error) {
	done := filepath.Join(*dataDir, slugOf(i)+".registered")
	if _, err := os.Stat(done); err == nil {
		return &simHotel{slug: slugOf(i)}, nil
	}
	if _, err := signUp(ctx, slugOf(i), i); err != nil {
		return nil, err
	}
	return &simHotel{slug: slugOf(i)}, os.WriteFile(done, nil, 0o600)
}

func startLight(ctx context.Context, i int, first []hotel.Change) (*simHotel, error) {
	p := &lightPC{ip: fmt.Sprintf("10.200.%d.%d", i/250, i%250+1), client: &http.Client{Timeout: time.Minute, CheckRedirect: sameOrigin, Transport: lightHTTP}}
	file := filepath.Join(*dataDir, slugOf(i)+".light")
	if b, err := os.ReadFile(file); err == nil {
		p.token = string(b)
	} else {
		code, err := signUp(ctx, slugOf(i), i)
		if err != nil {
			return nil, err
		}
		var res link.PairResponse
		if err := p.post(ctx, link.PathPair, link.PairRequest{Code: code, Label: "light"}, &res); err != nil {
			return nil, err
		}
		p.token = res.Token
		if err := os.WriteFile(file, []byte(p.token), 0o600); err != nil {
			return nil, err
		}
	}
	var st link.State
	if err := p.do(ctx, http.MethodGet, link.PathState, nil, &st); err != nil {
		return nil, err
	}
	p.seq = st.LastSeq
	if p.seq == 0 {
		if err := p.push(ctx, first); err != nil {
			return nil, err
		}
	}
	go p.poll(ctx)
	return &simHotel{slug: slugOf(i), light: p}, nil
}

func (p *lightPC) poll(ctx context.Context) {
	for ctx.Err() == nil {
		var got link.PollResponse
		if err := p.do(ctx, http.MethodGet, link.PathPoll, nil, &got); err != nil {
			sleepCtx(ctx, time.Duration(500+rand.IntN(1500))*time.Millisecond)
			continue
		}
		var out link.ReplyBatch
		for _, r := range got.Requests {
			out.Responses = append(out.Responses, link.Response{ID: r.ID, Code: "invalid", Error: "a light hotel has nothing to book"})
		}
		if len(out.Responses) > 0 {
			p.post(ctx, link.PathReply, out, nil)
		}
	}
}

func (p *lightPC) push(ctx context.Context, list []hotel.Change) error {
	var st link.State
	if err := p.post(ctx, link.PathChanges, link.ChangeBatch{Changes: list}, &st); err != nil {
		return err
	}
	p.seq = st.LastSeq
	return nil
}

// desk pushes about as many changed rows as a desk booking with a payment.
func (p *lightPC) desk(ctx context.Context, st *stats) {
	sleepCtx(ctx, rand.N(*activity))
	for ctx.Err() == nil {
		at := time.Now().UTC().Format(time.RFC3339)
		var list []hotel.Change
		for k := int64(1); k <= 6; k++ {
			id := p.seq + k
			data, _ := json.Marshal(map[string]any{"id": id, "staff_id": 0, "staff_name": "load test", "action": "booking_created",
				"subject": "BK-LOAD", "details": "a light hotel's change", "created_at": at})
			list = append(list, hotel.Change{Seq: id, Entity: "audit_log", EntityID: id, Op: "upsert", Data: data, CreatedAt: at})
		}
		t0 := time.Now()
		err := p.push(ctx, list)
		if ctx.Err() != nil {
			return
		}
		st.record("sync from a hotel PC", time.Since(t0), 200, err)
		sleepCtx(ctx, *activity/2+rand.N(*activity))
	}
}

func (p *lightPC) post(ctx context.Context, path string, in, out any) error {
	return p.do(ctx, http.MethodPost, path, in, out)
}

func (p *lightPC) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, *cloudURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("X-Forwarded-For", p.ip)
	req.Header.Set("Content-Type", "application/json")
	if p.token != "" {
		req.Header.Set("Authorization", "Bearer "+p.token)
	}
	res, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		return errors.New(path + ": " + res.Status + " " + strings.TrimSpace(string(b)))
	}
	if out == nil || len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, out)
}
