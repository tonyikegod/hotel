package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hms/internal/guide"
)

const searchUsage = `hms search: how well search finds the directory's hotels (T187). It only reads.

  check [-part dev|holdout] [-seed 20261230] [-n 1500]   ask questions made from the directory itself
  check -file people.csv     ask people's own questions: a CSV with the columns question,hotel
  why -q "hotels in Aba"     how a question is read, and the first ten answers with their points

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
	case "check":
	default:
		return errors.New("use check or why")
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
