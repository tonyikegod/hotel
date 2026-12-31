// Command hms runs either side of the system:
//
//	hms cloud   the VPS: signups, booking pages, owner API, hotel links
//	hms edge    the hotel server: staff API on the hotel network, works offline
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"hms/internal/update"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	_ "time/tzdata" // time zones on Windows hotel PCs too

	"hms/internal/auth"
	"hms/internal/backup"
	"hms/internal/cloud"
	"hms/internal/edge"
	"hms/internal/hotel"
	"hms/internal/importer"
)

var restartRequested atomic.Bool

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "setup":
		err = runSetup(os.Args[2:])
	case "doctor":
		err = runDoctor(os.Args[2:])
	case "cloud":
		err = runCloud(os.Args[2:])
	case "edge":
		err = runEdge(os.Args[2:])
	case "import":
		err = runImport(os.Args[2:])
	case "directory":
		err = runDirectory(os.Args[2:])
	case "locate":
		err = runLocate(os.Args[2:])
	case "search":
		err = runSearch(os.Args[2:])
	case "restore":
		err = runRestore(os.Args[2:])
	default:
		usage()
	}
	if restartRequested.Load() {
		os.Exit(update.Restart)
	}
	if err != nil {
		slog.Error("stopped", "err", err)
		os.Exit(exitCode(err))
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  hms doctor [-vps] [-data DIR] [-check]
  hms cloud [-data DIR] [-listen ADDR] [-domain ghms.ng] [-public-url https://ghms.ng] [-trust-proxy] [-backup-dir DIR|off]
            hms cloud -data DIR -create-admin EMAIL   (platform admin for /admin/; password from HMS_ADMIN_PASSWORD or typed)
            (set HMS_SECRET to a random string of 32+ characters; while changing it, put the
             old one in HMS_SECRET_PREVIOUS so nobody is logged out (see README);
             HMS_PAYSTACK_SECRET and HMS_PAYSTACK_WEBHOOK_SECRET to take payments;
             HMS_TELEGRAM_TOKEN and HMS_TELEGRAM_BOT for owner alerts;
             HMS_TERMII_KEY/_SENDER/_CHANNEL/_URL and HMS_SMTP_HOST/_PORT/_USER/_PASS/_FROM for guest messages;
             HMS_BACKUP_S3_ENDPOINT/_REGION/_BUCKET/_PREFIX/_ACCESS_KEY/_SECRET_KEY to copy backups off the VPS)
  hms edge  [-data DIR] [-listen ADDR] [-cloud https://ghms.ng -pair CODE [-restore]] [-admin-password PW] [-backup-dir DIR|off]
            (-pair - reads the code, and then the first admin password, from standard input, where no other
             program can see them; with -setup-only the exit code says what went wrong: see README)
  hms import -dump old_hotel.sql [-data DIR] [-dry-run]
            (bring a hotel over from the old MySQL system; stop the hotel server first)
  hms directory [-data DIR] [-work | -inspect FILE [-table T] | -import hotels|contacts|images -file NAME [-table T] [-dry-run]]
            (the hotel guide: look at an export file, import one from <data>/guide/inbox, or do the waiting imports)
  hms search check|why [flags]
            (how well search finds the hotels of the directory; "hms search" alone says more)
  hms locate COMMAND [flags]
            (find hotels' positions on our own copy of OpenStreetMap; "hms locate" alone lists the commands)
  hms restore -from BACKUP -data DIR
            (put a backup back into a new, empty data folder; BACKUP is a hotel.db copy
             or a backup folder such as backups/2026-12-12; refuses a folder that has data)`)
	os.Exit(2)
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func runCloud(args []string) error {
	fs := flag.NewFlagSet("cloud", flag.ExitOnError)
	data := fs.String("data", env("HMS_DATA", "./data-cloud"), "data directory")
	listen := fs.String("listen", env("HMS_LISTEN", "127.0.0.1:8080"), "listen address (Caddy proxies to this)")
	domain := fs.String("domain", env("HMS_BASE_DOMAIN", ""), "platform domain for <slug>.<domain> pages")
	publicURL := fs.String("public-url", env("HMS_PUBLIC_URL", "http://localhost:8080"), "public URL of the platform")
	linkDays, _ := strconv.Atoi(os.Getenv("HMS_LINK_DAYS"))      // days after check-out a guest's private link works; unset is for good
	helpKeep, _ := strconv.Atoi(os.Getenv("HMS_HELP_KEEP_DAYS")) // days the words of a closed request for help are kept; unset is for good
	openHotels, _ := strconv.Atoi(os.Getenv("HMS_OPEN_HOTELS"))  // advanced: by default set by the memory
	trustProxy := fs.Bool("trust-proxy", env("HMS_TRUST_PROXY", "") == "1", "trust X-Forwarded-For (behind Caddy)")
	backupDir := fs.String("backup-dir", env("HMS_BACKUP_DIR", ""), `nightly backups (default <data>/backups; "off" to disable)`)
	adminRole := fs.String("role", "", "with -create-admin: super, reviewer (directory records), support, finance or marketing; a new admin is super, an existing one keeps their role")
	createAdmin := fs.String("create-admin", "", "create a platform admin with this email (or reset its password) and exit; "+
		"the password comes from HMS_ADMIN_PASSWORD or is typed in")
	fs.Parse(args)

	if *createAdmin != "" {
		return runCreateAdmin(*data, *createAdmin, *adminRole)
	}

	// The VPS builds the program from the source, which has no signing key in
	// it. It needs the public half to check releases before it offers them.
	if update.PublicKey == "" {
		update.PublicKey = os.Getenv("HMS_RELEASE_PUBLIC")
	}
	cfg := cloud.Config{
		ReleaseSource: os.Getenv("HMS_RELEASE_SOURCE"),
		DataDir:       *data, BaseDomain: *domain, PublicURL: *publicURL,
		OpenHotels: openHotels, LinkDays: linkDays, HelpKeepDays: helpKeep, ReviewAppeals: os.Getenv("HMS_REVIEW_APPEALS") == "1",
		Secret: os.Getenv("HMS_SECRET"), TrustProxy: *trustProxy,
		PreviousSecrets: strings.Split(os.Getenv("HMS_SECRET_PREVIOUS"), ","),
		BackupDir:       backupFolder(*backupDir, *data),
	}
	if key := os.Getenv("HMS_PAYSTACK_SECRET"); key != "" {
		cfg.Paystack = &cloud.Paystack{Secret: key, WebhookSecret: os.Getenv("HMS_PAYSTACK_WEBHOOK_SECRET")}
	}
	if key := os.Getenv("HMS_TERMII_KEY"); key != "" || os.Getenv("HMS_TERMII_URL") != "" || os.Getenv("HMS_TERMII_WHATSAPP_DEVICE") != "" {
		cfg.SMS = &cloud.Termii{WhatsAppDevice: os.Getenv("HMS_TERMII_WHATSAPP_DEVICE"), WhatsAppTemplates: os.Getenv("HMS_TERMII_WHATSAPP_TEMPLATES"), APIKey: key, Sender: os.Getenv("HMS_TERMII_SENDER"), Channel: os.Getenv("HMS_TERMII_CHANNEL"),
			BaseURL: os.Getenv("HMS_TERMII_URL")}
	}
	if host := os.Getenv("HMS_SMTP_HOST"); host != "" {
		cfg.Mail = &cloud.Mailer{Host: host, Port: os.Getenv("HMS_SMTP_PORT"), User: os.Getenv("HMS_SMTP_USER"),
			Pass: os.Getenv("HMS_SMTP_PASS"), From: os.Getenv("HMS_SMTP_FROM")}
	}
	if bucket := os.Getenv("HMS_BACKUP_S3_BUCKET"); bucket != "" {
		cfg.BackupS3 = &backup.S3{Endpoint: os.Getenv("HMS_BACKUP_S3_ENDPOINT"), Region: os.Getenv("HMS_BACKUP_S3_REGION"),
			Bucket: bucket, Prefix: os.Getenv("HMS_BACKUP_S3_PREFIX"),
			AccessKey: os.Getenv("HMS_BACKUP_S3_ACCESS_KEY"), SecretKey: os.Getenv("HMS_BACKUP_S3_SECRET_KEY")}
		if cfg.BackupDir == "" {
			return errors.New("HMS_BACKUP_S3_* uploads the nightly backup, so nightly backups must be on (not -backup-dir off)")
		}
	}
	if tok := os.Getenv("HMS_TELEGRAM_TOKEN"); tok != "" {
		cfg.Telegram = &cloud.Telegram{Token: tok}
		cfg.TelegramBot = os.Getenv("HMS_TELEGRAM_BOT")
	}
	s, err := cloud.New(cfg)
	if err != nil {
		return err
	}
	defer s.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s.Start(ctx)
	slog.Info("cloud listening", "addr", *listen, "public_url", *publicURL, "domain", *domain, "paystack", cfg.Paystack != nil)
	return serve(ctx, *listen, s)
}

func runEdge(args []string) error {
	fs := flag.NewFlagSet("edge", flag.ExitOnError)
	data := fs.String("data", env("HMS_DATA", "./data-hotel"), "data directory")
	listen := fs.String("listen", env("HMS_LISTEN", ":8080"), "listen address on the hotel network")
	cloudURL := fs.String("cloud", env("HMS_CLOUD_URL", ""), "platform URL (needed only when pairing)")
	pair := fs.String("pair", "", `one-time pairing code from signup or the owner dashboard; "-" reads it, and the admin password on the next line, from standard input`)
	adminPW := fs.String("admin-password", "", "password for the first admin account (default: random)")
	restore := fs.Bool("restore", false, "fill this new, empty machine from the cloud copy (replacing a dead hotel PC)")
	setupOnly := fs.Bool("setup-only", false, "pair (and restore) then exit, without serving; used by installers")
	backupDir := fs.String("backup-dir", env("HMS_BACKUP_DIR", ""), `nightly backups (default <data>/backups; "off" to disable)`)
	fs.Parse(args)
	if err := secretInput(os.Stdin, *setupOnly, pair, adminPW); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var restart func()
	updateAt := env("HMS_UPDATE_TIME", "") // "" = this hotel's own time between 02:00 and 04:59
	if update.Key() != nil && update.Current() > 0 && !*setupOnly && *pair == "" {
		if _, err := time.Parse("15:04", updateAt); updateAt != "" && err != nil {
			return errors.New("HMS_UPDATE_TIME must be HH:MM")
		}
		if os.Getenv(update.Child) == "" {
			return update.Supervise(ctx, update.Folder(*data))
		}
		restart = func() { restartRequested.Store(true); stop() }
	}
	tuyaPort, _ := strconv.Atoi(os.Getenv("HMS_TUYA_PORT")) // advanced: default 6668
	s, err := edge.New(ctx, edge.Config{DataDir: *data, Listen: *listen, Restart: restart, UpdateTime: updateAt, CloudURL: *cloudURL, PairCode: *pair, AdminPassword: *adminPW,
		Restore: *restore, TuyaPort: tuyaPort, BackupDir: backupFolder(*backupDir, *data)})
	if err != nil {
		return err
	}
	defer s.Close()
	if s.GeneratedPassword != "" {
		fmt.Printf("\n  First login:  username admin   password %s\n  Write this down and change it.\n\n", s.GeneratedPassword)
	}
	if *setupOnly {
		if s.AdminName != "" && s.AdminName != "admin" {
			fmt.Printf("  Sign in with username %s and the password chosen now.\n", s.AdminName)
		}
		fmt.Println("  Setup complete. Start the HMS service (or run without -setup-only).")
		return nil
	}
	s.Start(ctx)
	slog.Info("hotel server listening", "addr", *listen)
	return serve(ctx, *listen, s)
}

// backupFolder turns the -backup-dir flag into a folder: empty means
// <data>/backups, "off" disables nightly backups.
func backupFolder(flagValue, data string) string {
	switch flagValue {
	case "":
		return filepath.Join(data, "backups")
	case "off":
		return ""
	}
	return flagValue
}

func serve(ctx context.Context, addr string, h http.Handler) error {
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	srv := &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second, // above the 20 s long poll
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}
	errc := make(chan error, 1)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	if ready := os.Getenv(update.Child); ready != "" {
		if err := os.WriteFile(ready, []byte("ready"), 0600); err != nil {
			listener.Close()
			return err
		}
	}
	go func() { errc <- srv.Serve(listener) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shut, done := context.WithTimeout(context.Background(), 25*time.Second)
	defer done()
	if err := srv.Shutdown(shut); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

func runImport(args []string) error {
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	dump := fs.String("dump", "", "SQL export of the old system (mysqldump or phpMyAdmin)")
	data := fs.String("data", env("HMS_DATA", "./data-hotel"), "hotel server data directory")
	dry := fs.Bool("dry-run", false, "only show what would be imported")
	fs.Parse(args)
	if *dump == "" {
		return errors.New("give the export file with -dump")
	}
	f, err := os.Open(*dump)
	if err != nil {
		return err
	}
	defer f.Close()
	d, err := importer.ParseDump(f)
	if err != nil {
		return fmt.Errorf("reading %s: %w", *dump, err)
	}
	if err := os.MkdirAll(*data, 0o750); err != nil {
		return err
	}
	h, err := hotel.Open(filepath.Join(*data, "hotel.db"))
	if err != nil {
		return err
	}
	defer h.Close()
	ctx := context.Background()
	if n, _ := h.StaffCount(ctx); n == 0 && !*dry {
		pw := auth.RandomToken(9)
		id, err := h.CreateStaff(ctx, "admin", pw, "admin")
		if err == nil {
			err = h.RequirePasswordChange(ctx, id)
		}
		if err != nil {
			return err
		}
		fmt.Printf("Created admin login: admin / %s (you will be asked to change it at first login)\n", pw)
	}
	res, err := importer.Run(ctx, h, d, *dry)
	if err != nil {
		return err
	}
	if *dry {
		fmt.Println("Dry run: nothing written. This would be imported:")
	} else {
		fmt.Println("Imported:")
	}
	keys := make([]string, 0, len(res.Counts))
	for k := range res.Counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("  %-12s %d\n", k, res.Counts[k])
	}
	if len(res.Warnings) > 0 {
		fmt.Println("\nPlease check:")
		for _, w := range res.Warnings {
			fmt.Println("  - " + w)
		}
	}
	if len(res.Logins) > 0 {
		fmt.Println("\nStaff logins (old passwords cannot be moved; give each person theirs and ask them to change it):")
		for _, l := range res.Logins {
			fmt.Printf("  %-16s %-12s %s   (%s)\n", l.Username, l.Role, l.Password, l.Name)
		}
	}
	if !*dry {
		fmt.Println("\nNext: start the hotel server. If it is paired, everything uploads to the cloud copy automatically.")
	}
	return nil
}

func runRestore(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ExitOnError)
	from := fs.String("from", "", "backup to restore: a hotel.db copy, or a backup folder (backups/YYYY-MM-DD)")
	data := fs.String("data", "", "new, empty data folder to restore into")
	fs.Parse(args)
	if *from == "" || *data == "" {
		return errors.New("give both -from BACKUP and -data DIR")
	}
	ctx := context.Background()
	res, err := edge.RestoreBackup(ctx, *from, *data)
	if err != nil {
		return err
	}
	fmt.Printf("Restored %d file(s) into %s:\n", len(res.Files), *data)
	for _, f := range res.Files {
		fmt.Println("  " + f)
	}
	if res.Kind == "cloud" {
		fmt.Printf("and %d booking-page photo file(s) into %s\n", res.Media, filepath.Join(*data, "media"))
	}
	if res.Kind == "hotel" {
		fmt.Println("\nNext: start the hotel server with -data " + *data + ".")
		fmt.Println("If this hotel is linked to the cloud and the internet works, restoring from the cloud copy")
		fmt.Println("(hms edge -cloud URL -pair NEW-CODE -restore) is usually newer than a local backup.")
	} else {
		fmt.Println("\nNext: start hms cloud with -data " + *data + ". Hotel servers upload anything newer when they reconnect.")
	}
	return nil
}

// runCreateAdmin makes a platform admin account for /admin/. The password is
// read from HMS_ADMIN_PASSWORD, or from the terminal, never from a flag (flags
// show up in the process list and shell history).
func runCreateAdmin(data, email, role string) error {
	pw := os.Getenv("HMS_ADMIN_PASSWORD")
	if pw == "" {
		fmt.Fprint(os.Stderr, "Password for "+email+" (at least 10 characters): ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return errors.New("no password given")
		}
		pw = strings.TrimRight(line, "\r\n")
	}
	a, created, err := cloud.CreateAdminAccount(context.Background(), data, email, pw)
	if err != nil {
		return err
	}
	if role != "" {
		if err := cloud.SetAdminRole(context.Background(), data, a.ID, role); err != nil {
			return err
		}
	}
	if created {
		fmt.Printf("Admin %s created. Log in at <public URL>/admin/\n", a.Email)
	} else {
		fmt.Printf("Password changed for admin %s. If they used an authenticator app, they must set it up again.\n", a.Email)
	}
	return nil
}
