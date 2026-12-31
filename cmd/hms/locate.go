package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"hms/internal/geoindex"
	"hms/internal/guide"
)

const locateUsage = `usage: hms locate COMMAND [flags]

Finds hotels' positions on our own copy of OpenStreetMap (T111). Everything it
finds is a candidate: a person approves each position in the hotel checker.

On the server with the map file (the scraper VPS):
  index   -pbf nigeria-latest.osm.pbf -out osm-index.db [-workers N]
          make the searchable index once; copy it to <data>/guide/osm-index.db on the VPS

On either server, against a directory folder (-data):
  start   [-pilot | -state S] [-limit N] [-workers N]   put hotels in line
  run     [-index FILE] [-workers N]                    work through the line; Ctrl-C stops safely, run again to go on
  status  [-json]                                       where it stands
  pause | resume | stop
  sample  -run N [-n 25] -out sample.csv                results to check by hand, a few of each class
  accuracy -file sample.csv                             how many of the checked results were right
  pilot-sample [-seed 2026] [-n 200] -out pilot.csv     the 200-hotel map pilot (T175): the same hotels for the
          same seed, spread across stands and states; reads only (docs/map-pilot.md)
  pilot-report [-seed 2026] [-n 200] -file a.csv,b.csv [-out report.md]
          adds the reviewers' files up against that sample
  pilot-sample -cohort exact [-seed S] [-n 299] [-exclude pilot.csv] -out audit.csv
          the certification audit: only checked building pins, the pilot's hotels left out;
          writes audit.csv.manifest.txt with the seed, cohort fingerprint and population
  pilot-report -cohort exact [-seed S] [-n 299] [-exclude pilot.csv] -file a.csv,b.csv
          exact-pin precision with its one-sided 95% bound; refused if the cohort changed
  inventory -out hotels.csv                             every hotel's grade and where its position came from;
          reads only, no phones or people's names
  compare -run N -file overture.geojsonseq -out compare.csv
          look for the run's hotels in Overture Places too; changes nothing (docs/locate.md)
  overture -file overture.geojsonseq [-pilot | -state S] [-limit N]
          look in Overture Places instead of our map, as a finished run to try and apply
  copy    -out guide-copy.db                            a copy of the directory, to match on the other server
  export  -run N -out results.jsonl                     carry results to the other server
  import  -file results.jsonl                           bring them in as a finished run

On the VPS:
  apply   -run N [-dry-run]                             make candidate pins; copies the directory first
  undo    -run N                                        take the run's candidates back`

