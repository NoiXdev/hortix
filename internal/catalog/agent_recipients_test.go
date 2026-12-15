package catalog

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/config"
)

// Real age recipients: config validation and SetAgentRecipients parse them.
const (
	keyH = "age1gteuvz0fhznm2sp6qlaysdje4twtg3064xa2vprj40fl5u3nj3nswmdg92"
	keyG = "age1wcetnf7y40kgc9u5l245trwfgcvhmh3vcrgkenmrs4hp5hsdvsmqcj895v"
	keyC = "age1vv5539q04ruveqx6yxrae4ejy3k7t55rvjqdpce9jrekg5g254tqsrjrv8"
	keyU = "age1jn0lw295e6emhmgap9zkj5wgvdd6vzc3axnntawzpxyv2nm8v4squy5rr2"
)

// withAgentKeys returns a mutation that sets the file's encryption.agents.
func withAgentKeys(entries ...config.AgentKeys) func(*config.File) {
	return func(f *config.File) { f.Encryption.Agents = entries }
}

func (f *fixture) agentRecipients(t *testing.T, id uuid.UUID) AgentRecipients {
	t.Helper()
	got, err := f.cat.AgentRecipients(context.Background(), id)
	if err != nil {
		t.Fatalf("agent recipients: %v", err)
	}
	return got
}

func (f *fixture) setAgentRecipients(t *testing.T, id uuid.UUID, recipients ...string) {
	t.Helper()
	if _, err := f.cat.SetAgentRecipients(context.Background(), id, recipients); err != nil {
		t.Fatalf("set agent recipients: %v", err)
	}
}

func TestConfigAgentKeysMatch(t *testing.T) {
	ambiguous := "encryption keys from the config file match more than one host named shop; rename the hosts"
	tests := []struct {
		name string
		// agents adds the agents and returns the ones to check.
		agents      func(t *testing.T, f *fixture) []uuid.UUID
		wantConfig  []string
		wantProblem string
	}{
		{"one active agent", func(t *testing.T, f *fixture) []uuid.UUID {
			f.addAgent(t, "web")
			return []uuid.UUID{f.addAgent(t, "shop")}
		}, []string{keyC, keyU}, ""},
		{"none", func(t *testing.T, f *fixture) []uuid.UUID {
			return []uuid.UUID{f.addAgent(t, "web"), f.addAgent(t, "Shop")}
		}, nil, ""},
		{"two active", func(t *testing.T, f *fixture) []uuid.UUID {
			return []uuid.UUID{f.addAgent(t, "shop"), f.addAgent(t, "shop")}
		}, nil, ambiguous},
		{"revoked twin", func(t *testing.T, f *fixture) []uuid.UUID {
			f.revoke(t, f.addAgent(t, "shop"))
			return []uuid.UUID{f.addAgent(t, "shop")}
		}, []string{keyC, keyU}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t)
			ids := tt.agents(t, f)
			f.reconcile(t, fileWith(withAgentKeys(config.AgentKeys{Name: "shop", Recipients: []string{keyC, keyU}})))
			for _, id := range ids {
				got := f.agentRecipients(t, id)
				if !reflect.DeepEqual(got.Config, tt.wantConfig) || got.Problem != tt.wantProblem {
					t.Fatalf("agent recipients = %+v, want config %v and problem %q", got, tt.wantConfig, tt.wantProblem)
				}
				if got.HubWide != nil || got.Own != nil {
					t.Fatalf("hub-wide / own = %v / %v, want none", got.HubWide, got.Own)
				}
				ep, err := f.cat.Effective(ctx, id, []string{keyH}, "")
				if err != nil {
					t.Fatal(err)
				}
				if want := append([]string{keyH}, tt.wantConfig...); !reflect.DeepEqual(ep.GetRecipients(), want) {
					t.Fatalf("effective recipients = %v, want %v", ep.GetRecipients(), want)
				}
			}
		})
	}
}

func TestReconcileWarnsAmbiguousAgentKeys(t *testing.T) {
	f := newFixture(t)
	f.addAgent(t, "shop")
	f.addAgent(t, "shop")
	f.revoke(t, f.addAgent(t, "web"))
	f.addAgent(t, "web")
	warns := f.reconcile(t, fileWith(withAgentKeys(
		config.AgentKeys{Name: "shop", Recipients: []string{keyC}},
		config.AgentKeys{Name: "web", Recipients: []string{keyU}},
	)))
	want := []string{"encryption keys from the config file match more than one host named shop; rename the hosts"}
	if !reflect.DeepEqual(warns, want) {
		t.Fatalf("warnings = %q, want %q", warns, want)
	}
}

