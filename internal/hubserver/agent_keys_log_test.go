package hubserver

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/config"
)

// The hub logs how encryption.agents entries meet the hosts: at start and
// reload the entries that match no host, after an enrolment the host that
// now gets an entry's keys (or the ambiguity), after a revoke the namesake
// that now gets the keys alone.
func TestAgentKeyLogLines(t *testing.T) {
	ctx := context.Background()
	f := testConfig(t)
	f.Encryption.Agents = []config.AgentKeys{
		{Name: "shop", Recipients: []string{"age1vv5539q04ruveqx6yxrae4ejy3k7t55rvjqdpce9jrekg5g254tqsrjrv8"}},
	}
	st, box, err := OpenStore(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	logs := &syncBuf{}
	h := newHub(f, withDefaults(Deps{Log: slog.New(slog.NewTextHandler(logs, nil))}), st, box)
	h.pushAll = func(context.Context) error { return nil }
	if err := h.ca.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	wantLine := func(level, msg string) {
		t.Helper()
		// The enrolment logs from the goroutine that also starts the push.
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			for _, l := range strings.Split(logs.String(), "\n") {
				if strings.Contains(l, "level="+level) && strings.Contains(l, msg) {
					return
				}
			}
		}
		t.Fatalf("no %s line %q in:\n%s", level, msg, logs)
	}
	unmatched := `encryption.agents entry \"shop\" matches no active host`

	if _, err := h.apply(ctx, f); err != nil {
		t.Fatal(err)
	}
	wantLine("INFO", unmatched)

	id, _, _, err := h.signLocal(ctx, agentCSR(t), "shop")
	if err != nil {
		t.Fatal(err)
	}
	wantLine("INFO", "host shop now gets the encryption keys of its config entry")

	if _, _, _, err := h.signLocal(ctx, agentCSR(t), "shop"); err != nil {
		t.Fatal(err)
	}
	wantLine("WARN", "encryption keys from the config file match more than one host named shop; rename the hosts")

	nowGets := "host shop now gets the encryption keys of its config entry"
	before := countLines(logs.String(), nowGets)
	if err := h.enroll.Revoke(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got := countLines(logs.String(), nowGets); got != before+1 {
		t.Fatalf("%q lines after revoking one of two namesakes = %d, want %d:\n%s", nowGets, got, before+1, logs)
	}
}
