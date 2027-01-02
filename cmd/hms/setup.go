package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hms/internal/backup"
	"hms/internal/edge"
	"hms/internal/hotel"
	"hms/internal/hotelicon"
	"hms/internal/qr"
	"hms/internal/update"
)

// Exit codes of "hms edge -setup-only". The Windows setup program
// (deploy/windows/GHMS.iss) has a message for each: never change a number.
var exitCodes = map[string]int{
	edge.WhyCodeWrong:   10,
	edge.WhyCodeUsed:    11,
	edge.WhyCodeExpired: 12,
	edge.WhyNoInternet:  13,
	edge.WhyUnreachable: 14,
	edge.WhyClock:       15,
	edge.WhyDataInUse:   16,
	edge.WhyPassword:    17,
	edge.WhyRestore:     18,
	edge.WhyTooMany:     19,
}

func exitCode(err error) int {
	if n := exitCodes[edge.Why(err)]; n != 0 {
		return n
	}
	return 1
}

// The setup program can't write to another program's input, so it hands the
// code and password over in the environment, which only this process and an
// administrator can read. A command line can be read by every program.
const (
	envCode     = "HMS_SETUP_CODE"
	envPassword = "HMS_SETUP_PASSWORD"
)

// secretInput fills in a code and a first password that were kept off the
// command line: from standard input with -pair -, or from the environment
// for setup.
func secretInput(in io.Reader, setup bool, code, password *string) error {
	fromEnv := func(name string, to *string) {
		if v := os.Getenv(name); v != "" && *to == "" && setup {
			*to = v
		}
		os.Unsetenv(name) // not for the programs this one starts
	}
	if *code == "-" {
		lines := bufio.NewReader(io.LimitReader(in, 4<<10))
		read := func() string {
			s, _ := lines.ReadString('\n')
			return strings.TrimRight(s, "\r\n")
		}
		if *code = strings.TrimSpace(read()); *code == "" {
			return errors.New("no connection code on standard input")
		}
		if pw := read(); pw != "" && *password == "" {
			*password = pw
		}
	}
	fromEnv(envCode, code)
	fromEnv(envPassword, password)
	return nil
}

// runSetup answers the Windows setup program's questions, one "name=value"
// on each line. Nothing here changes the hotel's records.
func runSetup(args []string) error {
	if len(args) == 0 {
		return errors.New("used by the Windows setup program: hms setup look|check|port|wait|backup|icon|qr")
	}
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	data := fs.String("data", "", "the hotel's data folder")
	to := fs.String("to", "", "backup, icon, qr: the file to write")
	cloud := fs.String("cloud", "https://ghms.ng", "check: the platform")
	text := fs.String("text", "", "qr: the address")
	port := fs.Int("port", 8080, "port: the one wanted; wait: the one to ask")
	limit := fs.Duration("for", 90*time.Second, "wait: how long")
	old := fs.Bool("old", false, "wait: a version from before it could say who it is will do")
	fs.Parse(args[1:])
	ctx := context.Background()
	switch args[0] {
	case "look":
		return look(ctx, os.Stdout, *data)
	case "check":
		return check(ctx, os.Stdout, *data, *cloud, *port)
	case "icon":
		return icon(ctx, os.Stdout, *data, *to)
	case "qr":
		f, err := os.Create(*to)
		if err != nil {
			return err
		}
		if err := qr.PNG(f, *text); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	case "port":
		free, by := freePort(*port)
		if free == 0 {
			return errors.New("no free port was found")
		}
		fmt.Printf("port=%d\nbusy=%s\n", free, by)
		return nil
	case "wait":
		build, err := waitFor(ctx, *port, *limit, *old)
		if err != nil {
			return err
		}
		fmt.Printf("build=%d\naddress=%s\n", build, edge.StaffAddress(*port))
		return nil
	case "backup":
		if *data == "" || *to == "" {
			return errors.New("give both -data DIR and -to FILE")
		}
		if err := os.MkdirAll(filepath.Dir(*to), 0o700); err != nil {
			return err
		}
		return backup.CopyDB(ctx, filepath.Join(*data, "hotel.db"), *to)
	}
	return errors.New("unknown question: " + args[0])
}

