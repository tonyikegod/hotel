package cloud

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Use Telegram's private Web App buttons for authenticated work. Button
// URLs contain only public paths. No Telegram assertion is a web session.
type deskButton struct {
	title, address string
}

func deskButtons(buttons ...deskButton) any {
	var rows [][]any
	for _, b := range buttons {
		u, err := url.Parse(b.address)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			continue
		}
		button := map[string]any{"text": b.title, "web_app": map[string]string{"url": b.address}}
		if len(rows) == 0 || len(rows[len(rows)-1]) == 2 {
			rows = append(rows, []any{})
		}
		rows[len(rows)-1] = append(rows[len(rows)-1], button)
	}
	if len(rows) == 0 {
		return nil
	}
	return map[string]any{"inline_keyboard": rows}
}

func (b botSettings) privateReply(ctx context.Context, chat, text string, markup any) error {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	body := map[string]any{"chat_id": chat, "text": text, "protect_content": true, "disable_web_page_preview": true}
	if markup != nil {
		body["reply_markup"] = markup
	}
	_, err := b.call(ctx, "sendMessage", body)
	return err
}

func (s *Server) hotelCommand(ctx context.Context, bot botSettings, chat string, u tgUpdate) bool {
	m := u.Message
	cmd, arg, _ := strings.Cut(strings.TrimSpace(m.Text), " ")
	cmd, _, _ = strings.Cut(strings.ToLower(cmd), "@")
	arg = strings.ToLower(strings.TrimSpace(arg))
	if cmd == "/stop" || cmd == "/start" && waitCode.MatchString(arg) {
		return false // the guest's existing room wait
	}
	if !s.limiter.allow("telegram-desk|" + chat) {
		return true
	}
	reply := func(msg string, markup any) {
		if err := bot.privateReply(ctx, chat, msg, markup); err != nil {
			s.log.Warn("telegram command reply failed")
		}
	}
	owner := s.cfg.PublicURL + "/owner/"
	signup := s.cfg.PublicURL + "/signup"
	key := s.telegramKey(bot)
	if m.Contact != nil {
		msg := "Use /code and share your own Telegram contact for an active registration."
		if m.Contact.User == m.From.ID && m.From.ID == m.Chat.ID && m.Chat.Type == "private" {
			msg = s.telegramSignupCode(ctx, m.Contact.Phone)
		}
		reply(msg, map[string]bool{"remove_keyboard": true})
		return true
	}
	if cmd == "/start" && (arg == "code" || arg == "link" || arg == "register") {
		cmd, arg = "/"+arg, ""
	}
	switch cmd {
	case "/register":
		reply("Register a hotel on "+Brand()+". Have your phone, address and map pin ready. Follow the verification steps on screen. Never send passwords in chat.",
			deskButtons(deskButton{"Register hotel", signup}))
	case "/code":
		if !s.telegramSignupEnabled(ctx) {
			reply("Use the verification methods offered on the hotel registration screen.", deskButtons(deskButton{"Register hotel", signup}))
			break
		}
		button := map[string]any{"text": "Share my number for this code", "request_contact": true}
		reply("Choose Telegram on the registration screen first. Share your own contact below to receive the code for that number. It will expire ten minutes after your request.",
			map[string]any{"keyboard": [][]any{{button}}, "resize_keyboard": true, "one_time_keyboard": true})
	case "/id":
		reply("Your private chat ID for booking alerts is "+chat+". Use /link for reports.", nil)
	case "/link":
		code, err := s.newTelegramPair(ctx, bot, chat)
		if err != nil {
			reply("Could not create a code. Try /link again later.", nil)
			break
		}
		reply("Owner pairing code\n"+code+"\n\nEnter it under Settings → Telegram reports on your own dashboard within ten minutes. Never share it. Your private chat ID is "+chat+".",
			deskButtons(deskButton{"Link reports", owner + "?desk=settings"}))
	case "/unlink":
		res, err := s.control.db.ExecContext(ctx, `DELETE FROM telegram_reports WHERE chat=? AND bot_key=?
 AND (?='' OR tenant_id=(SELECT id FROM tenants WHERE slug=?))`, chat, key, arg, arg)
		if err != nil {
			reply("Could not disconnect. Use Owner → Settings.", nil)
			break
		}
		_, _ = s.control.db.ExecContext(ctx, `DELETE FROM telegram_pairings WHERE chat=?`, chat)
		n, _ := res.RowsAffected()
		reply(fmt.Sprintf("Disconnected reports for %d hotel(s). Booking alerts are managed separately in Settings.", n), nil)
	case "/today", "/daily", "/weekly", "/reports":
		t, err := s.telegramReportHotel(ctx, key, chat, arg)
		if err != nil {
			reply("Use /link in this chat and enter the code in Owner → Settings. For multiple hotels, add the hotel address name, e.g. /daily firsthotel.",
				deskButtons(deskButton{"Owner settings", owner + "?desk=settings"}))
			break
		}
		if cmd == "/reports" {
			cmd = "/daily"
		}
		msg, err := s.telegramSummary(ctx, t, strings.TrimPrefix(cmd, "/"))
		if err != nil || !s.telegramAuthorized(ctx, key, chat, t.ID) {
			reply("Report unavailable. Check your owner dashboard.", nil)
			break
		}
		reply(msg+"\n\n/today · /daily · /weekly", deskButtons(deskButton{"Full dashboard", owner}, deskButton{"Schedule", owner + "?desk=settings"}))
	case "/staff", "/team", "/roles", "/setup", "/desk", "/housekeeping", "/stock", "/kitchen", "/bar", "/expenses", "/maintenance", "/bills", "/calendar", "/close", "/power":
		var t Tenant
		var err error
		if arg == "" {
			t, err = s.telegramReportHotel(ctx, key, chat, "")
		} else {
			t, err = s.control.TenantBySlug(ctx, arg)
		}
		if err != nil || t.Suspended || billingSuspended(t) {
			reply("Add the first part of your hotel's web address. For firsthotel."+Brand()+" send "+cmd+" firsthotel. Sign in with your own staff account.", nil)
			break
		}
		if t.Mode != "cloud" {
			reply("This hotel runs on its own computer. Connect to the hotel Wi-Fi and open the local staff app. For new staff choose Setup → Staff.", nil)
			break
		}
		views := map[string]string{
			"/staff": "setup/staff", "/roles": "setup/roles", "/team": "setup/staff",
			"/desk": "home", "/housekeeping": "hk", "/bar": "pos", "/setup": "setup/rooms",
		}
		view := views[cmd]
		if view == "" {
			view = strings.TrimPrefix(cmd, "/")
		}
		base := s.HotelURL(t.Slug) + "staff/?desk="
		reply(t.Name+"\nSign in with your staff account. To add a colleague, choose Staff setup, enter their name, username, role and temporary password. Share credentials privately outside this chat. Each screen checks your permissions.",
			deskButtons(deskButton{"Open " + strings.TrimPrefix(cmd, "/"), base + view}, deskButton{"Staff setup", base + "setup/staff"},
				deskButton{"Roles", base + "setup/roles"}, deskButton{"Rooms", base + "rooms"}, deskButton{"Bookings", base + "bookings"},
				deskButton{"Housekeeping", base + "hk"}, deskButton{"Till", base + "pos"}, deskButton{"Stock", base + "stock"},
				deskButton{"Reports", base + "reports"}, deskButton{"All tools", base + "home"}))
	case "/owner", "/bookings", "/rooms", "/jobs", "/payments", "/transfers", "/shifts", "/activity", "/alerts", "/settings", "/billing", "/listing":
		tab := strings.TrimPrefix(cmd, "/")
		if cmd == "/owner" {
			tab = "overview"
		}
		reply("Sign in to your hotel dashboard to continue.", deskButtons(deskButton{"Open " + tab, owner + "?desk=" + tab},
			deskButton{"Bookings", owner + "?desk=bookings"}, deskButton{"Rooms", owner + "?desk=rooms"}, deskButton{"Jobs", owner + "?desk=jobs"},
			deskButton{"Payments", owner + "?desk=transfers"}, deskButton{"Activity", owner + "?desk=activity"}, deskButton{"Alerts", owner + "?desk=alerts"},
			deskButton{"Subscription", owner + "?desk=billing"}))
	default:
		reply(Brand()+" hotel desk\n\n/register · new hotel\n/code · registration code\n/owner · bookings, payments, jobs and settings\n/staff firsthotel · add staff and set roles\n/desk firsthotel · all staff tools\n\n/link · connect private reports\n/today · live figures\n/daily · yesterday\n/weekly · last week\n/unlink · stop all reports in this chat\n/id · booking alert chat ID\n/stop · stop room availability alerts\n\nKeep passwords and verification codes out of chat.",
			deskButtons(deskButton{"Register hotel", signup}, deskButton{"Owner dashboard", owner}, deskButton{"Report settings", owner + "?desk=settings"}, deskButton{"Find a hotel", s.cfg.PublicURL + "/"}))
	}
	return true
}
