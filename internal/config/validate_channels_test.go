package config

import (
	"fmt"
	"strings"
	"testing"
)

func emailChannel() Channel {
	return Channel{ID: "ops-mail", Type: "email", Email: &Email{
		Host: "smtp.example.com", Port: 587, From: "Hortix <hortix@example.com>", To: []string{"ops@example.com"},
	}}
}

func webhookChannel() Channel {
	return Channel{ID: "hook", Type: "webhook", Webhook: &Webhook{URL: "https://hooks.example.com/hortix"}}
}

func TestValidateChannels(t *testing.T) {
	email := func(mut func(*Channel)) func() []error {
		return func() []error {
			c := emailChannel()
			mut(&c)
			return ValidateChannel(c)
		}
	}
	webhook := func(mut func(*Channel)) func() []error {
		return func() []error {
			c := webhookChannel()
			mut(&c)
			return ValidateChannel(c)
		}
	}
	policy := func(channels ...string) func() []error {
		return func() []error {
			p := Policy{ID: "nightly", Schedule: "0 3 * * *", Notifications: channels}
			return ValidatePolicy(p, nil, map[string]bool{"ops-mail": true})
		}
	}
	tests := []struct {
		name string
		run  func() []error
		want string // exact text of the only error; "" means valid
	}{
		{"email valid", email(func(*Channel) {}), ""},
		{"email with login", email(func(c *Channel) { c.Email.Username, c.Email.Password = "u", "p" }), ""},
		{"password without username", email(func(c *Channel) { c.Email.Password = "p" }), ""},
		{"every security", email(func(c *Channel) { c.Email.Security = "tls" }), ""},
		{"security none", email(func(c *Channel) { c.Email.Security = "none" }), ""},
		{"login over none", email(func(c *Channel) {
			c.Email.Security, c.Email.Username, c.Email.Password = "none", "u", "p"
		}), "email.security: none sends the login in plain text; use starttls or tls, or a loopback host"},
		{"login over none to localhost", email(func(c *Channel) {
			c.Email.Host, c.Email.Security, c.Email.Username, c.Email.Password = "localhost", "none", "u", "p"
		}), ""},
		{"login over none to 127.0.0.0/8", email(func(c *Channel) {
			c.Email.Host, c.Email.Security, c.Email.Username, c.Email.Password = "127.1.2.3", "none", "u", "p"
		}), ""},
		{"login over none to ::1", email(func(c *Channel) {
			c.Email.Host, c.Email.Security, c.Email.Username, c.Email.Password = "::1", "none", "u", "p"
		}), ""},
		{"login over none to a lookalike", email(func(c *Channel) {
			c.Email.Host, c.Email.Security, c.Email.Username, c.Email.Password = "localhost.example.com", "none", "u", "p"
		}), "email.security: none sends the login in plain text; use starttls or tls, or a loopback host"},
		{"security starttls", email(func(c *Channel) { c.Email.Security = "starttls" }), ""},
		{"default port", email(func(c *Channel) { c.Email.Port = 0 }), ""},
		{"language en", email(func(c *Channel) { c.Language = "en" }), ""},
		{"language de", email(func(c *Channel) { c.Language = "de" }), ""},
		{"some events", email(func(c *Channel) {
			c.Events = []string{"run_failed", "run_missed", "run_recovered", "agent_offline", "agent_online",
				"restore_finished", "restore_failed"}
		}), ""},
		{"bad id", email(func(c *Channel) { c.ID = "Ops" }), "id: must match " + idPattern.String()},
		{"unknown type", email(func(c *Channel) { c.Type = "slack" }), `type: unknown type "slack" (use email or webhook)`},
		{"no type", email(func(c *Channel) { c.Type = "" }), `type: unknown type "" (use email or webhook)`},
		{"bad language", email(func(c *Channel) { c.Language = "fr" }), "language: must be en or de"},
		{"unknown event", email(func(c *Channel) { c.Events = []string{"run_failed", "run_slow"} }),
			`events[1]: unknown event "run_slow"`},
		{"test event", email(func(c *Channel) { c.Events = []string{"test"} }), `events[0]: unknown event "test"`},
		{"email block missing", email(func(c *Channel) { c.Email = nil }), "email: required for type email"},
		{"host missing", email(func(c *Channel) { c.Email.Host = "" }), "email.host: required"},
		{"from missing", email(func(c *Channel) { c.Email.From = "" }), "email.from: required"},
		{"from not an address", email(func(c *Channel) { c.Email.From = "hortix" }), "email.from: must be an e-mail address"},
		{"from with a line break", email(func(c *Channel) { c.Email.From = "a@b.c\r\nBcc: x@y.z" }),
			"email.from: must be an e-mail address"},
		{"no recipient", email(func(c *Channel) { c.Email.To = nil }), "email.to: at least one recipient required"},
		{"bad recipient", email(func(c *Channel) { c.Email.To = []string{"ops@example.com", "nobody"} }),
			"email.to[1]: must be an e-mail address"},
		{"bad security", email(func(c *Channel) { c.Email.Security = "ssl" }), "email.security: must be starttls, tls or none"},
		{"port too high", email(func(c *Channel) { c.Email.Port = 70000 }),
			"email.port: must be between 1 and 65535 (0 picks the default of the security)"},
		{"username without password", email(func(c *Channel) { c.Email.Username = "u" }),
			"email.password: required with a username"},
		{"webhook valid", webhook(func(*Channel) {}), ""},
		{"webhook http", webhook(func(c *Channel) { c.Webhook.URL = "http://10.0.0.5:8080/hook" }), ""},
		{"webhook with secret", webhook(func(c *Channel) { c.Webhook.SigningSecret = "s" }), ""},
		{"webhook block missing", webhook(func(c *Channel) { c.Webhook = nil }), "webhook: required for type webhook"},
		{"webhook url missing", webhook(func(c *Channel) { c.Webhook.URL = "" }), "webhook.url: required"},
		{"webhook ftp", webhook(func(c *Channel) { c.Webhook.URL = "ftp://example.com/x" }),
			"webhook.url: must be an http or https URL"},
		{"webhook without host", webhook(func(c *Channel) { c.Webhook.URL = "https:///x" }),
			"webhook.url: must be an http or https URL"},
		{"webhook relative", webhook(func(c *Channel) { c.Webhook.URL = "hooks.example.com" }),
			"webhook.url: must be an http or https URL"},
		{"policy known channel", policy("ops-mail"), ""},
		{"policy unknown channel", policy("ops-mail", "ghost"), `notifications[1]: unknown notification channel "ghost"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := tt.run()
			if tt.want == "" {
				if len(errs) != 0 {
					t.Fatalf("errors = %v, want none", errs)
				}
				return
			}
			if len(errs) != 1 || errs[0].Error() != tt.want {
				t.Fatalf("errors = %s, want exactly [%s]", fmt.Sprint(errs), tt.want)
			}
		})
	}
}

func TestValidateFileChannels(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(f *File)
		want   string // substring of one error; "" means valid
	}{
		{"valid", func(*File) {}, ""},
		{"duplicate channel id", func(f *File) { f.Notifications = append(f.Notifications, emailChannel()) },
			`notifications[2].id: duplicate id "ops-mail"`},
		{"duplicate channel name", func(f *File) { f.Notifications[1].Name = "ops-mail" },
			`notifications[1].name: duplicate name "ops-mail"`},
		{"nested path", func(f *File) { f.Notifications[0].Email.Host = "" }, "notifications[0].email.host: required"},
		{"policy unknown channel", func(f *File) { f.Policies[0].Notifications = []string{"hook", "ghost"} },
			`policies[0].notifications[1]: unknown notification channel "ghost"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := validFile()
			f.Notifications = []Channel{emailChannel(), webhookChannel()}
			f.Policies[0].Notifications = []string{"ops-mail"}
			tt.mutate(&f)
			errs := Validate(f)
			if tt.want == "" {
				if len(errs) != 0 {
					t.Fatalf("errors = %v, want none", errs)
				}
				return
			}
			if !strings.Contains(fmt.Sprint(errs), tt.want) {
				t.Fatalf("errors = %v, want one containing %q", errs, tt.want)
			}
		})
	}
}

func TestValidateErrorsNeverEchoWebhookURLs(t *testing.T) {
	c := webhookChannel()
	c.Webhook.URL = "ftp://hooks.example.com/token-9c1d"
	if got := fmt.Sprint(ValidateChannel(c)); strings.Contains(got, "token-9c1d") {
		t.Fatalf("errors = %s, echo the URL", got)
	}
}
