package hubserver

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/auth"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/hubkey"
	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

func TestHubStartsAndServesStatus(t *testing.T) {
	f := testConfig(t)
	h := startHub(t, f, Deps{})

	resp, err := http.Get("http://" + h.http.String() + "/api/v1/status")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "json") {
		t.Errorf("content type = %q", ct)
	}
	var body struct {
		Version      string `json:"version"`
		AgentsOnline int    `json:"agents_online"`
		AgentsTotal  int    `json:"agents_total"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Version != "test-version" || body.AgentsOnline != 0 || body.AgentsTotal != 0 {
		t.Errorf("status = %+v", body)
	}

	// gRPC serves the CA-issued certificate for the public name and loopback.
	conn, err := tls.Dial("tcp", h.grpc.String(), &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13}) //nolint:gosec // inspecting the served certificate only
	if err != nil {
		t.Fatal(err)
	}
	leaf := conn.ConnectionState().PeerCertificates[0]
	_ = conn.Close()
	if !slices.Equal(leaf.DNSNames, []string{"hub.test", "localhost"}) || len(leaf.IPAddresses) != 1 || leaf.IPAddresses[0].String() != "127.0.0.1" {
		t.Errorf("server cert names = %v %v", leaf.DNSNames, leaf.IPAddresses)
	}

	// The setup token is logged once, at Warn, with where to use it.
	st, err := store.Open(context.Background(), filepath.Join(f.Hub.DataDir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	token, err := (&auth.Setup{Store: st, Service: &auth.Service{DB: st.DB(), Now: time.Now}}).SetupToken(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	logs := h.logs.String()
	if n := countLines(logs, token); n != 1 {
		t.Errorf("setup token logged %d times:\n%s", n, logs)
	}
	for _, l := range strings.Split(logs, "\n") {
		if strings.Contains(l, token) && (!strings.Contains(l, "level=WARN") || !strings.Contains(l, "http://hub.test/setup")) {
			t.Errorf("setup token line = %q, want WARN naming http://hub.test/setup", l)
		}
	}
	if strings.Contains(logs, testKeyHex) {
		t.Error("the secret key was logged")
	}

	if err := h.stop(t); err != nil {
		t.Errorf("Run after cancel = %v, want nil", err)
	}
}

func TestHubRequiresSecretKey(t *testing.T) {
	tests := []struct {
		name, key, want string
	}{
		{"missing", "", "hub.secret_key (HORTIX_SECRET_KEY) is required"},
		{"not hex", strings.Repeat("z", 64), "hub.secret_key"},
		{"too short", "abcd", "hub.secret_key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := testConfig(t)
			f.Hub.SecretKey = tt.key
			err := Run(context.Background(), f, Deps{Now: time.Now, Getenv: func(string) string { return "" }})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Run = %v, want %q", err, tt.want)
			}
			if tt.key == "" && err.Error() != tt.want {
				t.Errorf("Run = %q, want exactly %q", err, tt.want)
			}
			if tt.key != "" && strings.Contains(err.Error(), tt.key) {
				t.Errorf("error %q repeats the key", err)
			}
		})
	}
}

func TestServerNames(t *testing.T) {
	tests := []struct {
		addr string
		want []string
	}{
		{"hub.example.com:8443", []string{"hub.example.com", "localhost", "127.0.0.1"}},
		{"hub.example.com", []string{"hub.example.com", "localhost", "127.0.0.1"}},
		{"10.0.0.5:9443", []string{"10.0.0.5", "localhost", "127.0.0.1"}},
		{"[2001:db8::1]:8443", []string{"2001:db8::1", "localhost", "127.0.0.1"}},
		{"localhost:8443", []string{"localhost", "127.0.0.1"}},
		{"127.0.0.1:8443", []string{"127.0.0.1", "localhost"}},
		{"", []string{"localhost", "127.0.0.1"}},
	}
	for _, tt := range tests {
		t.Run(tt.addr, func(t *testing.T) {
			if got := serverNames(tt.addr); !slices.Equal(got, tt.want) {
				t.Errorf("serverNames(%q) = %v, want %v", tt.addr, got, tt.want)
			}
		})
	}
}

func TestHubKeyForgottenOnlyAfterReveal(t *testing.T) {
	tests := []struct {
		name          string
		keep          bool
		shownBefore   bool // revealed in an earlier run
		revealNow     bool // revealed through the API while running
		wantKeptAfter bool
	}{
		{name: "kept and never shown", keep: true, wantKeptAfter: true},
		{name: "kept and shown", keep: true, revealNow: true, wantKeptAfter: true},
		{name: "not kept but never shown", keep: false, wantKeptAfter: true},
		{name: "not kept, shown while running", keep: false, revealNow: true, wantKeptAfter: false},
		{name: "not kept, shown in an earlier run", keep: false, shownBefore: true, wantKeptAfter: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			f := testConfig(t)
			f.Encryption.KeepPrivateKey = &tt.keep
			key, err := secretbox.ParseHexKey(testKeyHex)
			if err != nil {
				t.Fatal(err)
			}
			box := secretbox.New(key)
			dbPath := filepath.Join(f.Hub.DataDir, "hub.db")
			if tt.shownBefore {
				st, err := store.Open(ctx, dbPath)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := hubkey.Ensure(ctx, st, box); err != nil {
					t.Fatal(err)
				}
				if _, err := hubkey.RevealOnce(ctx, st, box); err != nil {
					t.Fatal(err)
				}
				_ = st.Close()
			}

			f.Users = []config.User{{Username: "admin", Role: "admin", Password: adminPassword}}
			h := startHub(t, f, Deps{})
			if tt.revealNow {
				c := login(t, h, "admin", adminPassword)
				resp := c.do(t, http.MethodPost, "/api/v1/encryption/reveal", "")
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("reveal = %d", resp.StatusCode)
				}
			}

			st, err := store.Open(ctx, dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = st.Close() }()
			_, err = hubkey.Identity(ctx, st, box)
			if kept := err == nil; kept != tt.wantKeptAfter {
				t.Fatalf("key kept = %v (%v), want %v", kept, err, tt.wantKeptAfter)
			}
			if !tt.wantKeptAfter && !errors.Is(err, hubkey.ErrNotKept) {
				t.Errorf("Identity = %v, want ErrNotKept", err)
			}
			if n := countLines(h.logs.String(), "hub private key forgotten"); (n == 1) == tt.wantKeptAfter || n > 1 {
				t.Errorf("forgetting logged %d times, want it once when forgotten:\n%s", n, h.logs)
			}
			if err := h.stop(t); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestHubWiresTOTPSecretBox(t *testing.T) {
	f := testConfig(t)
	f.Users = []config.User{{Username: "admin", Role: "admin", Password: adminPassword}}
	h := startHub(t, f, Deps{})
	c := login(t, h, "admin", adminPassword)
	if resp := c.do(t, http.MethodPost, "/api/v1/session/totp/setup", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("TOTP setup = %d, want 200:\n%s", resp.StatusCode, h.logs)
	}
	if strings.Contains(h.logs.String(), "otpauth") {
		t.Error("the otpauth URL was logged")
	}
}
