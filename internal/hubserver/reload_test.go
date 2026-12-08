package hubserver

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

// hubFile is a config file with one S3 target named name.
func hubFile(name string) string {
	return `hub:
  listen: 127.0.0.1:0
  grpc_listen: 127.0.0.1:0
  grpc_public_addr: hub.test:8443
  secret_key: ${HORTIX_SECRET_KEY}
users:
  - username: admin
    role: admin
    password: ${ADMIN_PW}
targets:
  - id: main
    name: ` + name + `
    type: s3
    s3:
      endpoint: s3.example.com
      bucket: backups
      access_key: ${S3_ACCESS}
      secret_key: ${S3_SECRET}
`
}

func TestReloadOnSIGHUP(t *testing.T) {
	tests := []struct {
		name     string
		newFile  string
		wantName string // the target's name after the reload
		wantLog  string
	}{
		{name: "valid change applies", newFile: hubFile("Renamed"), wantName: "Renamed", wantLog: "config reloaded"},
		{name: "invalid file keeps the old config", newFile: hubFile("Main") + "  - id: BAD ID\n    type: rsync\n",
			wantName: "Main", wantLog: "config reload failed"},
		{name: "unreadable file keeps the old config", newFile: "", wantName: "Main", wantLog: "config reload failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			path := filepath.Join(dir, "hortix.yml")
			if err := os.WriteFile(path, []byte(hubFile("Main")), 0o600); err != nil {
				t.Fatal(err)
			}
			env := map[string]string{
				"HORTIX_CONFIG": path, "HORTIX_SECRET_KEY": testKeyHex, "HORTIX_DATA_DIR": dir,
				"ADMIN_PW": adminPassword, "S3_ACCESS": "access-1", "S3_SECRET": "secret-value-1",
			}
			getenv := func(k string) string { return env[k] }
			f, err := config.LoadEnv(getenv, os.ReadFile)
			if err != nil {
				t.Fatal(err)
			}
			signals := make(chan os.Signal, 1)
			h := startHub(t, f, Deps{Getenv: getenv, ReadFile: os.ReadFile, Signals: signals})

			if tt.newFile == "" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte(tt.newFile), 0o600); err != nil {
				t.Fatal(err)
			}
			signals <- syscall.SIGHUP
			eventually(t, tt.wantLog, func() bool { return strings.Contains(h.logs.String(), tt.wantLog) })

			st, err := store.Open(ctx, filepath.Join(dir, "hub.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = st.Close() }()
			key, _ := secretbox.ParseHexKey(testKeyHex)
			got, err := catalog.New(st.DB(), secretbox.New(key), time.Now).GetTarget(ctx, "main")
			if err != nil {
				t.Fatal(err)
			}
			if got.Name != tt.wantName {
				t.Errorf("target name = %q, want %q", got.Name, tt.wantName)
			}
			if strings.Contains(h.logs.String(), "secret-value-1") || strings.Contains(h.logs.String(), adminPassword) {
				t.Error("a secret was logged")
			}

			// The hub keeps serving; the API reload uses the same path.
			c := login(t, h, "admin", adminPassword)
			want := http.StatusOK
			if tt.wantName == "Main" {
				want = http.StatusUnprocessableEntity
			}
			if resp := c.do(t, http.MethodPost, "/api/v1/config/reload", ""); resp.StatusCode != want {
				t.Errorf("POST /config/reload = %d, want %d", resp.StatusCode, want)
			}
		})
	}
}
