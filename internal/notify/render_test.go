package notify

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

var renderAgent = uuid.MustParse("6f1c2a52-8c1e-4c55-9d0a-1b2c3d4e5f60")

func TestRenderSubjects(t *testing.T) {
	tests := []struct {
		kind   Kind
		en, de string
	}{
		{KindRunFailed, "[Hortix] Backup failed: web-1/app", "[Hortix] Backup fehlgeschlagen: web-1/app"},
		{KindRunMissed, "[Hortix] Backup missed: web-1/app", "[Hortix] Backup ausgeblieben: web-1/app"},
		{KindRunRecovered, "[Hortix] Backup OK again: web-1/app", "[Hortix] Backup wieder OK: web-1/app"},
		{KindAgentOffline, "[Hortix] Host offline: web-1", "[Hortix] Host offline: web-1"},
		{KindAgentOnline, "[Hortix] Host back online: web-1", "[Hortix] Host wieder online: web-1"},
		{KindRestoreFinished, "[Hortix] Restore finished: web-1/app", "[Hortix] Wiederherstellung abgeschlossen: web-1/app"},
		{KindRestoreFailed, "[Hortix] Restore failed: web-1/app", "[Hortix] Wiederherstellung fehlgeschlagen: web-1/app"},
		{KindTest, "[Hortix] Test notification", "[Hortix] Testbenachrichtigung"},
	}
	for _, tt := range tests {
		for _, lang := range []string{"en", "de"} {
			t.Run(string(tt.kind)+"/"+lang, func(t *testing.T) {
				ev := Event{Kind: tt.kind, At: t0, AgentID: renderAgent, AgentName: "web-1", Job: "app"}
				if tt.kind == KindAgentOffline || tt.kind == KindAgentOnline {
					ev.Job = ""
				}
				if tt.kind == KindTest {
					ev = Event{Kind: KindTest, At: t0}
				}
				want := tt.en
				if lang == "de" {
					want = tt.de
				}
				if got := Render(ev, lang, "").Subject; got != want {
					t.Fatalf("subject = %q, want %q", got, want)
				}
			})
		}
	}
}

func TestRenderText(t *testing.T) {
	cet := time.FixedZone("CET", 3600)
	at := time.Date(2026, 12, 9, 11, 0, 0, 0, cet)
	expected := time.Date(2026, 12, 9, 4, 30, 0, 0, cet)
	since := time.Date(2026, 12, 9, 10, 55, 0, 0, cet)
	run := Event{Kind: KindRunFailed, At: at, AgentID: renderAgent, AgentName: "web-1", Job: "app", RunID: "r-7",
		Status: "failed", Error: "dump: exit 1"}
	missed := Event{Kind: KindRunMissed, At: at, AgentID: renderAgent, AgentName: "web-1", Job: "app",
		ExpectedAt: &expected}
	offline := Event{Kind: KindAgentOffline, At: at, AgentID: renderAgent, AgentName: "web-1", Since: &since}
	tests := []struct {
		name      string
		ev        Event
		lang, url string
		want      []string // lines the text holds
		not       []string
	}{
		{"run failed, en", run, "en", "https://hortix.example.com/", []string{
			"The backup of web-1/app failed.",
			"Time: 2026-12-09T10:00:00Z",
			"Run: r-7",
			"Status: failed",
			"Error: dump: exit 1",
			"Link: https://hortix.example.com/jobs/" + renderAgent.String() + "/app",
		}, []string{"Expected", "Since"}},
		{"run failed, de, no public URL", run, "de", "", []string{
			"Das Backup von web-1/app ist fehlgeschlagen.",
			"Zeit: 2026-12-09T10:00:00Z",
			"Lauf: r-7",
			"Fehler: dump: exit 1",
		}, []string{"Link", "http"}},
		{"missed, en", missed, "en", "https://h.example.com", []string{
			"Expected: 2026-12-09T03:30:00Z",
			"Link: https://h.example.com/jobs/" + renderAgent.String() + "/app",
		}, []string{"Run:", "Error:"}},
		{"offline, de", offline, "de", "https://h.example.com", []string{
			"Der Host web-1 ist offline.",
			"Seit: 2026-12-09T09:55:00Z",
			"Link: https://h.example.com/agents/" + renderAgent.String(),
		}, []string{"Job:", "/jobs/"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text := Render(tt.ev, tt.lang, tt.url).Text
			lines := strings.Split(text, "\n")
			// A message sentence in want is the first line.
			if strings.HasSuffix(tt.want[0], ".") && lines[0] != tt.want[0] {
				t.Fatalf("first line = %q, want %q", lines[0], tt.want[0])
			}
			for _, w := range tt.want {
				if !slices.Contains(lines, w) {
					t.Errorf("text lacks line %q:\n%s", w, text)
				}
			}
			for _, n := range tt.not {
				if strings.Contains(text, n) {
					t.Errorf("text holds %q:\n%s", n, text)
				}
			}
		})
	}
}