func runLocate(args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(os.Stderr, locateUsage)
		os.Exit(2)
	}
	cmd := args[0]
	fs := flag.NewFlagSet("locate "+cmd, flag.ExitOnError)
	data := fs.String("data", env("HMS_DATA", "./data-cloud"), "data directory (the directory is in <data>/guide)")
	pbf := fs.String("pbf", "", "the OpenStreetMap extract, .osm.pbf")
	out := fs.String("out", "", "file to write")
	file := fs.String("file", "", "file to read")
	index := fs.String("index", env("HMS_OSM_INDEX", ""), "the map index (default <data>/guide/osm-index.db)")
	workers := fs.Int("workers", 2, "how many at once")
	pilot := fs.Bool("pilot", false, "50 hotels with a street address from each of "+strings.Join(guide.PilotStates, ", "))
	state := fs.String("state", "", "one state only")
	limit := fs.Int("limit", 0, "at most this many hotels")
	run := fs.Int64("run", 0, "which run")
	n := fs.Int("n", 25, "results of each class")
	dry := fs.Bool("dry-run", false, "check and count, change nothing")
	asJSON := fs.Bool("json", false, "print JSON")
	seed := fs.Int64("seed", 2026, "pilot: which draw")
	cohort := fs.String("cohort", "", "pilot: \"exact\" for the certification audit of checked building pins")
	exclude := fs.String("exclude", "", "pilot: a sample file whose hotels are left out (the audit is a fresh holdout)")
	manifest := fs.String("manifest", "", "pilot-report -cohort exact: the audit's manifest; the report is refused if the pins changed since")
	fs.Parse(args[1:])
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	who := "command line"
	if u := os.Getenv("USER"); u != "" {
		who = "command line (" + u + ")"
	}

	if cmd == "index" {
		if *pbf == "" || *out == "" {
			return errors.New("give -pbf and -out")
		}
		start, last := time.Now(), time.Time{}
		st, err := geoindex.Build(ctx, *pbf, *out, *workers, func(stage string, done int64) {
			if time.Since(last) > 5*time.Second {
				last = time.Now()
				fmt.Printf("%s: %d (%s, %s of memory)\n", stage, done, time.Since(start).Round(time.Second), mb(heap()))
			}
		})
		if err != nil {
			return err
		}
		fmt.Printf("Done: %s. Most memory used: %s.\nCopy %s to the VPS, to <data>/guide/osm-index.db.\n", st, mb(heap()), *out)
		return nil
	}
	if cmd == "accuracy" {
		return accuracy(*file)
	}

	g, err := guide.Open(filepath.Join(*data, "guide"))
	if err != nil {
		return err
	}
	defer g.Close()
	switch cmd {
	case "pilot-sample", "pilot-report":
		if *cohort == "exact" {
			return auditCmd(ctx, g, cmd, *seed, *n, *exclude, *file, *out, *manifest)
		}
		return pilotCmd(ctx, g, cmd, *seed, *n, *file, *out)
	case "inventory":
		if *out == "" {
			return errors.New("give -out hotels.csv")
		}
		f, err := os.Create(*out)
		if err != nil {
			return err
		}
		count, err := g.WriteInventory(ctx, f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		fmt.Printf("%d hotels in %s. Nothing in the directory was changed.\n", count, *out)
		return nil
	case "start":
		id, count, err := g.StartLocate(ctx, who, guide.LocateScope{Pilot: *pilot, State: *state, Limit: *limit, Workers: *workers})
		if err != nil {
			return err
		}
		fmt.Printf("Run %d: %d hotels in line. Work through it with: hms locate run -data %s\n", id, count, *data)
	case "run":
		p := *index
		if p == "" {
			p = filepath.Join(*data, "guide", "osm-index.db")
		}
		x, err := geoindex.Open(p)
		if err != nil {
			return err
		}
		defer x.Close()
		fmt.Println("Map:", x.Label())
		start := time.Now()
		done := make(chan struct{})
		go func() {
			t := time.NewTicker(10 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-done:
					return
				case <-t.C:
					if line, err := statusLine(context.Background(), g); err == nil {
						fmt.Println(line, "·", mb(heap()), "of memory")
					}
				}
			}
		}()
		count, err := g.LocateWork(ctx, x, *workers, 0)
		close(done)
		secs := time.Since(start).Seconds()
		fmt.Printf("%d hotels in %.0fs (%.1f a second) with %d workers on %d CPUs; most memory used %s.\n", count, secs, float64(count)/max(secs, 0.001), *workers, runtime.NumCPU(), mb(heap()))
		if line, e := statusLine(context.Background(), g); e == nil {
			fmt.Println(line)
		}
		if ctx.Err() != nil {
			fmt.Println("Stopped. Run the same command again to go on from here.")
			return nil
		}
		return err
	case "status":
		p, err := g.LocateProgress(ctx)
		if err != nil {
			return err
		}
		if *asJSON {
			return json.NewEncoder(os.Stdout).Encode(p)
		}
		line, err := statusLine(ctx, g)
		if err != nil {
			return err
		}
		fmt.Println(line)
		w, _ := p["waiting_review"].(guide.Row)
		fmt.Printf("Every hotel: %v; position approved by a person %v (%v exact to the building). Waiting for a person: high %v, street %v, area %v, conflict %v\n",
			p["hotels"], p["verified"], p["verified_exact"], w[guide.ClassHigh], w[guide.ClassStreet], w[guide.ClassArea], w[guide.ClassConflict])
	case "pause", "resume":
		return g.PauseLocate(ctx, who, cmd == "pause")
	case "stop":
		return g.StopLocate(ctx, who)
	case "sample":
		if *run == 0 || *out == "" {
			return errors.New("give -run and -out")
		}
		return sample(ctx, g, *run, *n, *out)
	case "overture":
		f, err := os.Open(*file)
		if err != nil {
			return errors.New("give -file, the Overture Places file (docs/locate.md)")
		}
		defer f.Close()
		x := indexIfAny(*index, filepath.Join(*data, "guide", "osm-index.db"))
		if x != nil {
			defer x.Close()
		}
		rep, err := g.LocateOverture(ctx, x, who, guide.LocateScope{Pilot: *pilot, State: *state, Limit: *limit}, filepath.Base(*file), f)
		if err != nil {
			return err
		}
		fmt.Print(rep)
		fmt.Printf("Try it first: hms locate apply -data %s -run %d -dry-run\n", *data, rep.Run)
	case "compare":
		if *run == 0 || *file == "" || *out == "" {
			return errors.New("give -run, -file and -out")
		}
		return compare(ctx, g, *run, *file, *index, filepath.Join(*data, "guide", "osm-index.db"), *out)
	case "copy":
		if *out == "" {
			return errors.New("give -out")
		}
		if err := g.CopyTo(ctx, *out); err != nil {
			return err
		}
		fmt.Printf("Copied to %s. On the other server, put it in an empty folder as <folder>/guide/guide.db and use -data <folder>.\n", *out)
	case "export":
		if *run == 0 || *out == "" {
			return errors.New("give -run and -out")
		}
		f, err := os.Create(*out)
		if err != nil {
			return err
		}
		count, err := g.ExportLocate(ctx, *run, f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		fmt.Printf("%d hotels written to %s\n", count, *out)
	case "import":
		f, err := os.Open(*file)
		if err != nil {
			return err
		}
		defer f.Close()
		id, bad, err := g.ImportLocate(ctx, who, filepath.Base(*file), f)
		for why, k := range bad {
			fmt.Printf("Left out, %s: %d\n", why, k)
		}
		if err != nil {
			return err
		}
		fmt.Printf("Run %d is ready. Try it first: hms locate apply -data %s -run %d -dry-run\n", id, *data, id)
	case "apply":
		rep, err := g.ApplyLocate(ctx, who, *run, *dry)
		if err != nil {
			return err
		}
		fmt.Print(rep.String())
		if *dry {
			fmt.Println("Nothing was changed. Without -dry-run the directory is copied first, then the candidates are added.")
		}
	case "undo":
		removed, kept, err := g.UndoLocate(ctx, who, *run)
		if err != nil {
			return err
		}
		fmt.Printf("%d proposed positions removed; %d that a person had already decided stay.\n", removed, kept)
	default:
		fmt.Fprintln(os.Stderr, locateUsage)
		os.Exit(2)
	}
	return nil
}

