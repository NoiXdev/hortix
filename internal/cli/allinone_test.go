package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/agent"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
)

const testHubKey = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f" //nolint:gosec // test key

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type hubStatus struct {
	AgentsOnline int `json:"agents_online"`
	AgentsTotal  int `json:"agents_total"`
}

func getStatus(t *testing.T, addr net.Addr) hubStatus {
	t.Helper()
	resp, err := http.Get("http://" + addr.String() + "/api/v1/status")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var s hubStatus
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAllInOneEmbedsAgent(t *testing.T) {
	dir := t.TempDir()
	keep := true
	f := config.File{
		Hub: config.Hub{Listen: "127.0.0.1:0", GRPCListen: "127.0.0.1:0", PublicURL: "http://localhost", DataDir: dir, SecretKey: testHubKey},
		// agent.data_dir is ignored: the embedded agent lives in the hub's.
		Agent:      config.Agent{DataDir: t.TempDir(), Timezone: "UTC", DiscoveryInterval: time.Hour},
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

	// Two runs on one data dir: the agent enrolls once and comes back online.
	for run := 1; run <= 2; run++ {
		ctx, cancel := context.WithCancel(context.Background())
		ready := make(chan net.Addr, 1)
		done := make(chan error, 1)
		go func() {
			done <- runAllInOne(ctx, d, f, log, func(h, _ net.Addr) { ready <- h })
		}()
		var httpAddr net.Addr
		select {
		case httpAddr = <-ready:
		case err := <-done:
			cancel()
			t.Fatalf("run %d: all-in-one stopped: %v\n%s", run, err, logs)
		case <-time.After(20 * time.Second):
			cancel()
			t.Fatalf("run %d: not ready\n%s", run, logs)
		}
		deadline := time.Now().Add(15 * time.Second)
		for getStatus(t, httpAddr).AgentsOnline != 1 {
			if time.Now().After(deadline) {
				cancel()
				t.Fatalf("run %d: embedded agent never came online\n%s", run, logs)
			}
			time.Sleep(50 * time.Millisecond)
		}
		if s := getStatus(t, httpAddr); s.AgentsTotal != 1 {
			t.Errorf("run %d: agents_total = %d, want 1", run, s.AgentsTotal)
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("run %d: all-in-one = %v", run, err)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("run %d: did not stop", run)
		}
	}

	id, err := agent.LoadIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if id.Name() != "local" {
		t.Errorf("embedded agent name = %q, want local", id.Name())
	}
	if strings.Contains(logs.String(), testHubKey) {
		t.Error("the secret key was logged")
	}
}
