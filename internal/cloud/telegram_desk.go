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
	if m == nil || m.Chat.Type != "private" || m.Chat.ID <= 0 || m.From.ID != m.Chat.ID || m.From.Bot || len(m.Forward) != 0 {
		return true
	}
	cmd, arg, _ := strings.Cut(strings.TrimSpace(m.Text), " ")
	cmd, _, _ = strings.Cut(strings.ToLower(cmd), "@")
	arg = strings.ToLower(strings.TrimSpace(arg))
	if cmd == "/stop" || cmd == "/start" && waitCode.MatchString(arg) {
		return false // the guest's existing room wait
	}
	if cmd != "/unlink" {
		if !s.limiter.allow("telegram-desk|" + chat) {
			return true
		}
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
	if cmd == "/start" && strings.HasPrefix(arg, "staff_") {
		cmd, arg = "/desk", strings.TrimPrefix(arg, "staff_")
	}
	switch cmd {
	case "/admin":
		if bot.chat == chat {
			reply("Sign in to the platform console. Your Telegram chat grants no admin permissions.", deskButtons(deskButton{"Admin sign-in", s.cfg.PublicURL + "/admin/"}))
		} else {
			reply("For your hotel's dashboard use /owner.", nil)
		}
	case "/invite":
		t, err := s.telegramReportHotel(ctx, key, chat, arg)
		name := strings.TrimPrefix(bot.username, "@")
		if err != nil || name == "" {
			reply("Use /link first. For multiple hotels send /invite and the hotel address name.", nil)
			break
		}
		if t.Mode != "cloud" {
			reply("Set up and sign in staff on the hotel computer.", nil)
			break
		}
		link := "https://t.me/" + name + "?start=staff_" + t.Slug
		share := "https://t.me/share/url?url=" + url.QueryEscape(link) + "&text=" + url.QueryEscape("Open the staff sign-in for "+t.Name)
		button := map[string]string{"text": "Share staff sign-in", "url": share}
		reply("Create the account with /staff first. This link opens staff sign-in and contains no password or access token.\n"+link, map[string]any{"inline_keyboard": [][]any{{button}}})
	case "/schedule":
		mode, slug, _ := strings.Cut(arg, " ")
		if mode != "daily" && mode != "weekly" && mode != "both" && mode != "off" {
			reply("Use /schedule daily, /schedule weekly, /schedule both or /schedule off. For multiple hotels add the address name, e.g. /schedule both firsthotel.", nil)
			break
		}
		t, err := s.telegramReportHotel(ctx, key, chat, strings.TrimSpace(slug))
		if err != nil {
			reply("Link your reports with /link first. For multiple hotels add the address name.", nil)
			break
		}
		res, err := s.control.db.ExecContext(ctx, `UPDATE telegram_reports SET daily=?,weekly=? WHERE tenant_id=? AND chat=? AND bot_key=?
 AND EXISTS(SELECT 1 FROM owners WHERE id=owner_id AND tenant_id=telegram_reports.tenant_id AND version=owner_version)`,
			mode == "daily" || mode == "both", mode == "weekly" || mode == "both", t.ID, chat, key)
		if err != nil {
			reply("Could not change the schedule. Check Owner → Settings.", nil)
		} else if n, _ := res.RowsAffected(); n == 1 {
			reply(t.Name+" · Report schedule saved · "+mode+". Delivery starts at 7 am Lagos time.", nil)
		} else {
			reply("Use /link to reconnect reports.", nil)
		}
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
		reply(Brand()+" hotel desk\n\n/register · new hotel\n/code · registration code\n/owner · bookings, payments, jobs and settings\n/staff firsthotel · add staff and set roles\n/invite · share staff sign-in\n/desk firsthotel · all staff tools\n\n/link · connect private reports\n/today · live figures\n/daily · yesterday\n/weekly · last week\n/schedule · set delivery\n/unlink · stop all reports in this chat\n/id · booking alert chat ID\n/stop · stop room availability alerts\n\nKeep passwords and verification codes out of chat.",
			deskButtons(deskButton{"Register hotel", signup}, deskButton{"Owner dashboard", owner}, deskButton{"Report settings", owner + "?desk=settings"}, deskButton{"Find a hotel", s.cfg.PublicURL + "/"}))
	}
	return true
}