func statusLine(ctx context.Context, g *guide.Store) (string, error) {
	p, err := g.LocateProgress(ctx)
	if err != nil {
		return "", err
	}
	runs, _ := p["runs"].([]guide.Row)
	if len(runs) == 0 {
		return "No run yet.", nil
	}
	r := runs[0]
	line := fmt.Sprintf("Run %v (%v), %v: %v of %v done, %v failed, %v waiting · high %v, street %v, area %v, conflict %v, not found %v",
		r["id"], r["label"], r["status"], r["done"], r["total"], r["failed"], r["waiting"], r["high"], r["street"], r["area"], r["conflict"], r["unmatched"])
	if r["status"] == "working" {
		line += fmt.Sprintf(" · %v a minute", p["per_minute"])
	}
	if eta, ok := p["eta"].(string); ok {
		if t, err := time.Parse(time.RFC3339, eta); err == nil {
			line += " · should finish about " + t.In(lagos()).Format("15:04 on 2 Jan")
		}
	}
	return line, nil
}

func lagos() *time.Location {
	if l, err := time.LoadLocation("Africa/Lagos"); err == nil {
		return l
	}
	return time.FixedZone("WAT", 3600)
}

func heap() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.Sys
}

func mb(b uint64) string { return fmt.Sprintf("%d MB", b>>20) }

// sample writes a few results of each class for a person to check against
// the satellite view or a visit: the last column is theirs to fill in.
func sample(ctx context.Context, g *guide.Store, run int64, n int, out string) error {
	rows, err := g.DB.QueryContext(ctx, `SELECT * FROM (SELECT i.hotel_id,h.name,h.address,h.city,h.state,i.class,i.score,coalesce(i.lat_e6,0),coalesce(i.lng_e6,0),i.evidence,
	 row_number() OVER (PARTITION BY i.class ORDER BY (i.hotel_id*2654435761)%1000003) k FROM locate_items i JOIN hotels h ON h.id=i.hotel_id WHERE i.run_id=? AND i.status='done') WHERE k<=? ORDER BY 6,1`, run, n)
	if err != nil {
		return err
	}
	defer rows.Close()
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	w.Write([]string{"hotel_id", "name", "address", "town", "state", "class", "score", "lat", "lng", "map", "evidence", "right (yes / no / unsure)"})
	count := 0
	for rows.Next() {
		var id, score, la, lo, k int64
		var name, addr, city, st, class, why string
		if err := rows.Scan(&id, &name, &addr, &city, &st, &class, &score, &la, &lo, &why, &k); err != nil {
			f.Close()
			return err
		}
		link := ""
		if la != 0 {
			link = fmt.Sprintf("https://www.openstreetmap.org/?mlat=%.6f&mlon=%.6f#map=18/%.6f/%.6f", float64(la)/1e6, float64(lo)/1e6, float64(la)/1e6, float64(lo)/1e6)
		}
		w.Write([]string{strconv.FormatInt(id, 10), cell(name), cell(addr), cell(city), st, class, strconv.FormatInt(score, 10), fmt.Sprintf("%.6f", float64(la)/1e6), fmt.Sprintf("%.6f", float64(lo)/1e6), link, cell(why), ""})
		count++
	}
	w.Flush()
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Printf("%d results in %s. Check each against the satellite view, write yes, no or unsure in the last column, then: hms locate accuracy -file %s\n", count, out, out)
	return rows.Err()
}