func TestEffectiveAgentRecipientsDedup(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	web := f.addAgent(t, "web")
	f.reconcile(t, fileWith(withAgentKeys(config.AgentKeys{Name: "web", Recipients: []string{keyG, keyC}})))
	f.setAgentRecipients(t, web, keyC, keyU)

	given := []string{keyH, keyG}
	got, err := f.cat.Effective(ctx, web, given, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{keyH, keyG, keyC, keyU}; !reflect.DeepEqual(got.GetRecipients(), want) {
		t.Fatalf("recipients = %v, want %v", got.GetRecipients(), want)
	}
	if !reflect.DeepEqual(given, []string{keyH, keyG}) {
		t.Fatalf("caller's recipients changed to %v", given)
	}
}

func TestEffectiveRevisionFollowsAgentKeys(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	web := f.addAgent(t, "web")
	rev := func() string {
		t.Helper()
		ep, err := f.cat.Effective(ctx, web, []string{keyH}, "")
		if err != nil {
			t.Fatal(err)
		}
		return ep.GetRevision()
	}
	before := rev()
	f.setAgentRecipients(t, web, keyU)
	withKey := rev()
	if withKey == before {
		t.Fatal("revision unchanged after adding a key")
	}
	f.setAgentRecipients(t, web)
	if got := rev(); got != before {
		t.Fatalf("revision after removing the key = %q, want %q", got, before)
	}
}

func TestSetAgentRecipients(t *testing.T) {
	tests := []struct {
		name string
		set  []string
		want []string
	}{
		{"entered order", []string{keyU, keyC}, []string{keyU, keyC}},
		{"trimmed", []string{" " + keyU + "\n"}, []string{keyU}},
		{"duplicates removed, first wins", []string{keyU, keyC, " " + keyU}, []string{keyU, keyC}},
		{"blank entries skipped", []string{" " + keyU + " \r", "", "  "}, []string{keyU}},
		{"empty clears", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			web := f.addAgent(t, "web")
			other := f.addAgent(t, "other")
			f.setAgentRecipients(t, other, keyH)
			f.setAgentRecipients(t, web, keyG)
			stored, err := f.cat.SetAgentRecipients(context.Background(), web, tt.set)
			if err != nil || !reflect.DeepEqual(stored, tt.want) {
				t.Fatalf("set = %v, %v; want %v", stored, err, tt.want)
			}
			if got := f.agentRecipients(t, web).Own; !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("own = %v, want %v", got, tt.want)
			}
			if got := f.agentRecipients(t, other).Own; !reflect.DeepEqual(got, []string{keyH}) {
				t.Fatalf("other agent's own = %v, want [%s]", got, keyH)
			}
		})
	}
}

func TestSetAgentRecipientsInvalid(t *testing.T) {
	hybrid, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	tooMany := make([]string, 33)
	for i := range tooMany {
		tooMany[i] = keyU
	}
	tests := []struct {
		name    string
		set     []string
		want    string
		notWant string // a field the error must not name
	}{
		{"not a recipient", []string{keyU, "nonsense"}, "recipients[1]: invalid age recipient", "recipients[0]"},
		{"comment line", []string{"# note\n" + keyU}, "recipients[0]: invalid age recipient: must be a single line", ""},
		{"two keys in one entry", []string{keyU + "\n" + keyC}, "recipients[0]: invalid age recipient: must be a single line", ""},
		{"post-quantum key", []string{keyU, hybrid.Recipient().String()},
			"recipients[1]: post-quantum keys cannot be combined with the hub's key; use an X25519 key (age1...)", "recipients[0]"},
		{"too many", tooMany, "recipients: at most 32 keys", "recipients[0]"},
		{"too long", []string{keyU, keyC + strings.Repeat(" ", 2049-len(keyC))}, "recipients[1]: at most 2048 characters", "recipients[0]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			web := f.addAgent(t, "web")
			f.setAgentRecipients(t, web, keyG)

			_, err := f.cat.SetAgentRecipients(context.Background(), web, tt.set)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want ErrInvalid containing %q", err, tt.want)
			}
			if tt.notWant != "" && strings.Contains(err.Error(), tt.notWant) {
				t.Fatalf("err = %v names %s", err, tt.notWant)
			}
			if got := f.agentRecipients(t, web).Own; !reflect.DeepEqual(got, []string{keyG}) {
				t.Fatalf("own after a rejected set = %v, want [%s]", got, keyG)
			}
		})
	}
}

// The limits hold exactly: 32 keys, and an entry of 2048 characters
// (characters, not bytes: the no-break spaces take two bytes each).
func TestSetAgentRecipientsAtLimits(t *testing.T) {
	f := newFixture(t)
	web := f.addAgent(t, "web")
	full := make([]string, 32)
	for i := range full {
		full[i] = keyU
	}
	full[30] = keyC + strings.Repeat(" ", 2048-len(keyC))
	full[31] = keyG + strings.Repeat("\u00a0", 2048-len(keyG))
	if _, err := f.cat.SetAgentRecipients(context.Background(), web, full); err != nil {
		t.Fatalf("set at the limits: %v", err)
	}
	if got, want := f.agentRecipients(t, web).Own, []string{keyU, keyC, keyG}; !reflect.DeepEqual(got, want) {
		t.Fatalf("own = %v, want %v", got, want)
	}
}

func TestAgentRecipientsUnknownOrRevoked(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	gone := f.addAgent(t, "shop")
	f.setAgentRecipients(t, gone, keyU)
	f.reconcile(t, fileWith(withAgentKeys(config.AgentKeys{Name: "shop", Recipients: []string{keyC}})))
	f.revoke(t, gone)

	if _, err := f.cat.AgentRecipients(ctx, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown agent: err = %v, want ErrNotFound", err)
	}
	if _, err := f.cat.SetAgentRecipients(ctx, uuid.New(), []string{keyU}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("set on unknown agent: err = %v, want ErrNotFound", err)
	}
	if _, err := f.cat.SetAgentRecipients(ctx, gone, []string{keyG}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("set on revoked agent: err = %v, want ErrNotFound", err)
	}
	// A revoked agent matches no config entry; its own keys stay readable.
	got := f.agentRecipients(t, gone)
	if got.Config != nil || got.Problem != "" || !reflect.DeepEqual(got.Own, []string{keyU}) {
		t.Fatalf("revoked agent recipients = %+v, want own [%s] only", got, keyU)
	}
}
