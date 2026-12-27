package cloud

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"hms/internal/auth"
)

// A Telegram recipient for ordinary alerts is never a report credential.
// A grant belongs to one authenticated owner session version and one bot.
const telegramAccess = ` FROM telegram_reports r JOIN owners o
 ON o.id=r.owner_id AND o.tenant_id=r.tenant_id AND o.version=r.owner_version
 WHERE r.bot_key=? `

func (s *Server) telegramKey(bot botSettings) string {
	if !bot.enabled() {
		return ""
	}
	return s.digest("telegram-bot", bot.Token)
}

func (s *Server) newTelegramPair(ctx context.Context, bot botSettings, chat string) (string, error) {
	code := auth.RandomToken(9)
	now := s.now()
	_, err := s.control.db.ExecContext(ctx, `DELETE FROM telegram_pairings WHERE expires_at<=?`, stamp(now))
	if err != nil {
		return "", err
	}
	_, err = s.control.db.ExecContext(ctx, `INSERT INTO telegram_pairings(chat,code_hash,expires_at) VALUES(?,?,?)
 ON CONFLICT(chat) DO UPDATE SET code_hash=excluded.code_hash,expires_at=excluded.expires_at`,
		chat, s.digest(s.telegramKey(bot), code), stamp(now.Add(10*time.Minute)))
	return code, err
}

