package main

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hms/internal/tuya"
)

func runDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	vps := fs.Bool("vps", false, "run on the VPS only, to inspect external services")
	dir := fs.String("data", env("HMS_DATA", "./data-hotel"), "hotel PC data directory")
	live := fs.Bool("check", false, "make read-only test calls to configured services")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("use hms doctor -help")
	}
	d := doctor{out: os.Stdout, live: *live}
	if *vps {
		d.cloud()
	} else if err := d.pc(*dir); err != nil {
		return err
	}
	if d.failed {
		return errors.New("some checks failed")
	}
	return nil
}

type doctor struct {
	out          io.Writer
	live, failed bool
}

func (d *doctor) report(name string, configured bool, check func(context.Context) bool) {
	result := "not configured"
	if configured {
		result = "configured"
		if d.live {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			result = "OK"
			if !check(ctx) {
				result = "check failed"
				d.failed = true
			}
		}
	}
	fmt.Fprintf(d.out, "%s — %s\n", name, result)
}

func probe(location, token string) func(context.Context) bool {
	return func(ctx context.Context) bool {
		req, err := http.NewRequestWithContext(ctx, "GET", location, nil)
		if err != nil {
			return false
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := c.Do(req)
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode >= 200 && res.StatusCode < 300
	}
}
func (d *doctor) cloud() {
	key := os.Getenv("HMS_PAYSTACK_SECRET")
	d.report("Subscription Paystack account", key != "", probe("https://api.paystack.co/balance", key))
	key = os.Getenv("HMS_TERMII_KEY")
	base := strings.TrimRight(env("HMS_TERMII_URL", "https://api.ng.termii.com"), "/")
	d.report("Termii messaging account", key != "" && os.Getenv("HMS_TERMII_SENDER") != "", func(ctx context.Context) bool {
		return strings.HasPrefix(base, "https://") && probe(base+"/api/get-balance?api_key="+url.QueryEscape(key), "")(ctx)
	})
	key = os.Getenv("HMS_TELEGRAM_TOKEN")
	d.report("Telegram bot", key != "", probe("https://api.telegram.org/bot"+key+"/getMe", ""))
	host, port := os.Getenv("HMS_SMTP_HOST"), env("HMS_SMTP_PORT", "587")
	d.report("SMTP server", host != "" && os.Getenv("HMS_SMTP_FROM") != "", func(ctx context.Context) bool { return smtpCheck(ctx, host, port) })
}
func smtpCheck(ctx context.Context, host, port string) bool {
	addr := net.JoinHostPort(host, port)
	var conn net.Conn
	var err error
	if port == "465" {
		dialer := tls.Dialer{Config: &tls.Config{ServerName: host}}
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	} else {
		var dialer net.Dialer
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return false
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(6 * time.Second))
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return false
	}
	defer c.Close()
	return c.Noop() == nil
}

func (d *doctor) pc(dir string) error {
	path := filepath.Join(dir, "hotel.db")
	if _, err := os.Stat(path); err != nil {
		return errors.New("cannot find hotel.db, check -data")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return errors.New("cannot open hotel.db")
	}
	defer db.Close()
	var base string
	if err := db.QueryRow("SELECT value FROM meta WHERE key='cloud_url'").Scan(&base); err != nil && err != sql.ErrNoRows {
		return errors.New("cannot read hotel settings")
	}
	d.report("Paired VPS", base != "", probe(strings.TrimRight(base, "/")+"/healthz", ""))
	rows, err := db.Query("SELECT id,device_id,local_key,ip,version FROM power_devices ORDER BY id")
	if err != nil {
		return errors.New("cannot read device settings")
	}
	defer rows.Close()
	for rows.Next() {
		var dev tuya.Device
		var id int64
		if rows.Scan(&id, &dev.ID, &dev.Key, &dev.IP, &dev.Version) != nil {
			return errors.New("invalid power device")
		}
		dev.Port, _ = strconv.Atoi(os.Getenv("HMS_TUYA_PORT"))
		dev.Timeout = 3 * time.Second
		d.report(fmt.Sprintf("Power device %d", id), dev.Key != "" && dev.IP != "", func(ctx context.Context) bool { _, err := dev.Status(ctx); return err == nil })
	}
	if rows.Err() != nil {
		return errors.New("cannot read device settings")
	}
	printers, err := db.Query("SELECT value FROM meta WHERE key GLOB 'kitchen_printer_[0-9]*' AND value!='' ORDER BY key")
	if err != nil {
		return errors.New("cannot read printer settings")
	}
	defer printers.Close()
	for i := 1; printers.Next(); i++ {
		var addr string
		if printers.Scan(&addr) != nil {
			return errors.New("invalid printer")
		}
		d.report(fmt.Sprintf("Kitchen printer %d", i), true, func(ctx context.Context) bool {
			if net.ParseIP(addr) != nil {
				addr = net.JoinHostPort(addr, "9100")
			}
			var dialer net.Dialer
			c, e := dialer.DialContext(ctx, "tcp", addr)
			if e != nil {
				return false
			}
			c.Close()
			return true
		})
	}
	if printers.Err() != nil {
		return errors.New("cannot read printer settings")
	}
	return nil
}
