package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	archivepkg "github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/dockerx"
)

func otherContainer() dockerx.Container {
	return dockerx.Container{
		ID: "o1", Name: "other-app", Image: "shop/app:1", Running: true,
		ComposeProject: "other", ComposeService: "app", ComposeNumber: 1,
		Mounts: []dockerx.Mount{{Type: "volume", Name: "other_uploads", Destination: "/var/www/uploads"}},
		Labels: map[string]string{"hortix.job": "other", "hortix.volumes": "uploads"},
	}
}

func mutated(h *harness) bool {
	return slices.ContainsFunc(h.eng.CallLog(), func(c string) bool { return strings.HasPrefix(c, "stop ") }) || len(h.eng.HelperLog()) > 0
}

func TestConfirmHonoursCancellation(t *testing.T) {
	h := newHarness(t, false, appContainer())
	id, rec := h.keygen()
	arch := h.backupLocal("shop", rec)

	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	h.ctx, h.reader = ctx, pr
	time.AfterFunc(100*time.Millisecond, cancel)

	type result struct {
		code        int
		out, errOut string
	}
	done := make(chan result, 1)
	go func() {
		c, o, e := h.run("restore", "--job", "shop", "--archive", arch, "--identity", id)
		done <- result{c, o, e}
	}()
	select {
	case r := <-done:
		if r.code != 1 || !strings.Contains(r.errOut, "nothing was changed") {
			t.Fatalf("code=%d stderr=%q", r.code, r.errOut)
		}
		if mutated(h) {
			t.Error("restore touched containers")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("restore hangs at the confirmation prompt after cancellation")
	}
}

func TestRestoreJobMismatch(t *testing.T) {
	setup := func(t *testing.T) (*harness, string, string) {
		h := newHarness(t, false, appContainer(), otherContainer())
		id, rec := h.keygen()
		return h, id, h.backupLocal("shop", rec)
	}
	t.Run("refused before prompt and mutation", func(t *testing.T) {
		h, id, arch := setup(t)
		h.stdin = "other\n"
		code, out, errOut := h.run("restore", "--job", "other", "--archive", arch, "--identity", id)
		want := `archive belongs to job "shop", not "other"; pass --from-job shop to restore it into "other"`
		if code != 1 || !strings.Contains(errOut, want) {
			t.Fatalf("code=%d stderr=%q", code, errOut)
		}
		if strings.Contains(out, "Type the job name") || mutated(h) {
			t.Errorf("prompted or mutated: out=%q", out)
		}
		for _, w := range []string{"shop", "agent-1", "box"} {
			if !strings.Contains(out, w) {
				t.Errorf("manifest header missing %q: %q", w, out)
			}
		}
	})
	t.Run("matching override is accepted", func(t *testing.T) {
		h, id, arch := setup(t)
		code, _, errOut := h.run("restore", "--job", "other", "--archive", arch, "--identity", id, "--from-job", "shop", "--yes", "--no-safety-backup")
		if code != 0 {
			t.Fatalf("code=%d stderr=%q", code, errOut)
		}
	})
	t.Run("wrong override is refused", func(t *testing.T) {
		h, id, arch := setup(t)
		code, _, errOut := h.run("restore", "--job", "other", "--archive", arch, "--identity", id, "--from-job", "nope", "--yes")
		if code != 1 || !strings.Contains(errOut, `archive belongs to job "shop"`) || mutated(h) {
			t.Fatalf("code=%d stderr=%q mutated=%v", code, errOut, mutated(h))
		}
	})
}

func TestRestoreSafetySwitchesIgnoreEnv(t *testing.T) {
	t.Run("HORTIX_YES still prompts", func(t *testing.T) {
		h := newHarness(t, false, appContainer())
		id, rec := h.keygen()
		arch := h.backupLocal("shop", rec)
		h.env["HORTIX_YES"] = "true"
		code, out, _ := h.run("restore", "--job", "shop", "--archive", arch, "--identity", id)
		if code != 1 || !strings.Contains(out, "Type the job name to confirm:") || mutated(h) {
			t.Fatalf("code=%d out=%q mutated=%v", code, out, mutated(h))
		}
	})
	t.Run("HORTIX_NO_SAFETY_BACKUP still backs up", func(t *testing.T) {
		h := newHarness(t, false, appContainer())
		id, rec := h.keygen()
		arch := h.backupLocal("shop", rec)
		h.env["HORTIX_NO_SAFETY_BACKUP"] = "true"
		out := h.mustRun("restore", "--job", "shop", "--archive", arch, "--identity", id, "--yes")
		if !strings.Contains(out, "safety backup kept at") || strings.Contains(out, "warning: no safety backup") {
			t.Fatalf("out=%q", out)
		}
	})
	t.Run("usage documents flag-only switches", func(t *testing.T) {
		h := newHarness(t, false)
		_, _, errOut := h.run("restore", "-h")
		if !strings.Contains(errOut, "never read from the environment") {
			t.Errorf("usage lacks the note: %q", errOut)
		}
	})
}

func TestBackupAllWithoutJobs(t *testing.T) {
	h := newHarness(t, false)
	_, rec := h.keygen()
	code, _, errOut := h.run("backup", "--all", "--recipient", rec)
	if code != 1 || !strings.Contains(errOut, "no jobs found") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestAgentIDHandling(t *testing.T) {
	uuidRe := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	deps := func(env map[string]string) Deps {
		return Deps{Getenv: func(k string) string { return env[k] }, Hostname: func() (string, error) { return "the-host", nil }}
	}
	data := filepath.Join(t.TempDir(), "data")
	env := map[string]string{"HORTIX_DATA_DIR": data}

	cfg, err := loadConfig(deps(env), agentIDCreate)
	if err != nil {
		t.Fatal(err)
	}
	if !uuidRe.MatchString(cfg.AgentID) {
		t.Errorf("agent id %q is not a UUIDv4", cfg.AgentID)
	}
	if cfg.AgentName != "the-host" {
		t.Errorf("name = %q, want hostname fallback", cfg.AgentName)
	}
	fi, _ := os.Stat(filepath.Join(data, "agent-id"))
	di, _ := os.Stat(data)
	if fi == nil || fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
		t.Errorf("agent-id mode %v, data dir mode %v", fi, di)
	}
	again, err := loadConfig(deps(env), agentIDRequired)
	if err != nil || again.AgentID != cfg.AgentID {
		t.Errorf("re-read id = %q, %v; want %q", again.AgentID, err, cfg.AgentID)
	}
	env["HORTIX_AGENT_ID"], env["HORTIX_AGENT_NAME"] = "explicit", "named"
	cfg, err = loadConfig(deps(env), agentIDRequired)
	if err != nil || cfg.AgentID != "explicit" || cfg.AgentName != "named" {
		t.Errorf("env override: %+v, %v", cfg, err)
	}
}

func TestReadOnlyCommandsDoNotCreateAgentID(t *testing.T) {
	want := "no agent id on this host yet; run a backup first or set HORTIX_AGENT_ID"
	h := newHarness(t, true, appContainer())
	id, rec := h.keygen()
	h.mustRun("backup", "--job", "shop", "--recipient", rec) // with HORTIX_AGENT_ID: no agent-id file
	key := h.fake.Keys()[0]
	delete(h.env, "HORTIX_AGENT_ID")

	code, _, errOut := h.run("archive", "list", "--job", "shop")
	if code != 1 || !strings.Contains(errOut, want) {
		t.Errorf("archive list: code=%d stderr=%q", code, errOut)
	}
	// inspect names the key in full: it needs no agent id
	if out := h.mustRun("archive", "inspect", key, "--identity", id); !strings.Contains(out, "Job:      shop") {
		t.Errorf("archive inspect output %q", out)
	}
	if _, err := os.Stat(filepath.Join(h.data, "agent-id")); err == nil {
		t.Fatal("read-only command created agent-id")
	}
	h.mustRun("backup", "--job", "shop", "--recipient", rec)
	if _, err := os.Stat(filepath.Join(h.data, "agent-id")); err != nil {
		t.Errorf("backup did not create agent-id: %v", err)
	}
}

func TestAgentIDValidation(t *testing.T) {
	tests := []struct {
		id string
		ok bool
	}{
		{"agent-1", true},
		{"0f1e2d3c-4b5a-4968-8776-655443322110", true},
		{"host.example_1", true},
		{strings.Repeat("a", 64), true},
		{strings.Repeat("a", 65), false},
		{"../evil", false},
		{"a..b", false},
		{".hidden", false},
		{"with/slash", false},
		{"with space", false},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			h := newHarness(t, true, appContainer())
			h.env["HORTIX_AGENT_ID"] = tt.id
			code, _, errOut := h.run("archive", "list", "--job", "shop")
			if tt.ok && code != 0 {
				t.Fatalf("code=%d stderr=%q", code, errOut)
			}
			if !tt.ok && (code != 2 || !strings.Contains(errOut, "HORTIX_AGENT_ID")) {
				t.Fatalf("code=%d stderr=%q, want usage error naming HORTIX_AGENT_ID", code, errOut)
			}
		})
	}
}

