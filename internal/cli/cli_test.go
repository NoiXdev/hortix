package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestRunVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{"version"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr %q)", code, errOut.String())
	}
	if got, want := out.String(), "hortix dev\n"; got != want {
		t.Fatalf("stdout = %q, want %q", got, want)
	}
}

func TestRunUnknown(t *testing.T) {
	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{"nope"}, &out, &errOut)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	for _, want := range []string{`unknown command "nope"`, "Usage: hortix <command>"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("stderr %q missing %q", errOut.String(), want)
		}
	}
}

func TestRunNoArgsPrintsUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Run(context.Background(), nil, &out, &errOut); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "Usage: hortix <command>") {
		t.Errorf("stderr %q missing usage", errOut.String())
	}
}

func TestRunHiddenNotInUsage(t *testing.T) {
	r := newRegistry()
	ran := false
	r.register("secret", Command{
		Summary: "internal helper",
		Hidden:  true,
		Run: func(context.Context, []string, io.Writer, io.Writer) error {
			ran = true
			return nil
		},
	})
	r.register("shown", Command{Summary: "a visible command", Run: func(context.Context, []string, io.Writer, io.Writer) error { return nil }})

	var out, errOut bytes.Buffer
	if code := r.run(context.Background(), []string{"secret"}, &out, &errOut); code != 0 || !ran {
		t.Fatalf("hidden command: code=%d ran=%v, want 0/true", code, ran)
	}

	errOut.Reset()
	if code := r.run(context.Background(), []string{"nope"}, &out, &errOut); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	usage := errOut.String()
	if strings.Contains(usage, "secret") {
		t.Errorf("usage lists hidden command: %q", usage)
	}
	if !strings.Contains(usage, "shown") || !strings.Contains(usage, "a visible command") {
		t.Errorf("usage misses visible command: %q", usage)
	}
}

func TestRunCommandError(t *testing.T) {
	r := newRegistry()
	r.register("boom", Command{Run: func(context.Context, []string, io.Writer, io.Writer) error {
		return errors.New("kaboom")
	}})
	var out, errOut bytes.Buffer
	if code := r.run(context.Background(), []string{"boom"}, &out, &errOut); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "kaboom") {
		t.Errorf("stderr %q missing error message", errOut.String())
	}
}

func TestRegisterDuplicatePanics(t *testing.T) {
	r := newRegistry()
	cmd := Command{Run: func(context.Context, []string, io.Writer, io.Writer) error { return nil }}
	r.register("dup", cmd)
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic on duplicate registration")
		}
	}()
	r.register("dup", cmd)
}