// look says what a data folder holds, and the newest build that has run on
// it: the program updates itself by keeping signed copies there.
func look(ctx context.Context, out io.Writer, data string) error {
	f, err := hotel.Look(ctx, filepath.Join(data, "hotel.db"))
	if err != nil {
		return err
	}
	var build uint64
	if b, err := os.ReadFile(filepath.Join(update.Folder(data), "active")); err == nil {
		if v, _, err := update.Verify(update.Key(), update.Target(), b); err == nil {
			build = v
		}
	}
	yes := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	name := strings.Map(func(r rune) rune { // one line, whatever the name has in it
		if r < ' ' {
			return ' '
		}
		return r
	}, f.Hotel)
	_, err = fmt.Fprintf(out, "exists=%d\nlinked=%d\nrestoring=%d\nstaff=%d\nshift=%d\nnewer=%d\nbuild=%d\nhotel=%s\n",
		yes(f.Exists), yes(f.Linked), yes(f.Restoring), f.Staff, yes(f.ShiftOpen), yes(f.Newer), build, plainLetters(name))
	return err
}

// check looks over the computer before anything is changed (T253). Every
// answer is one that the setup program has a sentence for.
func check(ctx context.Context, out io.Writer, data, cloud string, port int) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	reached := make(chan string, 1)
	go func() {
		err := edge.Reach(ctx, cloud)
		switch {
		case err == nil:
			reached <- "ok"
		case edge.Why(err) != "":
			reached <- edge.Why(err)
		default:
			reached <- edge.WhyUnreachable
		}
	}()
	records := "none"
	db := filepath.Join(data, "hotel.db")
	if st, err := os.Stat(db); err == nil {
		records = "ok"
		if err := hotel.Whole(ctx, db); err != nil && ctx.Err() == nil {
			records = "damaged"
		}
		fmt.Fprintf(out, "records_mb=%d\n", st.Size()>>20)
	}
	free, by := freePort(port)
	_, err := fmt.Fprintf(out, "records=%s\nmemory_mb=%d\nport=%d\nbusy=%s\nnet=%s\n", records, memoryMB(), free, by, <-reached)
	return err
}

// plainLetters writes a name so that it reaches the setup program whole: what
// Windows passes between the two loses letters such as Ọ (T253). Setup turns
// \xe1\xbb\x8c, the letter as a file has it, back into the letter.
func plainLetters(s string) string {
	var b strings.Builder
	for i := range len(s) {
		if c := s[i]; c < ' ' || c > '~' || c == '\\' {
			fmt.Fprintf(&b, `\x%02x`, c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// icon writes the hotel's own icon, and says what to call it on the desktop.
func icon(ctx context.Context, out io.Writer, data, to string) error {
	f, err := hotel.Look(ctx, filepath.Join(data, "hotel.db"))
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "label=%s\ninitials=%s\n", plainLetters(hotelicon.Label(f.Hotel)), hotelicon.Initials(f.Hotel))
	if to == "" {
		return nil
	}
	var b bytes.Buffer
	if err := hotelicon.WriteICO(&b, f.Hotel); err != nil {
		return err
	}
	return os.WriteFile(to, b.Bytes(), 0o644)
}

// freePort is the wanted port, or the next free one after it with the name of
// the program that has the wanted one.
func freePort(want int) (int, string) {
	free := func(p int) bool {
		if len(listener(p)) > 0 {
			return false
		}
		l, err := net.Listen("tcp", ":"+strconv.Itoa(p))
		if err != nil {
			return false
		}
		l.Close()
		return true
	}
	if free(want) {
		return want, ""
	}
	by := "another program"
	if who := listener(want); len(who) > 0 {
		by = who[0]
	}
	for p := want + 1; p < want+100 && p < 65536; p++ {
		if free(p) {
			return p, by
		}
	}
	return 0, by
}

// waitFor asks our own program on this computer until it answers. Another
// program on the same port doesn't count. With old, a version that has no
// /healthz yet is known by its staff app.
func waitFor(ctx context.Context, port int, limit time.Duration, old bool) (uint64, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	c := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}}
	get := func(path string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d%s", port, path), nil)
		if err != nil {
			return nil, err
		}
		return c.Do(req)
	}
	for {
		if res, err := get("/healthz"); err == nil {
			var said struct {
				App   string `json:"app"`
				Build uint64 `json:"build"`
			}
			err := json.NewDecoder(io.LimitReader(res.Body, 4<<10)).Decode(&said)
			res.Body.Close()
			if err == nil && res.StatusCode == http.StatusOK && said.App == "ghms" {
				return said.Build, nil
			}
		}
		if old {
			if res, err := get("/"); err == nil {
				page, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10))
				res.Body.Close()
				if res.StatusCode == http.StatusOK && strings.Contains(string(page), "Hotel staff") {
					return 0, nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return 0, errors.New("the hotel system did not answer")
		case <-time.After(300 * time.Millisecond):
		}
	}
}
