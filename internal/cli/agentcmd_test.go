package cli

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/config"
)

// runCmd runs one command through a fresh registry with env as the
// environment.
func runCmd(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()
	d := Deps{
		Now:      time.Now,
		Getenv:   func(k string) string { return env[k] },
		Hostname: func() (string, error) { return "host-1", nil },
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	code := newRegistryWith(d).run(ctx, args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestAgentRequiresTokenWhenNotEnrolled(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{name: "hub URL from the environment", env: map[string]string{"HORTIX_HUB_URL": "hub.example.com:8443"}},
		{name: "hub URL as https", env: map[string]string{"HORTIX_HUB_URL": "https://hub.example.com"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.env["HORTIX_DATA_DIR"] = t.TempDir()
			tt.env["HORTIX_CONFIG"] = writeTemp(t, "agent: {}\n")
			code, _, stderr := runCmd(t, tt.env, "agent")
			want := "hortix agent: agent is not enrolled: set HORTIX_ENROLL_TOKEN (agent.enroll_token)\n"
			if code != 1 || stderr != want {
				t.Fatalf("exit %d, stderr %q; want 1, %q", code, stderr, want)
			}
		})
	}
}

func TestAgentRejectsCorruptIdentity(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "agent"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent", "agent.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{ //nolint:gosec // not a real token
		"HORTIX_HUB_URL": "hub.example.com", "HORTIX_DATA_DIR": dir, "HORTIX_ENROLL_TOKEN": "hxa1.x.y.z",
		"HORTIX_CONFIG": writeTemp(t, "agent: {}\n"),
	}
	code, _, stderr := runCmd(t, env, "agent")
	if code != 1 || !strings.Contains(stderr, "load agent identity") {
		t.Fatalf("exit %d, stderr %q; want a load error, never a re-enrollment", code, stderr)
	}
}

func TestStandaloneNeedsPolicy(t *testing.T) {
	noPolicies := writeTemp(t, "agent:\n  name: edge\n")
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{name: "file without policies", env: map[string]string{"HORTIX_CONFIG": noPolicies},
			want: "standalone agent needs at least one policy in " + noPolicies},
		{name: "no config file at all", env: map[string]string{},
			want: "standalone agent needs at least one policy in " + config.DefaultPath},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := os.Stat(config.DefaultPath); err == nil && tt.env["HORTIX_CONFIG"] == "" {
				t.Skipf("%s exists on this machine", config.DefaultPath)
			}
			tt.env["HORTIX_DATA_DIR"] = t.TempDir()
			code, _, stderr := runCmd(t, tt.env, "agent")
			if want := "hortix agent: " + tt.want + "\n"; code != 1 || stderr != want {
				t.Fatalf("exit %d, stderr %q; want 1, %q", code, stderr, want)
			}
		})
	}
}

func TestHubAddress(t *testing.T) {
	tests := []struct {
		in, want string
		wantErr  bool
	}{
		{in: "hub.example.com:9443", want: "hub.example.com:9443"},
		{in: "hub.example.com", want: "hub.example.com:8443"},
		{in: " hub.example.com ", want: "hub.example.com:8443"},
		{in: "10.0.0.5", want: "10.0.0.5:8443"},
		{in: "[2001:db8::1]:9443", want: "[2001:db8::1]:9443"},
		{in: "https://hub.example.com", want: "hub.example.com:8443"},
		{in: "https://hub.example.com:9443", want: "hub.example.com:9443"},
		{in: "https://hub.example.com/", want: "hub.example.com:8443"},
		{in: "grpcs://hub.example.com:9443", want: "hub.example.com:9443"},
		{in: "grpcs://[2001:db8::1]", want: "[2001:db8::1]:8443"},
		{in: "http://hub.example.com", wantErr: true},
		{in: "https://hub.example.com/api", wantErr: true},
		{in: "https://user@hub.example.com", wantErr: true},
		{in: "https://", wantErr: true},
		{in: "hub.example.com:", wantErr: true},
		{in: "hub.example.com:http", wantErr: true},
		{in: "hub.example.com:0", wantErr: true},
		{in: "hub.example.com:70000", wantErr: true},
		{in: ":8443", wantErr: true},
		{in: "2001:db8::1", wantErr: true},
		{in: "hub example", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := hubAddress(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("hubAddress(%q) = %q, want an error", tt.in, got)
				}
				if !strings.Contains(err.Error(), "agent.hub_url (HORTIX_HUB_URL)") {
					t.Errorf("error %q does not name agent.hub_url (HORTIX_HUB_URL)", err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("hubAddress(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
			}
		})
	}
}

// dueIdentity is a renewal target whose due flag the test flips.
type dueIdentity struct{ due atomic.Bool }

func (d *dueIdentity) NeedsRenewal(time.Time) bool { return d.due.Load() }

func TestRenewLoop(t *testing.T) {
	tests := []struct {
		name      string
		due       bool
		failFirst bool
		wantCalls int32 // at least, within the wait
		wantWarn  bool
	}{
		{name: "not due", due: false, wantCalls: 0},
		{name: "due", due: true, wantCalls: 1},
		{name: "failure is retried at the next tick", due: true, failFirst: true, wantCalls: 2, wantWarn: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := &dueIdentity{}
			id.due.Store(tt.due)
			var calls atomic.Int32
			renew := func(context.Context) error {
				n := calls.Add(1)
				if tt.failFirst && n == 1 {
					return errors.New("hub unreachable")
				}
				id.due.Store(false) // the new certificate is fresh
				return nil
			}
			var logs bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logs, nil))
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				renewLoop(ctx, id, time.Now, 10*time.Millisecond, renew, log)
				close(done)
			}()
			time.Sleep(150 * time.Millisecond)
			cancel()
			<-done
			if got := calls.Load(); got != tt.wantCalls {
				t.Errorf("renew calls = %d, want %d", got, tt.wantCalls)
			}
			if warned := strings.Contains(logs.String(), "level=WARN"); warned != tt.wantWarn {
				t.Errorf("warned = %v, want %v:\n%s", warned, tt.wantWarn, logs.String())
			}
		})
	}
}
