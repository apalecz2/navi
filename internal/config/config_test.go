package config

import (
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	base := map[string]string{"DEFAULT_TZ": "America/Toronto"}
	for name, x := range map[string]struct {
		env  map[string]string
		fail string
		ok   func(Config) bool
	}{
		"only a time zone is needed": {ok: func(c Config) bool { return !c.Companion && c.CalDAV.Username == "" }},
		"no time zone":               {env: map[string]string{"DEFAULT_TZ": ""}, fail: "DEFAULT_TZ"},
		"telegram without a token":   {env: map[string]string{"NOTIFY_TRANSPORT": "telegram"}, fail: "TELEGRAM_BOT_TOKEN"},
		"telegram without a webhook": {env: map[string]string{"NOTIFY_TRANSPORT": "telegram", "TELEGRAM_BOT_TOKEN": "t", "ALLOWED_SENDER_ID": "1"}, ok: func(c Config) bool { return c.Telegram.WebhookSecret == "" }},
		"calendar without password":  {env: map[string]string{"CALDAV_USERNAME": "me"}, fail: "CALDAV_PASSWORD"},
		"calendar defaults to Apple": {env: map[string]string{"CALDAV_USERNAME": "me", "CALDAV_PASSWORD": "p"}, ok: func(c Config) bool {
			return c.CalDAV.URL == "https://caldav.icloud.com/" && c.CalDAV.Calendar == "Navi"
		}},
		"companion needs a key":     {env: map[string]string{"COMPANION": "on"}, fail: "API_KEY"},
		"companion is on or off":    {env: map[string]string{"COMPANION": "maybe"}, fail: "COMPANION"},
		"public address is trimmed": {env: map[string]string{"PUBLIC_URL": "https://navi.example.com/"}, ok: func(c Config) bool { return c.PublicURL == "https://navi.example.com" }},
	} {
		t.Run(name, func(t *testing.T) {
			for k, v := range base {
				t.Setenv(k, v)
			}
			for k, v := range x.env {
				t.Setenv(k, v)
			}
			c, err := Load()
			if x.fail != "" {
				if err == nil || !strings.Contains(err.Error(), x.fail) {
					t.Fatalf("got %v, want an error naming %s", err, x.fail)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !x.ok(c) {
				t.Fatalf("%+v", c)
			}
		})
	}
}