func TestS3Config(t *testing.T) {
	d := func(env map[string]string) Deps {
		return Deps{Getenv: func(k string) string { return env[k] }, Hostname: func() (string, error) { return "h", nil }}
	}
	base := map[string]string{"HORTIX_AGENT_ID": "a", "HORTIX_DATA_DIR": t.TempDir()}
	cfg, err := loadConfig(d(base), agentIDRequired)
	if err != nil {
		t.Fatal(err)
	}
	if ts, err := s3Targets(cfg); err != nil || len(ts) != 0 {
		t.Errorf("no endpoint: %v, %v", ts, err)
	}
	for _, missing := range []string{"HORTIX_S3_BUCKET", "HORTIX_S3_ACCESS_KEY", "HORTIX_S3_SECRET_KEY"} {
		env := map[string]string{
			"HORTIX_AGENT_ID": "a", "HORTIX_DATA_DIR": base["HORTIX_DATA_DIR"], "HORTIX_S3_ENDPOINT": "s3.example.com",
			"HORTIX_S3_BUCKET": "b", "HORTIX_S3_ACCESS_KEY": "ak", "HORTIX_S3_SECRET_KEY": s3Secret,
		}
		delete(env, missing)
		_, err := loadConfig(d(env), agentIDRequired)
		if err == nil || !strings.Contains(err.Error(), missing) || strings.Contains(err.Error(), s3Secret) {
			t.Errorf("missing %s: err = %v", missing, err)
		}
	}
	env := map[string]string{
		"HORTIX_AGENT_ID": "a", "HORTIX_DATA_DIR": base["HORTIX_DATA_DIR"], "HORTIX_S3_ENDPOINT": "s3.example.com",
		"HORTIX_S3_BUCKET": "b", "HORTIX_S3_ACCESS_KEY": "ak", "HORTIX_S3_SECRET_KEY": "sk",
	}
	cfg, err = loadConfig(d(env), agentIDRequired)
	if err != nil {
		t.Fatal(err)
	}
	if ts, err := s3Targets(cfg); err != nil || len(ts) != 1 {
		t.Errorf("configured: %v, %v", ts, err)
	}
}

