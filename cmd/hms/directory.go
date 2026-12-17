package main

import (
	"context"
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
	return errors.New("choose -inspect, -import or -work")
}
