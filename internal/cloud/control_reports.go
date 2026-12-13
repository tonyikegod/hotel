package cloud

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"hms/internal/hotel"
)

// ReportPrefs are the owner's settings for the daily email and weekly
// digest (T30).
type ReportPrefs struct {
	TenantID int64  `json:"-"`
	DailyOn  bool   `json:"daily_on"`
	WeeklyOn bool   `json:"weekly_on"`
	SendAt   string `json:"send_at"` // HH:MM, Lagos time
	// What was sent last (see the migration).
	LastDaily  string `json:"-"`
	LastWeekly string `json:"-"`
}

const defaultSendAt = "07:00"

const reportPrefsSelect = `SELECT t.id, COALESCE(e.daily_on, 1), COALESCE(e.weekly_on, 1),
	COALESCE(e.send_at, '` + defaultSendAt + `'), COALESCE(e.last_daily, ''), COALESCE(e.last_weekly, '')
	FROM tenants t LEFT JOIN email_reports e ON e.tenant_id = t.id`

func scanReportPrefs(s interface{ Scan(...any) error }) (ReportPrefs, error) {
	var p ReportPrefs
	err := s.Scan(&p.TenantID, &p.DailyOn, &p.WeeklyOn, &p.SendAt, &p.LastDaily, &p.LastWeekly)
	return p, err
}

// ReportPrefs returns one hotel's settings (the defaults if never saved).
func (c *Control) ReportPrefs(ctx context.Context, tenantID int64) (ReportPrefs, error) {
	p, err := scanReportPrefs(c.db.QueryRowContext(ctx, reportPrefsSelect+` WHERE t.id = ?`, tenantID))
	if errors.Is(err, sql.ErrNoRows) {
		return p, hotel.ErrNotFound
	}
	return p, err
}

// AllReportPrefs lists every hotel's settings: one cheap query, so the loop
// that sends the emails costs next to nothing while none are due.
func (c *Control) AllReportPrefs(ctx context.Context) ([]ReportPrefs, error) {
	rows, err := c.db.QueryContext(ctx, reportPrefsSelect+` ORDER BY t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReportPrefs
	for rows.Next() {
		p, err := scanReportPrefs(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetReportPrefs saves the switches and send time.
func (c *Control) SetReportPrefs(ctx context.Context, tenantID int64, p ReportPrefs) error {
	p.SendAt = strings.TrimSpace(p.SendAt)
	if !hhmm.MatchString(p.SendAt) {
		return bad("the send time looks like 07:00")
	}
	_, err := c.db.ExecContext(ctx, `INSERT INTO email_reports (tenant_id, daily_on, weekly_on, send_at, updated_at)
		VALUES (?, ?, ?, ?, ?) ON CONFLICT(tenant_id) DO UPDATE SET daily_on = excluded.daily_on,
		weekly_on = excluded.weekly_on, send_at = excluded.send_at, updated_at = excluded.updated_at`,
		tenantID, p.DailyOn, p.WeeklyOn, p.SendAt, c.ts())
	return err
}

// ClaimReport marks the daily ("daily") or weekly ("weekly") email for key
// (a date) as sent. It returns false if it was already claimed, so the email
// goes once whatever happens around it.
func (c *Control) ClaimReport(ctx context.Context, tenantID int64, kind, key string) (bool, error) {
	col, err := reportColumn(kind)
	if err != nil {
		return false, err
	}
	res, err := c.db.ExecContext(ctx, `INSERT INTO email_reports (tenant_id, `+col+`, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(tenant_id) DO UPDATE SET `+col+` = excluded.`+col+`
		WHERE email_reports.`+col+` != excluded.`+col, tenantID, key, c.ts())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// UnclaimReport gives a claim back after the email could not be sent, so the
// next round tries again.
func (c *Control) UnclaimReport(ctx context.Context, tenantID int64, kind, key, previous string) error {
	col, err := reportColumn(kind)
	if err != nil {
		return err
	}
	_, err = c.db.ExecContext(ctx, `UPDATE email_reports SET `+col+` = ? WHERE tenant_id = ? AND `+col+` = ?`,
		previous, tenantID, key)
	return err
}

func reportColumn(kind string) (string, error) {
	switch kind {
	case "daily":
		return "last_daily", nil
	case "weekly":
		return "last_weekly", nil
	}
	return "", errors.New("unknown report " + kind)
}
