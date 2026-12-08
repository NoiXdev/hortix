package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigValidateCommand(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	secretFile := write("s3", "file-secret\n")
	good := write("good.yml", `
targets:
  - id: main
    type: s3
    s3:
      bucket: b
      access_key: ${S3_ACCESS}
      secret_key_file: `+secretFile+`
policies:
  - id: nightly
    schedule: "0 3 * * *"
    targets: [main]
`)
	bad := write("bad.yml", `
targets:
  - id: Main
    type: rsync
policies:
  - id: p
    schedule: nonsense
`)
	unresolved := write("unresolved.yml", "agent:\n  name: ${MISSING_VAR}\n")

	getenv := func(k string) string {
		if k == "S3_ACCESS" {
			return "AKIA"
		}
		return ""
	}
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantOut    string
		wantErrAll []string
	}{
		{"valid file", []string{"config", "validate", good}, 0, "ok\n", nil},
		{"invalid file lists every error", []string{"config", "validate", bad}, 1, "",
			[]string{"targets[0].id", "targets[0].type: type rsync is not supported yet", "policies[0].schedule"}},
		{"unresolved variable", []string{"config", "validate", unresolved}, 1, "", []string{"MISSING_VAR"}},
		{"missing file", []string{"config", "validate", filepath.Join(dir, "nope.yml")}, 1, "", []string{"nope.yml"}},
		{"no file argument", []string{"config", "validate"}, 2, "", []string{"usage: hortix config validate <file>"}},
		{"no subcommand", []string{"config"}, 2, "", []string{"usage: hortix config validate <file>"}},
		{"extra argument", []string{"config", "validate", good, "x"}, 2, "", []string{"usage:"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			d := DefaultDeps()
			d.Getenv = getenv
			code := newRegistryWith(d).run(context.Background(), tt.args, &out, &errOut)
			if code != tt.wantCode {
				t.Fatalf("exit = %d, want %d (stderr %q)", code, tt.wantCode, errOut.String())
			}
			if out.String() != tt.wantOut {
				t.Errorf("stdout = %q, want %q", out.String(), tt.wantOut)
			}
			for _, w := range tt.wantErrAll {
				if !strings.Contains(errOut.String(), w) {
					t.Errorf("stderr %q missing %q", errOut.String(), w)
				}
			}
			if tt.name == "invalid file lists every error" {
				lines := 0
				for _, l := range strings.Split(strings.TrimSpace(errOut.String()), "\n") {
					if strings.HasPrefix(l, "targets[") || strings.HasPrefix(l, "policies[") {
						lines++
					}
				}
				if lines != 3 {
					t.Errorf("want one error per line (3), got %d in %q", lines, errOut.String())
				}
			}
		})
	}
}
