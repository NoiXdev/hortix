package cli

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func helperTar(t *testing.T) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	body := "hi"
	if err := tw.WriteHeader(&tar.Header{Name: "a.txt", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

func TestHelperExtract(t *testing.T) {
	dest := t.TempDir()
	if err := os.WriteFile(filepath.Join(dest, "stale"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRegistry()
	r.register("helper", helperCommand(helperTar(t)))
	var out, errOut bytes.Buffer
	code := r.run(context.Background(), []string{"helper", "extract", "--dest", dest, "--clean"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, stderr %q", code, errOut.String())
	}
	if b, err := os.ReadFile(filepath.Join(dest, "a.txt")); /* #nosec G304 */ err != nil || string(b) != "hi" {
		t.Fatalf("a.txt = %q, %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(dest, "stale")); err == nil {
		t.Fatal("--clean did not remove stale")
	}
}

func TestHelperExtractKeep(t *testing.T) {
	dest := t.TempDir()
	for _, f := range []string{"stale", "tmp/live", "x.log"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dest, f)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dest, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := newRegistry()
	r.register("helper", helperCommand(helperTar(t)))
	var out, errOut bytes.Buffer
	args := []string{"helper", "extract", "--dest", dest, "--clean", "--keep", "tmp", "--keep", "*.log"}
	if code := r.run(context.Background(), args, &out, &errOut); code != 0 {
		t.Fatalf("exit = %d, stderr %q", code, errOut.String())
	}
	for _, kept := range []string{"tmp/live", "x.log", "a.txt"} {
		if _, err := os.Lstat(filepath.Join(dest, kept)); err != nil {
			t.Errorf("%s missing: %v", kept, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(dest, "stale")); err == nil {
		t.Error("--clean did not remove stale")
	}
}

func TestHelperErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"missing dest", []string{"helper", "extract"}, "--dest"},
		{"unknown subcommand", []string{"helper", "bogus"}, "bogus"},
		{"no subcommand", []string{"helper"}, "usage"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRegistry()
			r.register("helper", helperCommand(helperTar(t)))
			var out, errOut bytes.Buffer
			if code := r.run(context.Background(), tt.args, &out, &errOut); code != 1 {
				t.Fatalf("exit = %d, want 1", code)
			}
			if !strings.Contains(strings.ToLower(errOut.String()), tt.want) {
				t.Fatalf("stderr %q missing %q", errOut.String(), tt.want)
			}
		})
	}
}

func TestHelperHiddenAndDefaultRegistered(t *testing.T) {
	r := newRegistryWith(DefaultDeps())
	cmd, ok := r.commands["helper"]
	if !ok || !cmd.Hidden {
		t.Fatalf("helper registered=%v hidden=%v", ok, cmd.Hidden)
	}
}
