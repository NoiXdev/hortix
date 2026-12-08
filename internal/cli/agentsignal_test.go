package cli

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
	"github.com/noixdev/hortix/internal/hubserver"
)

const standaloneYAML = `agent:
  name: edge
  discovery_interval: 1h
encryption:
  recipients: [age1gteuvz0fhznm2sp6qlaysdje4twtg3064xa2vprj40fl5u3nj3nswmdg92]
targets:
  - id: main
    type: s3
    s3:
      endpoint: s3.example.test
      bucket: b
      access_key: ${AK}
      secret_key: ${SK}
policies:
  - id: %s
    default: true
    schedule: "0 3 * * *"
    targets: [main]
`

// waitLog waits until the log holds want, or fails, also when run returned.
func waitLog(t *testing.T, logs *lockedBuf, done <-chan error, want string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !strings.Contains(logs.String(), want) {
		select {
		case err := <-done:
			t.Fatalf("agent stopped (%v) before logging %q:\n%s", err, want, logs)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("log never contained %q:\n%s", want, logs)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// stillRunning fails if run returned within a short grace period.
func stillRunning(t *testing.T, done <-chan error, logs *lockedBuf) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatalf("agent stopped after SIGHUP: %v\n%s", err, logs)
	case <-time.After(200 * time.Millisecond):
	}
}

func stopAgent(t *testing.T, cancel context.CancelFunc, done <-chan error) {
	t.Helper()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("agent = %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("agent did not stop")
	}
}

// A standalone agent reloads its policy from the file on SIGHUP and keeps
// running; a broken file keeps the old policy.
func TestStandaloneAgentReloadsOnSIGHUP(t *testing.T) {
	path := writeTemp(t, strings.Replace(standaloneYAML, "%s", "nightly", 1))
	env := map[string]string{"HORTIX_CONFIG": path, "HORTIX_DATA_DIR": t.TempDir(), "AK": "ak", "SK": "sk-secret"}
	d := Deps{
		Engine:   func(context.Context) (dockerx.Engine, error) { return dockerxfake.New(), nil },
		Now:      time.Now,
		Getenv:   func(k string) string { return env[k] },
		Hostname: func() (string, error) { return "host-1", nil },
	}
	f, err := loadProcessConfig(d)
	if err != nil {
		t.Fatal(err)
	}
	logs := &lockedBuf{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	signals := make(chan os.Signal, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runStandalone(ctx, d, f, io.Discard, log, signals) }()
	waitLog(t, logs, done, "standalone agent starting")

	steps := []struct {
		name, body, wantLog string
	}{
		{"valid file swaps the policy", strings.Replace(standaloneYAML, "%s", "weekly", 1), "default_policy=weekly"},
		{"broken file keeps the old policy", "policies: [\n", "keeping the current policy"},
	}
	for _, st := range steps {
		if err := os.WriteFile(path, []byte(st.body), 0o600); err != nil {
			t.Fatal(err)
		}
		signals <- syscall.SIGHUP
		waitLog(t, logs, done, st.wantLog)
		stillRunning(t, done, logs)
	}
	stopAgent(t, cancel, done)
	if strings.Contains(logs.String(), "sk-secret") {
		t.Error("a target secret was logged")
	}
}

// A hub-connected agent ignores SIGHUP (its policy comes from the hub) and
// keeps its stream.
func TestConnectedAgentIgnoresSIGHUP(t *testing.T) {
	dir := t.TempDir()
	keep := true
	f := config.File{
		Hub:        config.Hub{Listen: "127.0.0.1:0", GRPCListen: "127.0.0.1:0", PublicURL: "http://localhost", DataDir: dir, SecretKey: testHubKey},
		Agent:      config.Agent{Timezone: "UTC", DiscoveryInterval: time.Hour},
		Encryption: config.Encryption{KeepPrivateKey: &keep},
	}
	d := Deps{
		Engine:   func(context.Context) (dockerx.Engine, error) { return dockerxfake.New(), nil },
		Now:      time.Now,
		Getenv:   func(string) string { return "" },
		Hostname: func() (string, error) { return "host-1", nil },
	}
	logs := &lockedBuf{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	signals := make(chan os.Signal, 1)
	ready := make(chan net.Addr, 1)
	hd := hubDeps(d, log, nil)
	hd.Ready = func(h, _ net.Addr) { ready <- h }
	hd.Local = func(ctx context.Context, l hubserver.Local) error {
		return runLocalAgent(ctx, d, f, l, log, signals)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- hubserver.Run(ctx, f, hd) }()
	var httpAddr net.Addr
	select {
	case httpAddr = <-ready:
	case <-time.After(20 * time.Second):
		cancel()
		t.Fatalf("hub not ready\n%s", logs)
	}
	waitOnline := func() {
		deadline := time.Now().Add(15 * time.Second)
		for getStatus(t, httpAddr).AgentsOnline != 1 {
			if time.Now().After(deadline) {
				cancel()
				t.Fatalf("agent not online\n%s", logs)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	waitOnline()

	signals <- syscall.SIGHUP
	waitLog(t, logs, done, "SIGHUP ignored: policy comes from the hub")
	stillRunning(t, done, logs)
	waitOnline()
	stopAgent(t, cancel, done)
}
