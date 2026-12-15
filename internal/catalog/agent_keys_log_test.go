package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/config"
)

// logLine is one captured log record: its level, message and agent_id.
type logLine struct {
	Level   string `json:"level"`
	Msg     string `json:"msg"`
	AgentID string `json:"agent_id,omitempty"`
}

// capturedKeyLog returns a KeyLog over f's catalog and the lines it wrote
// so far.
func capturedKeyLog(t *testing.T, f *fixture) (*KeyLog, func() []logLine) {
	t.Helper()
	var buf bytes.Buffer
	kl := NewKeyLog(f.cat, slog.New(slog.NewJSONHandler(&buf, nil)))
	return kl, func() []logLine {
		t.Helper()
		var out []logLine
		for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			if l == "" {
				continue
			}
			var ll logLine
			if err := json.Unmarshal([]byte(l), &ll); err != nil {
				t.Fatalf("log line %q: %v", l, err)
			}
			out = append(out, ll)
		}
		return out
	}
}

const (
	nowGetsShop  = "host shop now gets the encryption keys of its config entry"
	ambiguousLog = "encryption keys from the config file match more than one host named shop; rename the hosts"
)

// After an enrolment or a rename, the hub logs whether the agent's name
// has a config entry and whether that entry now applies to it alone.
func TestKeyLogNameTaken(t *testing.T) {
	tests := []struct {
		name string
		// agents adds the agents and returns the one that took its name.
		agents func(t *testing.T, f *fixture) uuid.UUID
		want   func(id uuid.UUID) []logLine
	}{
		{"no entry for the name", func(t *testing.T, f *fixture) uuid.UUID {
			return f.addAgent(t, "web")
		}, func(uuid.UUID) []logLine { return nil }},
		{"name differs in case", func(t *testing.T, f *fixture) uuid.UUID {
			return f.addAgent(t, "Shop")
		}, func(uuid.UUID) []logLine { return nil }},
		{"single active match", func(t *testing.T, f *fixture) uuid.UUID {
			return f.addAgent(t, "shop")
		}, func(id uuid.UUID) []logLine {
			return []logLine{{Level: "INFO", Msg: nowGetsShop, AgentID: id.String()}}
		}},
		{"revoked namesake", func(t *testing.T, f *fixture) uuid.UUID {
			f.revoke(t, f.addAgent(t, "shop"))
			return f.addAgent(t, "shop")
		}, func(id uuid.UUID) []logLine {
			return []logLine{{Level: "INFO", Msg: nowGetsShop, AgentID: id.String()}}
		}},
		{"ambiguous", func(t *testing.T, f *fixture) uuid.UUID {
			f.addAgent(t, "shop")
			return f.addAgent(t, "shop")
		}, func(id uuid.UUID) []logLine {
			return []logLine{{Level: "WARN", Msg: ambiguousLog, AgentID: id.String()}}
		}},
		{"unknown agent", func(*testing.T, *fixture) uuid.UUID {
			return uuid.New()
		}, func(uuid.UUID) []logLine { return nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.reconcile(t, fileWith(withAgentKeys(config.AgentKeys{Name: "shop", Recipients: []string{keyC}})))
			id := tt.agents(t, f)
			kl, lines := capturedKeyLog(t, f)
			kl.NameTaken(context.Background(), id)
			if got, want := lines(), tt.want(id); !reflect.DeepEqual(got, want) {
				t.Fatalf("log = %+v, want %+v", got, want)
			}
		})
	}
}

// After a revoke, the hub logs the namesake that now gets the entry's keys
// alone, or that the entry now matches no host (so it can be removed).
func TestKeyLogNameFreed(t *testing.T) {
	tests := []struct {
		name string
		// agents adds the agents and returns the revoked one and the one
		// that stays (uuid.Nil: none).
		agents func(t *testing.T, f *fixture) (revoked, stays uuid.UUID)
		want   func(stays uuid.UUID) []logLine
	}{
		{"no entry for the name", func(t *testing.T, f *fixture) (uuid.UUID, uuid.UUID) {
			return f.addAgent(t, "web"), f.addAgent(t, "web")
		}, func(uuid.UUID) []logLine { return nil }},
		{"one namesake stays", func(t *testing.T, f *fixture) (uuid.UUID, uuid.UUID) {
			return f.addAgent(t, "shop"), f.addAgent(t, "shop")
		}, func(stays uuid.UUID) []logLine {
			return []logLine{{Level: "INFO", Msg: nowGetsShop, AgentID: stays.String()}}
		}},
		{"two namesakes stay", func(t *testing.T, f *fixture) (uuid.UUID, uuid.UUID) {
			f.addAgent(t, "shop")
			f.addAgent(t, "shop")
			return f.addAgent(t, "shop"), uuid.Nil
		}, func(uuid.UUID) []logLine { return nil }},
		{"last one", func(t *testing.T, f *fixture) (uuid.UUID, uuid.UUID) {
			return f.addAgent(t, "shop"), uuid.Nil
		}, func(uuid.UUID) []logLine {
			return []logLine{{Level: "INFO", Msg: `encryption.agents entry "shop" matches no active host`}}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.reconcile(t, fileWith(withAgentKeys(config.AgentKeys{Name: "shop", Recipients: []string{keyC}})))
			revoked, stays := tt.agents(t, f)
			f.revoke(t, revoked)
			kl, lines := capturedKeyLog(t, f)
			kl.NameFreed(context.Background(), revoked)
			if got, want := lines(), tt.want(stays); !reflect.DeepEqual(got, want) {
				t.Fatalf("log = %+v, want %+v", got, want)
			}
		})
	}
}