func (s *Server) pairTelegram(ctx context.Context, bot botSettings, t Tenant, owner auth.Claims, code string) error {
	tx, err := s.control.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	key := s.telegramKey(bot)
	var chat string
	err = tx.QueryRow(`DELETE FROM telegram_pairings WHERE code_hash=? AND expires_at>? RETURNING chat`,
		s.digest(key, strings.TrimSpace(code)), stamp(s.now())).Scan(&chat)
	if errors.Is(err, sql.ErrNoRows) {
		return bad("Ask the bot for a new /link code in your private chat")
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO telegram_reports(tenant_id,owner_id,owner_version,bot_key,chat,linked_at)
 VALUES(?,?,?,?,?,?) ON CONFLICT(tenant_id) DO UPDATE SET owner_id=excluded.owner_id,
 owner_version=excluded.owner_version,bot_key=excluded.bot_key,chat=excluded.chat,
 linked_at=excluded.linked_at,daily=0,weekly=0,last_daily='',last_weekly=''`,
		t.ID, owner.UserID, owner.Version, key, chat, stamp(s.now()))
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Server) ownerTelegramReports(w http.ResponseWriter, r *http.Request, t Tenant) {
	ctx, bot := r.Context(), s.bot()
	owner, err := s.signer.Verify(auth.BearerToken(r.Header.Get("Authorization")))
	if err != nil || owner.TenantID != t.ID || owner.Kind != "owner" {
		http.Error(w, "Sign in again", http.StatusUnauthorized)
		return
	}
	key := s.telegramKey(bot)
	if r.Method == "POST" {
		var in struct {
			Action string `json:"action"`
			Code   string `json:"code"`
			Daily  bool   `json:"daily"`
			Weekly bool   `json:"weekly"`
		}
		if err := readJSON(w, r, &in, 1024); err != nil {
			s.writeErr(w, err)
			return
		}
		switch {
		case in.Action == "unlink":
			_, err = s.control.db.ExecContext(ctx, `DELETE FROM telegram_reports WHERE tenant_id=?`, t.ID)
		case key == "" || t.Suspended:
			err = bad("Telegram reports are unavailable")
		case in.Action == "link":
			if !s.testAllowed(w, t, "telegram-link") {
				return
			}
			err = s.pairTelegram(ctx, bot, t, owner, in.Code)
		case in.Action == "save":
			var res sql.Result
			res, err = s.control.db.ExecContext(ctx, `UPDATE telegram_reports SET daily=?,weekly=?
 WHERE tenant_id=? AND owner_id=? AND owner_version=? AND bot_key=?`, in.Daily, in.Weekly, t.ID, owner.UserID, owner.Version, key)
			if err == nil {
				if n, _ := res.RowsAffected(); n != 1 {
					err = bad("Link your private chat first")
				}
			}
		default:
			err = bad("Choose link, save or unlink")
		}
		if err != nil {
			s.writeErr(w, err)
			return
		}
	}
	var chat string
	var daily, weekly bool
	err = s.control.db.QueryRowContext(ctx, `SELECT r.chat,r.daily,r.weekly`+telegramAccess+`AND r.tenant_id=? AND o.id=?`, key, t.ID, owner.UserID).Scan(&chat, &daily, &weekly)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chat": chat, "daily": daily, "weekly": weekly})
}

// Never include guest lists, payment references, staff names or free-form
// day-close notes. The detailed reports stay behind the dashboard login.
func (s *Server) telegramSummary(ctx context.Context, t Tenant, kind string) (string, error) {
	h, err := s.hotelDB(t)
	if err != nil {
		return "", err
	}
	now := s.now().In(lagos())
	today, week := reportWindow(now)
	var v reportView
	switch kind {
	case "weekly":
		v, err = s.weeklyReport(ctx, t, h, week)
	case "today":
		v, err = s.dailyReport(ctx, t, h, now.AddDate(0, 0, 1).Format("2006-01-02"))
		v.Title = "Today so far"
	default:
		v, err = s.dailyReport(ctx, t, h, today)
	}
	if err != nil {
		return "", err
	}
	lines := []string{t.Name, v.Title + " · " + v.Subtitle}
	if t.Mode == "edge" && !s.hub.Online(t.ID) {
		lines = append(lines, "Hotel PC offline. Figures reflect the last sync.")
	}
	for _, stat := range v.Stats {
		line := stat.Label + " · " + stat.Value
		if stat.Change != "" {
			line += " (" + stat.Change + ")"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), nil
}

func (s *Server) telegramAuthorized(ctx context.Context, key, chat string, id int64) bool {
	var ok int
	return s.control.db.QueryRowContext(ctx, `SELECT 1`+telegramAccess+`AND r.chat=? AND r.tenant_id=?`, key, chat, id).Scan(&ok) == nil
}

// Only a linked chat can resolve a hotel for a report. Require the slug
// when the owner has linked multiple hotels to the same private chat.
func (s *Server) telegramReportHotel(ctx context.Context, key, chat, slug string) (Tenant, error) {
	rows, err := s.control.db.QueryContext(ctx, `SELECT r.tenant_id`+telegramAccess+`AND r.chat=?
 AND (?='' OR r.tenant_id=(SELECT id FROM tenants WHERE slug=?)) LIMIT 2`, key, chat, slug, slug)
	if err != nil {
		return Tenant{}, err
	}
	defer rows.Close()
	var id int64
	if !rows.Next() || rows.Scan(&id) != nil || rows.Next() || rows.Err() != nil {
		return Tenant{}, fmt.Errorf("choose one linked hotel")
	}
	rows.Close()
	t, err := s.control.TenantByID(ctx, id)
	if err != nil || t.Suspended || billingSuspended(t) {
		return Tenant{}, fmt.Errorf("reports unavailable")
	}
	return t, nil
}

// Use the same Lagos windows as email, with independent opt-ins and claims.
// A failed send gives back its claim. Never hold a query open across network I/O.
func (s *Server) runTelegramReports(ctx context.Context) error {
	bot := s.bot()
	now := s.now().In(lagos())
	if !bot.enabled() || now.Format("15:04") < defaultSendAt {
		return nil
	}
	key := s.telegramKey(bot)
	today, week := reportWindow(now)
	rows, err := s.control.db.QueryContext(ctx, `SELECT r.tenant_id,r.chat,r.daily AND r.last_daily<>?,r.weekly AND r.last_weekly<>?`+
		telegramAccess+`AND ((r.daily AND r.last_daily<>?) OR (r.weekly AND r.last_weekly<>?)) ORDER BY r.tenant_id`, today, week, key, today, week)
	if err != nil {
		return err
	}
	defer rows.Close()
	type target struct {
		id            int64
		chat          string
		daily, weekly bool
	}
	var due []target
	for rows.Next() {
		var d target
		if err := rows.Scan(&d.id, &d.chat, &d.daily, &d.weekly); err != nil {
			return err
		}
		due = append(due, d)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, d := range due {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		t, err := s.control.TenantByID(ctx, d.id)
		if err != nil || t.Suspended || billingSuspended(t) {
			continue
		}
		created, err := time.Parse(time.RFC3339, t.CreatedAt)
		if err != nil {
			continue
		}
		joined := lagosDate(created)
		if d.daily && joined < today {
			s.deliverTelegramReport(ctx, bot, t, d.chat, "daily", today)
		}
		if d.weekly && joined <= week {
			s.deliverTelegramReport(ctx, bot, t, d.chat, "weekly", week)
		}
	}
	return nil
}

func (s *Server) deliverTelegramReport(ctx context.Context, bot botSettings, t Tenant, chat, kind, date string) {
	key := s.telegramKey(bot)
	// Column names come only from the scheduler above.
	if kind != "daily" && kind != "weekly" {
		return
	}
	msg, err := s.telegramSummary(ctx, t, kind)
	if err != nil {
		s.log.Warn("telegram report unavailable", "hotel", t.Slug)
		return
	}
	q := `UPDATE telegram_reports SET last_` + kind + `=? WHERE tenant_id=? AND chat=? AND bot_key=? AND ` + kind + `=1 AND last_` + kind + `<>?`
	res, err := s.control.db.ExecContext(ctx, q, date, t.ID, chat, key, date)
	if err != nil {
		s.log.Warn("telegram report claim failed", "hotel", t.Slug)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 || !s.telegramAuthorized(ctx, key, chat, t.ID) {
		return
	}
	if err := bot.privateReply(ctx, chat, msg, nil); err != nil {
		s.log.Warn("telegram report send failed", "hotel", t.Slug)
		_, _ = s.control.db.ExecContext(ctx, `UPDATE telegram_reports SET last_`+kind+`='' WHERE tenant_id=? AND chat=? AND bot_key=? AND last_`+kind+`=?`, t.ID, chat, key, date)
	}
}