func TestRenderJSON(t *testing.T) {
	expected := time.Date(2026, 12, 9, 3, 30, 0, 0, time.UTC)
	since := time.Date(2026, 12, 9, 9, 55, 0, 0, time.UTC)
	tests := []struct {
		name string
		ev   Event
		url  string
		want map[string]any
	}{
		{"run failed", Event{Kind: KindRunFailed, At: t0, AgentID: renderAgent, AgentName: "web-1", Job: "app",
			RunID: "r-7", Status: "failed", Error: "dump: exit 1"}, "https://h.example.com/",
			map[string]any{
				"event": "run_failed", "at": "2026-12-09T10:00:00Z",
				"agent":       map[string]any{"id": renderAgent.String(), "name": "web-1"},
				"job":         "app",
				"run":         map[string]any{"id": "r-7", "status": "failed", "error": "dump: exit 1"},
				"expected_at": nil, "since": nil,
				"message": "The backup of web-1/app failed.",
				"url":     "https://h.example.com/jobs/" + renderAgent.String() + "/app",
			}},
		{"missed without a public URL", Event{Kind: KindRunMissed, At: t0, AgentID: renderAgent, AgentName: "web-1",
			Job: "app", ExpectedAt: &expected}, "",
			map[string]any{
				"event": "run_missed", "at": "2026-12-09T10:00:00Z",
				"agent": map[string]any{"id": renderAgent.String(), "name": "web-1"},
				"job":   "app", "run": nil, "expected_at": "2026-12-09T03:30:00Z", "since": nil,
				"message": "The backup of web-1/app did not run when it was due.",
				"url":     nil,
			}},
		{"offline", Event{Kind: KindAgentOffline, At: t0, AgentID: renderAgent, AgentName: "web-1", Since: &since},
			"https://h.example.com",
			map[string]any{
				"event": "agent_offline", "at": "2026-12-09T10:00:00Z",
				"agent": map[string]any{"id": renderAgent.String(), "name": "web-1"},
				"job":   "", "run": nil, "expected_at": nil, "since": "2026-12-09T09:55:00Z",
				"message": "The host web-1 is offline.",
				"url":     "https://h.example.com/agents/" + renderAgent.String(),
			}},
		{"test", Event{Kind: KindTest, At: t0}, "https://h.example.com",
			map[string]any{
				"event": "test", "at": "2026-12-09T10:00:00Z",
				"agent": map[string]any{"id": "", "name": ""},
				"job":   "", "run": nil, "expected_at": nil, "since": nil,
				"message": "This is a test notification from Hortix.",
				"url":     nil,
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := Render(tt.ev, "en", tt.url)
			var got map[string]any
			if err := json.Unmarshal(msg.JSON, &got); err != nil {
				t.Fatalf("decode %s: %v", msg.JSON, err)
			}
			for k, w := range tt.want {
				g, ok := got[k]
				if !ok {
					t.Errorf("field %q missing", k)
					continue
				}
				if !reflect.DeepEqual(g, w) {
					t.Errorf("%s = %#v, want %#v", k, g, w)
				}
			}
			for k := range got {
				if _, ok := tt.want[k]; !ok {
					t.Errorf("extra field %q", k)
				}
			}
			if first, _, _ := strings.Cut(msg.Text, "\n"); first != got["message"] {
				t.Errorf("message %q is not the text's first line %q", got["message"], first)
			}
		})
	}
}