func identityFile(t *testing.T, path string) []age.Identity {
	t.Helper()
	f, err := os.Open(path) //nolint:gosec // test path
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	ids, err := age.ParseIdentities(f)
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestSafetyArchiveRecipients(t *testing.T) {
	h := newHarness(t, true, appContainer())
	id, rec := h.keygen()
	extraID, extraRec := h.keygen()
	h.mustRun("backup", "--job", "shop", "--recipient", rec)
	key := h.fake.Keys()[0]
	h.mustRun("restore", "--job", "shop", "--archive", key, "--identity", id, "--yes", "--recipient", extraRec)
	var pre string
	for _, k := range h.fake.Keys() {
		if strings.Contains(k, "/pre-restore/") {
			pre = k
		}
	}
	if pre == "" {
		t.Fatalf("no pre-restore archive in %v", h.fake.Keys())
	}
	data, _ := h.fake.Data(pre)
	for name, path := range map[string]string{"restore identity": id, "extra recipient": extraID} {
		m, err := archivepkg.ReadManifest(bytes.NewReader(data), identityFile(t, path))
		if err != nil || m.Job != "shop" {
			t.Errorf("%s cannot open the safety archive: %v", name, err)
		}
	}
}

func TestMixedRecipientKindsRefused(t *testing.T) {
	x, err := age.GenerateX25519Identity() //nolint:staticcheck // X25519 on purpose: tests the mixed-kind check
	if err != nil {
		t.Fatal(err)
	}
	const want = "cannot mix post-quantum (age1pq"
	t.Run("backup", func(t *testing.T) {
		h := newHarness(t, false, appContainer())
		_, rec := h.keygen("--post-quantum")
		code, _, errOut := h.run("backup", "--job", "shop", "--recipient", rec, "--recipient", x.Recipient().String())
		if code != 1 || !strings.Contains(errOut, want) {
			t.Fatalf("code=%d stderr=%q", code, errOut)
		}
		if mutated(h) || len(h.eng.CallLog()) > 1 {
			t.Errorf("backup started: %v", h.eng.CallLog())
		}
	})
	t.Run("restore checks identity plus extra recipient before the prompt", func(t *testing.T) {
		h := newHarness(t, false, appContainer())
		id, rec := h.keygen("--post-quantum")
		arch := h.backupLocal("shop", rec)
		code, out, errOut := h.run("restore", "--job", "shop", "--archive", arch, "--identity", id, "--recipient", x.Recipient().String())
		if code != 1 || !strings.Contains(errOut, want) {
			t.Fatalf("code=%d stderr=%q", code, errOut)
		}
		if strings.Contains(out, "Type the job name") || mutated(h) {
			t.Errorf("prompted or mutated: %q", out)
		}
	})
}

func TestUsageValidation(t *testing.T) {
	h := newHarness(t, false, appContainer())
	_, rec := h.keygen()
	for _, args := range [][]string{
		{"discover", "extra"},
		{"backup", "--job", "shop", "--recipient", rec, "extra"},
		{"restore", "--job", "shop", "--archive", "a", "--identity", "i", "extra"},
	} {
		if code, _, errOut := h.run(args...); code != 2 || !strings.Contains(errOut, `unexpected argument "extra"`) {
			t.Errorf("%v: code=%d stderr=%q", args, code, errOut)
		}
	}
	code, _, errOut := h.run("restore")
	if code != 2 || !strings.Contains(errOut, "--job is required") {
		t.Errorf("required order: code=%d stderr=%q", code, errOut)
	}
}

func TestFormatSize(t *testing.T) {
	tests := []struct {
		n    int64
		want string
	}{
		{0, "0 B"}, {1023, "1023 B"}, {1024, "1.0 KiB"}, {1 << 20, "1.0 MiB"},
		{1 << 50, "1.0 PiB"}, {1 << 60, "1.0 EiB"}, {1<<63 - 1, "8.0 EiB"},
	}
	for _, tc := range tests {
		if got := formatSize(tc.n); got != tc.want {
			t.Errorf("formatSize(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

func TestArchiveListWithoutTargets(t *testing.T) {
	h := newHarness(t, false)
	out := h.mustRun("archive", "list", "--job", "shop")
	if !strings.Contains(out, "no targets configured") || strings.Contains(out, "TARGET") {
		t.Errorf("out = %q", out)
	}
}
