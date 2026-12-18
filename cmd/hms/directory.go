package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	_ "hms/internal/cloud" // the list of towns that pins are checked against
	"hms/internal/guide"
)

// runDirectory is the hotel guide's worker (T77). It is its own process, so a
// long import never slows the website.
func runDirectory(args []string) error {
	fs := flag.NewFlagSet("directory", flag.ExitOnError)
	data := fs.String("data", env("HMS_DATA", "./data-cloud"), "data directory")
	work := fs.Bool("work", false, "do the waiting imports, then stop")
	inspect := fs.String("inspect", "", "show an export file's fields (no hotel data is printed)")
	kind := fs.String("import", "", "import now: hotels, contacts or images")
	file := fs.String("file", "", "file name in <data>/guide/inbox")
	table := fs.String("table", "", "which table to read in an SQLite file")
	dry := fs.Bool("dry-run", false, "check everything, save nothing")
	publish := fs.Bool("publish-ready", false, "publish every eligible hotel, 500 at a time, with the reason in -basis; with -dry-run, only count")
	basis := fs.String("basis", "", "with -publish-ready: why they may be published, for the history")
	control := fs.String("control", "", "with -publish-ready: the platform's control.db, so a hotel that has joined isn't listed twice")
	counts := fs.Bool("counts", false, "show where every hotel record stands")
	photos := fs.String("photo-list", "", "write photos.jsonl for a folder in the inbox that has one folder of photos for each hotel ID")
	fs.Parse(args)
	g, err := guide.Open(filepath.Join(*data, "guide"))
	if err != nil {
		return err
	}
	defer g.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch {
	case *inspect != "":
		return g.Inspect(ctx, os.Stdout, *inspect, *table)
	case *kind != "":
		id, err := g.Queue(ctx, *kind, *file, *dry, "command line")
		if err != nil {
			return err
		}
		for {
			did, err := g.WorkOne(ctx, *table)
			if err != nil {
				return err
			}
			var status string
			if err := g.DB.QueryRow(`SELECT status FROM imports WHERE id=?`, id).Scan(&status); err != nil {
				return err
			}
			if status == "done" || status == "failed" {
				break
			}
			if !did {
				return errors.New("another import is running. This one waits its turn and runs by itself")
			}
		}
		return g.Report(ctx, os.Stdout, id)
	case *photos != "":
		f, err := g.PhotoFolder(*photos, "photos.jsonl")
		if err != nil {
			return err
		}
		fmt.Printf("%d photos of %d hotels are in photos.jsonl. %d files are of a kind we can't use, %d are unfinished.\n", f.Photos, f.Hotels, f.Unusable, f.Unfinished)
		return nil
	case *publish:
		joined, err := joinedHotels(ctx, *control)
		if err != nil {
			return err
		}
		if err := g.MarkJoined(ctx, joined); err != nil {
			return err
		}
		if !*dry {
			done := 0
			for left := 1; left > 0; {
				m, more, err := g.PublishNext(ctx, "command line", *basis, "")
				if err != nil {
					return err
				}
				if done += m.Changed; m.Changed == 0 && more > 0 {
					return fmt.Errorf("%d hotels could not be published", more)
				}
				left = more
			}
			fmt.Printf("%d hotels now public\n", done)
		}
		return g.Counts(ctx, os.Stdout)
	case *counts:
		return g.Counts(ctx, os.Stdout)
	case *work:
		for {
			did, err := g.WorkOne(ctx, "")
			if ctx.Err() != nil {
				return nil
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, "import failed:", err)
			}
			if !did {
				return nil
			}
		}
	}
	return errors.New("choose -inspect, -import, -photo-list, -publish-ready, -counts or -work")
}

// joinedHotels reads the names of the hotels registered on the platform. It
// opens the platform's database for reading only.
func joinedHotels(ctx context.Context, path string) ([]guide.Joined, error) {
	if path == "" {
		return nil, nil
	}
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path+"?_pragma=query_only(1)&_pragma=busy_timeout(10000)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT name,state FROM tenants`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []guide.Joined
	for rows.Next() {
		var j guide.Joined
		if err := rows.Scan(&j.Name, &j.State); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}
