package notify

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Message is an event rendered for one channel: Subject and Text for e-mail,
// JSON for a webhook. Kind is the event's kind. ID identifies the delivery:
// the outbox row's id, the same on every retry, so receivers can drop a
// repeat; a test send has a fresh one. Render leaves it empty.
type Message struct {
	ID            string
	Kind          Kind
	Subject, Text string
	JSON          []byte
}

// payload is the webhook body. Its shape is part of the public contract.
type payload struct {
	Event      string       `json:"event"`
	At         string       `json:"at"`
	Agent      agentPayload `json:"agent"`
	Job        string       `json:"job"`
	Run        *runPayload  `json:"run"`
	ExpectedAt *string      `json:"expected_at"`
	Since      *string      `json:"since"`
	Message    string       `json:"message"`
	URL        *string      `json:"url"`
}

type agentPayload struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type runPayload struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error"`
}

// Render renders ev in lang (en or de; anything else is en). The subject is
// "[Hortix] <title>: <agent>/<job>", or "<agent>" alone for agent kinds. The
// text's first line is the message; then follow the event's fields, times in
// UTC, and a link into the web UI when publicURL is set.
func Render(ev Event, lang, publicURL string) Message {
	tx := textsFor(lang)
	title, ok := tx.titles[ev.Kind]
	if !ok {
		title = string(ev.Kind)
	}
	target := ev.AgentName
	if ev.Kind.jobKind() {
		target += "/" + ev.Job
	}
	subject := "[Hortix] " + title
	if target != "" {
		subject += ": " + target
	}
	message := renderMessage(tx, ev)
	link := linkFor(ev, publicURL)

	l := tx.labels
	var b strings.Builder
	b.WriteString(message + "\n\n")
	field := func(label, value string) {
		if value != "" {
			b.WriteString(label + ": " + value + "\n")
		}
	}
	field(l.time, utc(ev.At))
	field(l.host, ev.AgentName)
	field(l.job, ev.Job)
	field(l.run, ev.RunID)
	field(l.status, ev.Status)
	field(l.err, ev.Error)
	if ev.ExpectedAt != nil {
		field(l.expected, utc(*ev.ExpectedAt))
	}
	if ev.Since != nil {
		field(l.since, utc(*ev.Since))
	}
	field(l.link, link)

	return Message{Kind: ev.Kind, Subject: subject, Text: b.String(), JSON: renderJSON(ev, message, link)}
}

func renderMessage(tx texts, ev Event) string {
	format, ok := tx.messages[ev.Kind]
	switch {
	case !ok:
		return string(ev.Kind)
	case ev.Kind.jobKind():
		return fmt.Sprintf(format, ev.AgentName, ev.Job)
	case ev.Kind.agentKind():
		return fmt.Sprintf(format, ev.AgentName)
	}
	return format
}

// linkFor is the web UI page of the event's job or agent; "" without a
// public URL or for a test.
func linkFor(ev Event, publicURL string) string {
	base := strings.TrimRight(publicURL, "/")
	if base == "" || ev.AgentID == uuid.Nil {
		return ""
	}
	switch {
	case ev.Kind.jobKind():
		return base + "/jobs/" + ev.AgentID.String() + "/" + url.PathEscape(ev.Job)
	case ev.Kind.agentKind():
		return base + "/agents/" + ev.AgentID.String()
	}
	return ""
}

func renderJSON(ev Event, message, link string) []byte {
	p := payload{
		Event: string(ev.Kind), At: utc(ev.At), Agent: agentPayload{Name: ev.AgentName}, Job: ev.Job,
		Message: message, ExpectedAt: utcPtr(ev.ExpectedAt), Since: utcPtr(ev.Since),
	}
	if ev.AgentID != uuid.Nil {
		p.Agent.ID = ev.AgentID.String()
	}
	if ev.RunID != "" {
		p.Run = &runPayload{ID: ev.RunID, Status: ev.Status, Error: ev.Error}
	}
	if link != "" {
		p.URL = &link
	}
	// The payload holds strings and pointers to strings only; encoding it
	// cannot fail.
	b, _ := json.Marshal(p)
	return b
}

// utc formats t in UTC as RFC 3339.
func utc(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func utcPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := utc(*t)
	return &s
}
