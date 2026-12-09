package hubserver

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/config"
)

// TestHubWiresMonitor: the hub's monitor runs on the hub's services and
// clock with the file's grace, so an agent that never connects is reported
// offline into the outbox five minutes after the hub started.
func TestHubWiresMonitor(t *testing.T) {
	ctx := context.Background()
	f := testConfig(t)
	f.Hub.MissedGrace = 45 * time.Minute
	f.Notifications = []config.Channel{{ID: "hook", Type: "webhook",
		Webhook: &config.Webhook{URL: "https://hooks.invalid/x", SigningSecret: "wired-ss"}}}
	st, box, err := OpenStore(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	start := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	now := start
	h := newHub(f, withDefaults(Deps{Now: func() time.Time { return now }}), st, box)
	if _, err := h.apply(ctx, f); err != nil {
		t.Fatal(err)
	}
	agent, err := h.enroll.RegisterLocal(ctx, "web")
	if err != nil {
		t.Fatal(err)
	}

	m := h.monitor(h.d.Now())
	if m.Grace() != 45*time.Minute || m.Online != h.reg || !m.Started.Equal(start) {
		t.Errorf("monitor grace %s, online %v, started %s; want the file's grace, the registry and the start",
			m.Grace(), m.Online, m.Started)
	}
	// A reloaded grace applies without rebuilding the monitor.
	reloaded := *h.cfg.Load()
	reloaded.Hub.MissedGrace = 10 * time.Minute
	h.cfg.Store(&reloaded)
	if g := m.Grace(); g != 10*time.Minute {
		t.Errorf("grace after a reload = %s, want 10m", g)
	}
	now = start.Add(5*time.Minute + time.Second)
	if err := m.Check(ctx); err != nil {
		t.Fatal(err)
	}
	var key, event string
	if err := st.DB().QueryRow(`SELECT dedupe_key, event_json FROM notify_outbox`).Scan(&key, &event); err != nil {
		t.Fatalf("read the queued notification: %v", err)
	}
	if !strings.HasPrefix(key, "offline:"+agent.String()+":") || !strings.Contains(event, `"kind":"agent_offline"`) {
		t.Errorf("queued %s: %s", key, event)
	}
}