// indexIfAny opens the map index, or says what is missed without it.
func indexIfAny(index, usual string) *geoindex.Index {
	if index == "" {
		index = usual
	}
	x, err := geoindex.Open(index)
	if err != nil {
		fmt.Println("Without the map index, a hotel's part of town is not checked:", err)
		return nil
	}
	return x
}

func compare(ctx context.Context, g *guide.Store, run int64, file, index, usual, out string) error {
	in, err := os.Open(file)
	if err != nil {
		return err
	}
	defer in.Close()
	x := indexIfAny(index, usual)
	if x != nil {
		defer x.Close()
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	rep, err := g.CompareOverture(ctx, x, run, in, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(out)
		return err
	}
	fmt.Print(rep)
	fmt.Printf("Both answers are side by side in %s.\n", out)
	return nil
}

// cell keeps a spreadsheet from reading a name as a formula.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@", rune(s[0])) {
		return "'" + s
	}
	return s
}

func accuracy(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := csv.NewReader(f)
	head, err := r.Read()
	if err != nil {
		return err
	}
	ci, ai := -1, len(head)-1
	for i, h := range head {
		if h == "class" {
			ci = i
		}
	}
	if ci < 0 {
		return errors.New("this is not a sample file of hms locate")
	}
	type tally struct{ yes, no, unsure, blank int }
	by := map[string]*tally{}
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if len(row) <= ai {
			continue
		}
		t := by[row[ci]]
		if t == nil {
			t = &tally{}
			by[row[ci]] = t
		}
		switch strings.ToLower(strings.TrimSpace(row[ai])) {
		case "yes", "y":
			t.yes++
		case "no", "n":
			t.no++
		case "unsure", "?":
			t.unsure++
		default:
			t.blank++
		}
	}
	for _, c := range []string{guide.ClassHigh, guide.ClassStreet, guide.ClassArea, guide.ClassConflict, guide.ClassUnmatched} {
		t := by[c]
		if t == nil {
			continue
		}
		checked := t.yes + t.no
		line := fmt.Sprintf("%-10s %3d right, %3d wrong, %3d unsure, %3d not checked", c, t.yes, t.no, t.unsure, t.blank)
		if checked > 0 {
			line += fmt.Sprintf(" · %.0f%% right of those checked", float64(t.yes)*100/float64(checked))
		}
		fmt.Println(line)
	}
	fmt.Println("For “unmatched”, “right” means the hotel really isn't on the map. For “conflict”, that one of the positions is right.")
	return nil
}

// pilotCmd draws the map pilot's sample, or adds the reviews up (T175).
// Both only read the directory.
func pilotCmd(ctx context.Context, g *guide.Store, cmd string, seed int64, n int, files, out string) error {
	if n == 25 { // the flag's default is for "sample"; the pilot is 200
		n = 200
	}
	sample, err := g.PilotSample(ctx, seed, n)
	if err != nil {
		return err
	}
	if cmd == "pilot-sample" {
		if out == "" {
			return errors.New("give -out pilot.csv")
		}
		f, err := os.Create(out)
		if err != nil {
			return err
		}
		if err := guide.WritePilotSample(f, sample); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		by := map[string]int{}
		for _, h := range sample {
			by[h.Stand]++
		}
		fmt.Printf("%d hotels written to %s (seed %d).\n", len(sample), out, seed)
		for _, s := range guide.PilotStands {
			if by[s] > 0 {
				fmt.Printf("  %-18s %d\n", s, by[s])
			}
		}
		fmt.Println("Give each reviewer a copy and docs/map-pilot.md. Nothing in the directory was changed.")
		return nil
	}
	if files == "" {
		return errors.New("give -file with the reviewers' files, separated by commas")
	}
	var reviews []guide.PilotReview
	for _, name := range strings.Split(files, ",") {
		f, err := os.Open(strings.TrimSpace(name))
		if err != nil {
			return err
		}
		rs, err := guide.ReadPilotReviews(f)
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		reviews = append(reviews, rs...)
	}
	pop, total, err := g.PilotPopulation(ctx)
	if err != nil {
		return err
	}
	w := io.Writer(os.Stdout)
	if out != "" {
		f, err := os.Create(out)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
	}
	guide.MakePilotReport(sample, reviews).Markdown(w, pop, total, seed)
	return nil
}