// After a rename, the hub logs for the old name as after a revoke: the one
// namesake that now gets the entry's keys alone, or that the entry matches
// no active host.
func TestKeyLogNameVacated(t *testing.T) {
	tests := []struct {
		name string
		// agents adds the agents, renames one away from "shop" and returns
		// the one that stays (uuid.Nil: none).
		agents func(t *testing.T, f *fixture) uuid.UUID
		want   func(stays uuid.UUID) []logLine
	}{
		{"one namesake stays", func(t *testing.T, f *fixture) uuid.UUID {
			stays := f.addAgent(t, "shop")
			f.rename(t, f.addAgent(t, "shop"), "shop2")
			return stays
		}, func(stays uuid.UUID) []logLine {
			return []logLine{{Level: "INFO", Msg: nowGetsShop, AgentID: stays.String()}}
		}},
		{"two namesakes stay", func(t *testing.T, f *fixture) uuid.UUID {
			f.addAgent(t, "shop")
			f.addAgent(t, "shop")
			f.rename(t, f.addAgent(t, "shop"), "shop2")
			return uuid.Nil
		}, func(uuid.UUID) []logLine { return nil }},
		{"the only one renamed away", func(t *testing.T, f *fixture) uuid.UUID {
			f.rename(t, f.addAgent(t, "shop"), "shop2")
			return uuid.Nil
		}, func(uuid.UUID) []logLine {
			return []logLine{{Level: "INFO", Msg: `encryption.agents entry "shop" matches no active host`}}
		}},
		{"no entry for the name", func(t *testing.T, f *fixture) uuid.UUID {
			f.rename(t, f.addAgent(t, "web"), "web2")
			return uuid.Nil
		}, func(uuid.UUID) []logLine { return nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.reconcile(t, fileWith(withAgentKeys(config.AgentKeys{Name: "shop", Recipients: []string{keyC}})))
			stays := tt.agents(t, f)
			old := "shop"
			if tt.name == "no entry for the name" {
				old = "web"
			}
			kl, lines := capturedKeyLog(t, f)
			kl.NameVacated(context.Background(), old)
			if got, want := lines(), tt.want(stays); !reflect.DeepEqual(got, want) {
				t.Fatalf("log = %+v, want %+v", got, want)
			}
		})
	}
}

func (f *fixture) rename(t *testing.T, id uuid.UUID, name string) {
	t.Helper()
	if _, err := f.db.Exec(`UPDATE agents SET name = ? WHERE id = ?`, name, id.String()); err != nil {
		t.Fatal(err)
	}
}

// At start and on reload, every entry that matches no active host gets an
// info line (a typo in a name would otherwise wait silently).
func TestKeyLogUnmatched(t *testing.T) {
	f := newFixture(t)
	f.addAgent(t, "shop")
	f.revoke(t, f.addAgent(t, "old"))
	f.addAgent(t, "Typo")
	f.reconcile(t, fileWith(withAgentKeys(
		config.AgentKeys{Name: "shop", Recipients: []string{keyC}},
		config.AgentKeys{Name: "typo", Recipients: []string{keyU}},
		config.AgentKeys{Name: "old", Recipients: []string{keyG}},
	)))
	kl, lines := capturedKeyLog(t, f)
	kl.Unmatched(context.Background())
	want := []logLine{
		{Level: "INFO", Msg: `encryption.agents entry "old" matches no active host`},
		{Level: "INFO", Msg: `encryption.agents entry "typo" matches no active host`},
	}
	if got := lines(); !reflect.DeepEqual(got, want) {
		t.Fatalf("log = %+v, want %+v", got, want)
	}
}
