package cloud

import (
	"context"
	"os"
	"regexp"
	"strconv"
	"strings"
)

type botSettings struct {
	*Telegram
	username, chat string
}

func (s *Server) bot() botSettings {
	if b := s.delivery.bot.Load(); b != nil {
		return *b
	}
	return botSettings{s.cfg.Telegram, s.cfg.TelegramBot, os.Getenv("HMS_ADMIN_CHAT_ID")}
}

func (s *Server) telegramWithToken(token string) *Telegram {
	var t Telegram
	if s.cfg.Telegram != nil {
		t = *s.cfg.Telegram
	}
	t.Token = token
	return &t
}

var tokenPattern = regexp.MustCompile(`^[0-9]+:[a-zA-Z0-9_-]{15,150}$`)
var termiiID = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,160}$`)

func (s *Server) chatInput(ctx context.Context, d deliveryInput) (deliveryInput, error) {
	if d.Channel == "telegram" {
		token, chat := strings.TrimSpace(d.Key), strings.TrimSpace(d.Chat)
		if !tokenPattern.MatchString(token) {
			return d, bad("Enter the bot token issued by BotFather")
		}
		if n, e := strconv.ParseInt(chat, 10, 64); chat != "" && (e != nil || n == 0) {
			return d, bad("Enter a numeric chat ID, including the minus sign for a group")
		}
		name, err := s.telegramWithToken(token).identify(ctx)
		if err != nil {
			return d, bad("Could not verify the bot with Telegram. Check the token and try again.")
		}
		return deliveryInput{Channel: d.Channel, Key: token, Chat: chat, Bot: name}, nil
	}
	if !s.smsProvider().enabled() {
		return d, bad("Configure Termii SMS first. WhatsApp uses the same API key and SMS fallback.")
	}
	device := strings.TrimSpace(d.Device)
	if !termiiID.MatchString(device) {
		return d, bad("Enter the Termii WhatsApp device ID")
	}
	seen := map[string]bool{}
	var pairs []string
	for _, pair := range strings.Split(strings.ReplaceAll(d.Templates, "\n", ","), ",") {
		if strings.TrimSpace(pair) == "" {
			continue
		}
		name, id, _ := strings.Cut(pair, "=")
		name, id = strings.TrimSpace(name), strings.TrimSpace(id)
		if !termiiID.MatchString(name) || !termiiID.MatchString(id) || seen[name] {
			return d, bad("Use one unique name=templateID per line")
		}
		seen[name] = true
		pairs = append(pairs, name+"="+id)
	}
	if len(pairs) == 0 {
		return d, bad("Enter at least one approved WhatsApp template")
	}
	return deliveryInput{Channel: d.Channel, Device: device, Templates: strings.Join(pairs, ",")}, nil
}

func (t *Termii) templateNames() []string {
	names := []string{}
	if t.enabled() && t.WhatsAppDevice != "" {
		for _, pair := range strings.Split(t.WhatsAppTemplates, ",") {
			name, _, _ := strings.Cut(pair, "=")
			name = strings.TrimSpace(name)
			if t.templateID(name) != "" {
				names = append(names, name)
			}
		}
	}
	return names
}