// auditCmd is the certification audit (Agent D): draw it, or add it up.
func auditCmd(ctx context.Context, g *guide.Store, cmd string, seed int64, n int, exclude, files, out, manifest string) error {
	if n == 25 {
		n = 299 // the least that can show 99% at 95% with no failures
	}
	skip := map[int64]bool{}
	if exclude != "" {
		f, err := os.Open(exclude)
		if err != nil {
			return err
		}
		skip, err = guide.PilotIDs(f)
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", exclude, err)
		}
	}
	sample, fingerprint, population, err := g.PilotCohort(ctx, seed, n, skip)
	if err != nil {
		return err
	}
	line := fmt.Sprintf("seed %d, cohort %s, %d checked building pins (%d left out from %s), %d drawn", seed, fingerprint, population, len(skip), orNone(exclude), len(sample))
	if cmd == "pilot-sample" {
		if out == "" {
			return errors.New("give -out audit.csv")
		}
		f, err := os.Create(out)
		if err != nil {
			return err
		}
		if err := guide.WritePilotSample(f, sample); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		m := line + "\ndrawn " + time.Now().UTC().Format(time.RFC3339) + "\nRule: unsure, disagreed and not reviewed count as not right. Fix the rule before reviewing; don't change it after.\n"
		if err := os.WriteFile(out+".manifest.txt", []byte(m), 0o644); err != nil {
			return err
		}
		fmt.Println(line)
		if len(sample) < 299 {
			fmt.Println("Fewer than 299 pins: even with none wrong this can't show 99% at 95% confidence. Audit them all and report the cohort as it is.")
		}
		fmt.Println("Manifest:", out+".manifest.txt. Nothing in the directory was changed.")
		return nil
	}
	if files == "" {
		return errors.New("give -file with the reviewers' files, separated by commas")
	}
	if manifest != "" {
		b, err := os.ReadFile(manifest)
		if err != nil {
			return err
		}
		if !strings.Contains(string(b), "cohort "+fingerprint+",") {
			return fmt.Errorf("the pins have changed since the audit was drawn (cohort now %s): report against the manifest's cohort isn't possible; draw a new audit", fingerprint)
		}
	}
	var reviews []guide.PilotReview
	for _, name := range strings.Split(files, ",") {
		f, err := os.Open(strings.TrimSpace(name))
		if err != nil {
			return err
		}
		rs, err := guide.ReadPilotReviews(f)
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		reviews = append(reviews, rs...)
	}
	p := guide.AuditPrecision(sample, reviews)
	w := io.Writer(os.Stdout)
	if out != "" {
		f, err := os.Create(out)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
	}
	verdict := "does NOT show 99%"
	if p.Meets99 {
		verdict = "shows at least 99% (one-sided 95% lower bound)"
	}
	fmt.Fprintf(w, "# Exact-pin audit\n\n%s.\n\n| Measure | Result |\n|---|---|\n", line)
	fmt.Fprintf(w, "| Right, unsure and not reviewed counted as not right | %s |\n| One-sided 95%% bounds | %.4f to %.4f |\n| Right, of those decided | %s |\n| Verdict | %s |\n",
		p.Strict, p.Lower, p.Upper, p.Decided, verdict)
	if !p.Meets99 && p.Strict.In == p.Strict.Of {
		fmt.Fprintf(w, "\nAudit at least %d pins, all right, to show 99%%.\n", p.NeededForFailures)
	} else if !p.Meets99 && p.NeededForFailures > 0 {
		fmt.Fprintf(w, "\nWith %d not right, %d audited pins would be needed to show 99%%, if no more were wrong. Fix the causes first and audit a new sample.\n", p.Strict.In-p.Strict.Of, p.NeededForFailures)
	}
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "no file"
	}
	return s
}
