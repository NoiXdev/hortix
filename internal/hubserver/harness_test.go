package hubserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/auth"
	"github.com/noixdev/hortix/internal/config"
)

// testKeyHex is a valid HORTIX_SECRET_KEY for tests.
const testKeyHex = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f" //nolint:gosec // test key

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// testConfig is a hub configuration on loopback with random ports.
func testConfig(t *testing.T) config.File {
	t.Helper()
	keep := true
	return config.File{
		Hub: config.Hub{
			Listen: "127.0.0.1:0", GRPCListen: "127.0.0.1:0", GRPCPublicAddr: "hub.test:8443",
			PublicURL: "http://hub.test", DataDir: t.TempDir(), SecretKey: testKeyHex,
		},
		Encryption: config.Encryption{KeepPrivateKey: &keep},
	}
}

// running is a hub started by startHub.
type running struct {
	http, grpc net.Addr
	logs       *syncBuf
	done       chan struct{} // closed when Run returned
	err        error         // Run's result, set before done closes
	cancel     context.CancelFunc
}

// stop cancels the hub and returns Run's result.
func (r *running) stop(t *testing.T) error {
	t.Helper()
	r.cancel()
	select {
	case <-r.done:
		return r.err
	case <-time.After(20 * time.Second):
		t.Fatal("hub did not stop")
		return nil
	}
}

// startHub runs the hub until the test ends and waits until it listens.
// Unset Deps fields get test defaults.
func startHub(t *testing.T, f config.File, d Deps) *running {
	t.Helper()
	logs := &syncBuf{}
	if d.Log == nil {
		d.Log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Version == "" {
		d.Version = "test-version"
	}
	if d.Getenv == nil {
		d.Getenv = func(string) string { return "" }
	}
	if d.ReadFile == nil {
		d.ReadFile = os.ReadFile
	}
	type addrs struct{ http, grpc net.Addr }
	ready := make(chan addrs, 1)
	d.Ready = func(h, g net.Addr) { ready <- addrs{h, g} }

	ctx, cancel := context.WithCancel(context.Background())
	r := &running{logs: logs, done: make(chan struct{}), cancel: cancel}
	go func() {
		r.err = Run(ctx, f, d)
		close(r.done)
	}()
	t.Cleanup(func() {
		cancel()
		<-r.done
	})
	select {
	case a := <-ready:
		r.http, r.grpc = a.http, a.grpc
	case <-r.done:
		t.Fatalf("hub stopped before it was ready: %v\n%s", r.err, logs)
	case <-time.After(20 * time.Second):
		t.Fatalf("hub not ready:\n%s", logs)
	}
	return r
}

// eventually polls cond until it holds or the deadline passes.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func countLines(s, sub string) int {
	n := 0
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, sub) {
			n++
		}
	}
	return n
}

// adminPassword is the password of the config-declared test admin.
const adminPassword = "correct-horse-battery" //nolint:gosec // test password

// client is a logged-in API client.
type client struct {
	base   string
	cookie *http.Cookie
}

// login opens a session for a config-declared user.
func login(t *testing.T, h *running, user, pw string) *client {
	t.Helper()
	c := &client{base: "http://" + h.http.String()}
	body, _ := json.Marshal(map[string]string{"username": user, "password": pw})
	resp := c.do(t, http.MethodPost, "/api/v1/session", string(body))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", resp.StatusCode)
	}
	for _, ck := range resp.Cookies() {
		if ck.Name == auth.SessionCookie {
			c.cookie = ck
		}
	}
	if c.cookie == nil {
		t.Fatal("login set no session cookie")
	}
	return c
}

// do sends a request with the session cookie and returns the response with
// its body read and closed.
func (c *client) do(t *testing.T, method, path, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, c.base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp
}
