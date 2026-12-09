package config

import (
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"slices"
)

func (v *validator) channels(cs []Channel) map[string]bool {
	ids, names := map[string]bool{}, map[string]bool{}
	for i, c := range cs {
		p := fmt.Sprintf("notifications[%d]", i)
		v.channel(p, c, ids)
		v.uniqueName(p+".name", EffectiveName(c.Name, c.ID), names)
	}
	return ids
}

func (v *validator) channel(p string, c Channel, seen map[string]bool) {
	v.id(field(p, "id"), c.ID, seen)
	switch c.Type {
	case ChannelEmail:
		v.email(field(p, "email"), c.Email)
	case ChannelWebhook:
		v.webhook(field(p, "webhook"), c.Webhook)
	default:
		v.errorf(field(p, "type"), "unknown type %q (use email or webhook)", c.Type)
	}
	if c.Language != "" && c.Language != LanguageEN && c.Language != LanguageDE {
		v.errorf(field(p, "language"), "must be en or de")
	}
	known := ChannelEvents()
	for i, e := range c.Events {
		if !slices.Contains(known, e) {
			v.errorf(fmt.Sprintf("%s[%d]", field(p, "events"), i), "unknown event %q", e)
		}
	}
}

func (v *validator) email(p string, e *Email) {
	if e == nil {
		v.errorf(p, "required for type email")
		return
	}
	v.required(p+".host", e.Host)
	if e.Port < 0 || e.Port > 65535 {
		v.errorf(p+".port", "must be between 1 and 65535 (0 picks the default of the security)")
	}
	switch e.Security {
	case "", SecurityStartTLS, SecurityTLS, SecurityNone:
	default:
		v.errorf(p+".security", "must be starttls, tls or none")
	}
	if e.Username != "" && e.Password == "" {
		v.errorf(p+".password", "required with a username")
	}
	if e.Security == SecurityNone && e.Username != "" && !LoopbackHost(e.Host) {
		v.errorf(p+".security", "none sends the login in plain text; use starttls or tls, or a loopback host")
	}
	if e.From == "" {
		v.errorf(p+".from", "required")
	} else if !validAddress(e.From) {
		v.errorf(p+".from", "must be an e-mail address")
	}
	if len(e.To) == 0 {
		v.errorf(p+".to", "at least one recipient required")
	}
	for i, to := range e.To {
		if !validAddress(to) {
			v.errorf(fmt.Sprintf("%s.to[%d]", p, i), "must be an e-mail address")
		}
	}
}

// LoopbackHost reports whether host is localhost or a loopback IP address
// (127.0.0.0/8, ::1). Only there may an SMTP login go over a plain
// connection.
func LoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// validAddress reports whether s is one RFC 5322 address, optionally with a
// display name ("Hortix <hortix@example.com>").
func validAddress(s string) bool {
	_, err := mail.ParseAddress(s)
	return err == nil
}

func (v *validator) webhook(p string, w *Webhook) {
	if w == nil {
		v.errorf(p, "required for type webhook")
		return
	}
	if w.URL == "" {
		v.errorf(p+".url", "required")
		return
	}
	// The URL is not echoed: it may carry a token.
	u, err := url.Parse(w.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		v.errorf(p+".url", "must be an http or https URL")
	}
}

// ValidateChannel checks one notification channel on its own. Error paths are
// relative to the channel (for example "email.host"); duplicate ids are a
// file-level rule that only Validate checks.
func ValidateChannel(c Channel) []error {
	v := &validator{}
	v.channel("", c, nil)
	return v.errs
}
