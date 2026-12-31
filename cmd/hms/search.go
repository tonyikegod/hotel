package main

import (
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hms/internal/guide"
	"hms/internal/store"
)

const searchUsage = `hms search: how well search finds the directory's hotels (T187). It only reads.

  check [-part dev|holdout] [-seed 20261230] [-n 1500]   ask questions made from the directory itself
  check -file people.csv     ask people's own questions: a CSV with the columns question,hotel
  people -file people.csv    ask questions people wrote, once, and say whether they show 99% (docs/search-people.md)
  why -q "hotels in Aba"     how a question is read, and the first ten answers with their points
  coverage [-towns]          what the directory has and lacks, by state or by town: counts only
  truth [-state Lagos] [-lga]  what is checked and what isn't, each number with what it is a part of
  work -kind waiting [-state Lagos]  one list of what a person can put right, as CSV
  doubts                     public hotels whose address names another state, or has broken letters, as CSV

Flags for all: -data /var/lib/hms`

// runSearch measures search on the directory it is given (docs/discovery-quality-standard.md).
func runSearch(args []string) error {
	if len(args) == 0 {
		fmt.Println(searchUsage)
		return nil
	}
	fs := flag.NewFlagSet("search", flag.ExitOnError)
	data := fs.String("data", "./data-cloud", "the platform's data folder")
	part := fs.String("part", "dev", "dev (its misses are shown) or holdout (only the numbers)")
	seed := fs.Int64("seed", 20261230, "the same seed asks the same questions")
	n := fs.Int("n", 1500, "questions of each kind, at most")
	file := fs.String("file", "", "people's own questions, as CSV")
	q := fs.String("q", "", "a question")
	misses := fs.Bool("misses", false, "people: say what went wrong; the file can then no longer judge search")
	state := fs.String("state", "", "truth, work: one state")
	lga := fs.Bool("lga", false, "truth: count one state by LGA, not by town")
	kind := fs.String("kind", "wrong", "work: which list (wrong, audit, town, shared, doubles, proof, waiting, upgrade, second, old, phone, address, none, photo)")
	towns := fs.Bool("towns", false, "count by town, not by state")
	fs.Parse(args[1:])
	dir := filepath.Join(*data, "guide")
	if _, err := os.Stat(filepath.Join(dir, "guide.db")); err != nil {
		return fmt.Errorf("no directory in %s", dir) // never make an empty one
	}
	g, err := guide.Open(dir)
	if err != nil {
		return err
	}
	defer g.Close()
	ctx := context.Background()
	switch args[0] {
	case "why":
		if strings.TrimSpace(*q) == "" {
			return errors.New(`give -q "what somebody typed"`)
		}
		return g.Why(ctx, os.Stdout, *q)
	case "coverage":
		book, err := bookable(ctx, *data)
		if err != nil {
			return err
		}
		list, err := g.Inventory(ctx, *towns, book)
		if err != nil {
			return err
		}
		guide.WriteInventory(os.Stdout, list, *towns)
		return nil
	case "doubts":
		list, err := g.Doubts(ctx)
		if err != nil {
			return err
		}
		w := csv.NewWriter(os.Stdout)
		w.Write([]string{"hotel", "name", "address", "town", "state", "why"})
		for _, d := range list {
			w.Write([]string{strconv.FormatInt(d.ID, 10), cell(d.Name), cell(d.Address), cell(d.Town), d.State, d.Why})
		}
		w.Flush()
		return w.Error()
	case "truth":
		st := ""
		if *state != "" {
			if st = guide.State(*state); st == "" {
				return errors.New("-state is one of Nigeria's states")
			}
		}
		t, err := g.TruthOf(ctx, st, map[bool]string{true: "lga"}[*lga])
		if err != nil {
			return err
		}
		guide.WriteTruth(os.Stdout, t)
		return nil
	case "work":
		return g.WriteWork(ctx, os.Stdout, *kind, guide.State(*state), "")
	case "people":
		f, err := os.Open(*file)
		if err != nil {
			return fmt.Errorf("give -file, the people's questions (docs/search-people.md): %w", err)
		}
		defer f.Close()
		set, err := g.ReadPeople(ctx, f)
		if err != nil {
			return err
		}
		rep, err := g.ScorePeople(ctx, set, g.AskAsPage())
		if err != nil {
			return err
		}
		guide.WritePeople(os.Stdout, rep, *misses)
		return nil
	case "check":
	default:
		return errors.New("use check, people, why, coverage, truth, work or doubts")
	}
	var qs []guide.SearchQuestion
	if *file != "" {
		f, err := os.Open(*file)
		if err != nil {
			return err
		}
		qs, err = guide.ReadPeopleQuestions(f)
		f.Close()
		if err != nil {
			return err
		}
	} else {
		if *part != "dev" && *part != "holdout" {
			return errors.New("-part is dev or holdout")
		}
		if qs, err = g.SearchQuestions(ctx, *seed, *n, *part); err != nil {
			return err
		}
	}
	if len(qs) == 0 {
		return errors.New("no questions: is anything published?")
	}
	start := time.Now()
	list, err := g.ScoreSearch(ctx, qs, g.AskAsPage())
	if err != nil {
		return err
	}
	guide.WriteScores(os.Stdout, list, *file != "" || *part == "dev")
	fmt.Printf("%d questions in %s. “at least” is the share we can be 95%% sure of; 99%% needs 299 or more, all right.\n", len(qs), time.Since(start).Round(time.Millisecond))
	return nil
}

// bookable counts the hotels that take bookings here, by state.
func bookable(ctx context.Context, data string) (map[string]int, error) {
	out := map[string]int{}
	path := filepath.Join(data, "control.db")
	if _, err := os.Stat(path); err != nil {
		return out, nil // a copy of the directory alone
	}
	db, err := store.OpenSmall(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT t.state,count(*) FROM tenants t JOIN listings l ON l.tenant_id=t.id WHERE l.ready=1 AND l.hidden_reason='' AND t.suspended=0 AND t.ownership_hold='' AND t.billing_state!='suspended' GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			return nil, err
		}
		out[s] = n
	}
	return out, rows.Err()
}
