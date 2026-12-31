package guide

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"hms/internal/guide/made"
	"hms/internal/store"
)

// madeDirectory fills a guide with n made-up hotels in real towns.
func madeDirectory(t testing.TB, seed int64, n int) *Store {
	t.Helper()
	g := open(t)
	places := []made.Place{}
	for _, p := range Places {
		places = append(places, made.Place(p))
	}
	if err := made.Fill(g.DB, seed, n, Key, places); err != nil {
		t.Fatal(err)
	}
	if err := store.Count(context.Background(), g.DB); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestAtLeast(t *testing.T) {
	for _, c := range []struct {
		right, n int
		want     float64
	}{{299, 299, .99003}, {298, 298, .98999}, {200, 200, .98513}, {995, 1000, .98952}, {0, 10, 0}, {1, 1, .05}} {
		if got := AtLeast(c.right, c.n); math.Abs(got-c.want) > 2e-5 {
			t.Errorf("%d of %d: %.5f, want %.5f", c.right, c.n, got, c.want)
		}
	}
}

func TestSearchQuestionsAreTheSameEveryTime(t *testing.T) {
	g := madeDirectory(t, 5, 1200)
	a, err := g.SearchQuestions(ctx, 9, 60, "dev")
	b, _ := g.SearchQuestions(ctx, 9, 60, "dev")
	h, _ := g.SearchQuestions(ctx, 9, 60, "holdout")
	if err != nil || len(a) == 0 || fmt.Sprint(a) != fmt.Sprint(b) {
		t.Fatal("not the same", err)
	}
	seen := map[int64]bool{}
	for _, q := range a {
		seen[q.Hotel] = true
	}
	for _, q := range h {
		if q.Hotel != 0 && seen[q.Hotel] {
			t.Fatalf("hotel %d is in both halves", q.Hotel)
		}
	}
	if p, err := ReadPeopleQuestions(strings.NewReader("Question,Hotel\nthat place by the bridge,12\n,\n")); err != nil || len(p) != 1 || p[0].Hotel != 12 {
		t.Error(p, err)
	}
	if _, err := ReadPeopleQuestions(strings.NewReader("a,b\n1,2")); err == nil {
		t.Error("columns must be named")
	}
}

// TestSearchReport prints the scores and the speed:
//
//	HMS_SEARCHCHECK=dev go test -run TestSearchReport -v ./internal/guide/
//	HMS_SEARCHCHECK=holdout HMS_SEARCHSIZES=8000,20000,50000,100000 …
func TestSearchReport(t *testing.T) {
	part := os.Getenv("HMS_SEARCHCHECK")
	if part == "" {
		t.Skip("set HMS_SEARCHCHECK=dev or holdout to measure")
	}
	seed := map[string]int64{"dev": 1, "holdout": 20261230}[part] // another directory too, with other made-up names
	g := madeDirectory(t, seed, 8000)
	qs, err := g.SearchQuestions(ctx, seed, 1500, part)
	if err != nil {
		t.Fatal(err)
	}
	list, err := g.ScoreSearch(ctx, qs, g.AskAsPage())
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	WriteScores(&b, list, part == "dev")
	t.Logf("directory seed %d, %d questions, sha256 %x\n%s", seed, len(qs), sha256.Sum256([]byte(fmt.Sprintf("%+v", qs))), b.String())
	for _, s := range strings.Split(os.Getenv("HMS_SEARCHSIZES"), ",") {
		if n, _ := strconv.Atoi(s); n > 0 {
			searchSpeed(t, n)
		}
	}
}

var speedAsks = []struct{ name, q string }{
	{"exact name", ""}, {"one shared word", "royal hotel"}, {"two typos", "harmny hotell ibadn"}, {"place", "hotels in port harcourt"}, {"state", "lagos"},
	{"place and facility", "hotels with swimming pool in enugu"}, {"nothing like it", "zzqqxx wwvvkk"}, {"a long paste", strings.Repeat("golden palm royal harmony ", 8)}, {"odd signs", `"*) OR 1=1; -- %_ NEAR(`},
}

func searchSpeed(t *testing.T, n int) {
	g := madeDirectory(t, 7, n)
	ask := g.AskAsPage()
	var name string
	g.DB.QueryRow(`SELECT name||' '||city FROM hotels WHERE id=101`).Scan(&name)
	start := time.Now()
	ask(ctx, "warm up", 24)
	first := time.Since(start)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&after)
	g.find.Store(nil)
	runtime.GC()
	runtime.ReadMemStats(&before)
	t.Logf("%d hotels, first search after a change: %s, memory kept %.1f MB", n, first.Round(time.Millisecond), float64(after.HeapAlloc-before.HeapAlloc)/1e6)
	ask(ctx, "warm up", 24)
	for _, a := range speedAsks {
		if a.q == "" {
			a.q = name
		}
		var took []time.Duration
		for range 40 {
			at := time.Now()
			if _, err := ask(ctx, a.q, 24); err != nil {
				t.Fatal(err)
			}
			took = append(took, time.Since(at))
		}
		sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
		ms := func(i int) float64 { return float64(took[i].Microseconds()) / 1000 }
		t.Logf("  %-20s p50 %7.2f  p95 %7.2f  p99 %7.2f ms", a.name, ms(19), ms(37), ms(39))
	}
	for _, q := range []string{"go", "roy", "port h"} {
		at := time.Now()
		for range 40 {
			g.Suggest(ctx, q, 8)
		}
		t.Logf("  suggest %-12q mean %6.2f ms", q, float64(time.Since(at).Microseconds())/40000)
	}
}
