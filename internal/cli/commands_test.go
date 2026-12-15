package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	archivepkg "github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/dockerx"
)

func TestKeygen(t *testing.T) {
	h := newHarness(t, false)
	path, recipient := h.keygen()
	if !strings.HasPrefix(recipient, "age1") {
		t.Fatalf("recipient = %q", recipient)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}
	body, _ := os.ReadFile(path) //nolint:gosec // test path
	if !strings.Contains(string(body), "AGE-SECRET-KEY-1") || strings.HasPrefix(recipient, "age1pq") {
		t.Errorf("default identity is not X25519: %.20q, recipient %.10q", body, recipient)
	}

	t.Run("post-quantum on request", func(t *testing.T) {
		pq := filepath.Join(t.TempDir(), "pq.txt")
		rec := strings.TrimSpace(h.mustRun("keygen", "--out", pq, "--post-quantum"))
		b, _ := os.ReadFile(pq) //nolint:gosec // test path
		if !strings.HasPrefix(rec, "age1pq") || !strings.Contains(string(b), "AGE-SECRET-KEY-PQ-") {
			t.Errorf("not a hybrid key: recipient %.10q", rec)
		}
	})

	t.Run("refuses to overwrite", func(t *testing.T) {
		code, _, errOut := h.run("keygen", "--out", path)
		if code != 2 || !strings.Contains(errOut, "already exists") {
			t.Fatalf("code=%d stderr=%q", code, errOut)
		}
		after, _ := os.ReadFile(path) //nolint:gosec // test path
		if !bytes.Equal(after, body) {
			t.Error("identity was overwritten")
		}
	})
}

func TestFlagEnvDefaultPrecedence(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		env      map[string]string
		wantCode int
		wantFile string // "flag", "env" or "" (none created)
	}{
		{"flag beats env", []string{"--out", "FLAG"}, map[string]string{"HORTIX_OUT": "ENV"}, 0, "flag"},
		{"env beats default", nil, map[string]string{"HORTIX_OUT": "ENV"}, 0, "env"},
		{"default is unset", nil, nil, 2, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, false)
			dir := t.TempDir()
			fix := func(s string) string { return strings.ReplaceAll(s, "FLAG", filepath.Join(dir, "flag.txt")) }
			args := []string{"keygen"}
			for _, a := range tc.args {
				args = append(args, fix(a))
			}
			for k, v := range tc.env {
				h.env[k] = strings.ReplaceAll(v, "ENV", filepath.Join(dir, "env.txt"))
			}
			code, _, errOut := h.run(args...)
			if code != tc.wantCode {
				t.Fatalf("exit %d, want %d (stderr %q)", code, tc.wantCode, errOut)
			}
			for _, name := range []string{"flag", "env"} {
				_, err := os.Stat(filepath.Join(dir, name+".txt"))
				if (err == nil) != (name == tc.wantFile) {
					t.Errorf("%s.txt exists=%v, want %v", name, err == nil, name == tc.wantFile)
				}
			}
		})
	}

	t.Run("bad bool env is a usage error naming the variable", func(t *testing.T) {
		h := newHarness(t, false, appContainer())
		h.env["HORTIX_KEEP_LOCAL"] = "maybe"
		code, _, errOut := h.run("backup", "--job", "shop", "--recipient", "age1x")
		if code != 2 || !strings.Contains(errOut, "HORTIX_KEEP_LOCAL") {
			t.Fatalf("code=%d stderr=%q", code, errOut)
		}
	})
}

func TestDiscover(t *testing.T) {
	bad := dockerx.Container{
		ID: "b1", Name: "odd", Running: true,
		Labels: map[string]string{"hortix.job": "Not Valid"},
	}
	db := dockerx.Container{
		ID: "d1", Name: "shop-db", Running: true, ComposeProject: "shop", ComposeService: "db", ComposeNumber: 1,
		Env:    []string{"MYSQL_ROOT_PASSWORD=topsecret-pw"},
		Labels: map[string]string{"hortix.job": "shop", "hortix.db": "mysql"},
	}
	h := newHarness(t, false, appContainer(), db, bad)
	code, out, errOut := h.run("discover")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	for _, want := range []string{"JOB", "SERVICE", "CONTAINER", "WHAT", "shop-app", "volume uploads", "stop", "db mysql (all)", "problem:", "odd"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out+errOut, "topsecret-pw") {
		t.Error("container env leaked")
	}
}

func TestBackup(t *testing.T) {
	t.Run("no recipient is a usage error", func(t *testing.T) {
		h := newHarness(t, false, appContainer())
		code, _, errOut := h.run("backup", "--job", "shop")
		if code != 2 || !strings.Contains(errOut, "at least one --recipient or --recipient-file is required") {
			t.Fatalf("code=%d stderr=%q", code, errOut)
		}
	})
	t.Run("job xor all", func(t *testing.T) {
		h := newHarness(t, false, appContainer())
		for _, args := range [][]string{{"backup", "--recipient", "x"}, {"backup", "--job", "shop", "--all", "--recipient", "x"}} {
			if code, _, _ := h.run(args...); code != 2 {
				t.Errorf("%v: exit %d, want 2", args, code)
			}
		}
	})
	t.Run("unknown job fails", func(t *testing.T) {
		h := newHarness(t, false, appContainer())
		_, rec := h.keygen()
		code, _, errOut := h.run("backup", "--job", "nope", "--recipient", rec)
		if code != 1 || !strings.Contains(errOut, `"nope"`) {
			t.Fatalf("code=%d stderr=%q", code, errOut)
		}
	})
	t.Run("no targets keeps archive in scratch", func(t *testing.T) {
		h := newHarness(t, false, appContainer())
		_, rec := h.keygen()
		out := h.mustRun("backup", "--job", "shop", "--recipient", rec)
		if !strings.Contains(out, "shop: no targets configured; archive kept at ") {
			t.Fatalf("output %q", out)
		}
		path := keptRe.FindStringSubmatch(out)[1]
		if _, err := os.Stat(path); err != nil {
			t.Errorf("archive missing: %v", err)
		}
		if !strings.HasPrefix(path, filepath.Join(h.data, "scratch")) {
			t.Errorf("archive %q not in scratch", path)
		}
	})
	t.Run("uploads to targets", func(t *testing.T) {
		h := newHarness(t, true, appContainer())
		_, rec := h.keygen()
		out := h.mustRun("backup", "--all", "--recipient", rec)
		if !strings.Contains(out, "shop: ok shop-") || !strings.Contains(out, "-> 1 target(s)") {
			t.Fatalf("output %q", out)
		}
		keys := h.fake.Keys()
		if len(keys) != 1 || !strings.HasPrefix(keys[0], "agent-1/shop/shop-") {
			t.Fatalf("keys = %v", keys)
		}
	})
	t.Run("retention flags apply", func(t *testing.T) {
		h := newHarness(t, true, appContainer())
		_, rec := h.keygen()
		for range 3 {
			h.mustRun("backup", "--job", "shop", "--recipient", rec, "--keep-last", "2")
		}
		if n := len(h.fake.Keys()); n != 2 {
			t.Fatalf("%d archives kept, want 2: %v", n, h.fake.Keys())
		}
	})
	t.Run("recipients from env list and file", func(t *testing.T) {
		h := newHarness(t, true, appContainer())
		idA, recA := h.keygen()
		idB, recB := h.keygen()
		idC, recC := h.keygen()
		file := filepath.Join(t.TempDir(), "recipients.txt")
		if err := os.WriteFile(file, []byte("# team key\n"+recC+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		h.env["HORTIX_RECIPIENT"] = recA + "," + recB
		h.mustRun("backup", "--job", "shop", "--recipient-file", file)
		key := h.fake.Keys()[0]
		for _, id := range []string{idA, idB, idC} {
			h.mustRun("archive", "inspect", key, "--identity", id)
		}
	})
}

func TestArchiveListAndInspect(t *testing.T) {
	h := newHarness(t, true, appContainer())
	id, rec := h.keygen()
	h.mustRun("backup", "--job", "shop", "--recipient", rec)
	h.fake.Seed("agent-1/shop/pre-restore/shop-20260101T000000Z.tar.zst.age", []byte("x"), h.clock)
	key := h.fake.Keys()[1] // sorts after the pre-restore/ object

	out := h.mustRun("archive", "list", "--job", "shop")
	for _, want := range []string{"TARGET", "KIND", "KEY", "SIZE", "TIME", "fake", "backup", "pre-restore", key} {
		if !strings.Contains(out, want) {
			t.Errorf("list missing %q:\n%s", want, out)
		}
	}

	out = h.mustRun("archive", "inspect", key, "--identity", id)
	for _, want := range []string{"shop", "agent-1", "KIND", "SERVICE", "NAME", "PATH", "SIZE", "volume", "uploads"} {
		if !strings.Contains(out, want) {
			t.Errorf("inspect missing %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "Recipients:") || !strings.Contains(out, rec) {
		t.Errorf("inspect lacks the recipients section with %s:\n%s", rec, out)
	}
	out = h.mustRun("archive", "inspect", key, "--identity", id, "--json")
	if !strings.Contains(out, `"job": "shop"`) && !strings.Contains(out, `"job":"shop"`) {
		t.Errorf("json output: %s", out)
	}
	if !strings.Contains(out, `"recipients"`) || !strings.Contains(out, rec) {
		t.Errorf("json output lacks recipients: %s", out)
	}
	if left, _ := filepath.Glob(filepath.Join(h.data, "scratch", "*.age")); len(left) != 0 {
		t.Errorf("scratch not cleaned: %v", left)
	}
}

func TestRestore(t *testing.T) {
	scratchFiles := func(h *harness) int {
		es, _ := os.ReadDir(filepath.Join(h.data, "scratch"))
		n := 0
		for _, e := range es {
			if strings.HasSuffix(e.Name(), ".age") {
				n++
			}
		}
		return n
	}
	touched := func(h *harness) bool {
		return slices.ContainsFunc(h.eng.CallLog(), func(c string) bool { return strings.HasPrefix(c, "stop ") }) || len(h.eng.HelperLog()) > 0
	}

	t.Run("wrong confirmation changes nothing", func(t *testing.T) {
		h := newHarness(t, false, appContainer())
		id, rec := h.keygen()
		arch := h.backupLocal("shop", rec)
		h.stdin = "nope\n"
		code, out, errOut := h.run("restore", "--job", "shop", "--archive", arch, "--identity", id)
		if code != 1 || !strings.Contains(errOut, "confirmation did not match; nothing was changed") {
			t.Fatalf("code=%d stderr=%q", code, errOut)
		}
		if !strings.Contains(out, "Type the job name to confirm:") || touched(h) {
			t.Errorf("prompt shown=%v touched=%v", strings.Contains(out, "Type the job name"), touched(h))
		}
	})

	t.Run("empty stdin changes nothing", func(t *testing.T) {
		h := newHarness(t, false, appContainer())
		id, rec := h.keygen()
		arch := h.backupLocal("shop", rec)
		code, _, _ := h.run("restore", "--job", "shop", "--archive", arch, "--identity", id)
		if code != 1 || touched(h) {
			t.Fatalf("code=%d touched=%v", code, touched(h))
		}
	})

	t.Run("unmapped entries refuse", func(t *testing.T) {
		h := newHarness(t, false, appContainer(), workerContainer())
		id, rec := h.keygen()
		arch := h.backupLocal("shop", rec)
		h.eng.Containers = []dockerx.Container{appContainer()}
		code, _, errOut := h.run("restore", "--job", "shop", "--archive", arch, "--identity", id, "--yes")
		if code != 1 || !strings.Contains(errOut, "volumes/worker/queue") || !strings.Contains(errOut, "--skip-unmapped") {
			t.Fatalf("code=%d stderr=%q", code, errOut)
		}
		if touched(h) {
			t.Error("restore touched containers")
		}

		code, _, errOut = h.run("restore", "--job", "shop", "--archive", arch, "--identity", id, "--yes", "--skip-unmapped")
		if code != 0 {
			t.Fatalf("skip-unmapped: code=%d stderr=%q", code, errOut)
		}
	})

	t.Run("confirmation executes with safety backup", func(t *testing.T) {
		h := newHarness(t, false, appContainer())
		id, rec := h.keygen()
		arch := h.backupLocal("shop", rec)
		before := scratchFiles(h)
		h.stdin = "shop\n"
		code, out, errOut := h.run("restore", "--job", "shop", "--archive", arch, "--identity", id)
		if code != 0 {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
		}
		if len(h.eng.HelperLog()) == 0 {
			t.Error("no helper ran")
		}
		if !strings.Contains(out, "safety backup") || scratchFiles(h) != before+1 {
			t.Errorf("safety backup missing: out=%q files %d->%d", out, before, scratchFiles(h))
		}
		if strings.Contains(out+errOut, "warning: no safety backup") {
			t.Error("unexpected warning")
		}
	})

	t.Run("no-safety-backup warns and skips", func(t *testing.T) {
		h := newHarness(t, false, appContainer())
		id, rec := h.keygen()
		arch := h.backupLocal("shop", rec)
		before := scratchFiles(h)
		code, out, errOut := h.run("restore", "--job", "shop", "--archive", arch, "--identity", id, "--yes", "--no-safety-backup")
		if code != 0 {
			t.Fatalf("code=%d stderr=%q", code, errOut)
		}
		if !strings.Contains(out+errOut, "warning: no safety backup will be taken") || scratchFiles(h) != before {
			t.Errorf("out=%q err=%q files %d->%d", out, errOut, before, scratchFiles(h))
		}
	})

	t.Run("restores from a target key and cleans download", func(t *testing.T) {
		h := newHarness(t, true, appContainer())
		id, rec := h.keygen()
		h.mustRun("backup", "--job", "shop", "--recipient", rec)
		key := h.fake.Keys()[0]
		out := h.mustRun("restore", "--job", "shop", "--archive", key, "--identity", id, "--yes")
		if !strings.Contains(out, "safety backup") {
			t.Errorf("out %q", out)
		}
		if n := len(h.fake.Keys()); n != 2 {
			t.Errorf("keys = %v, want regular + pre-restore", h.fake.Keys())
		}
		if !slices.ContainsFunc(h.fake.Keys(), func(k string) bool { return strings.Contains(k, "/pre-restore/") }) {
			t.Errorf("no pre-restore archive in %v", h.fake.Keys())
		}
		if scratchFiles(h) != 0 {
			t.Error("downloaded archive left in scratch")
		}
	})
}

func TestSecretsNeverPrinted(t *testing.T) {
	h := newHarness(t, true, appContainer())
	h.env["HORTIX_S3_SECRET_KEY"] = s3Secret
	h.env["HORTIX_S3_ENDPOINT"] = "s3.example.com"
	h.env["HORTIX_S3_ACCESS_KEY"] = "AKIAEXAMPLE"
	// bucket intentionally missing: config validation must name it, not the secret
	code, out, errOut := h.run("archive", "list", "--job", "shop")
	if code != 1 || !strings.Contains(errOut, "HORTIX_S3_BUCKET") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	all := out + errOut

	h.env["HORTIX_S3_BUCKET"] = "b"
	id, rec := h.keygen()
	idBody, _ := os.ReadFile(id) //nolint:gosec // test path
	var secretKey string
	for line := range strings.SplitSeq(string(idBody), "\n") {
		if strings.HasPrefix(line, "AGE-SECRET-KEY") {
			secretKey = line
		}
	}
	if secretKey == "" {
		t.Fatal("no secret key in identity file")
	}
	for _, args := range [][]string{
		{"backup", "--job", "shop", "--recipient", rec},
		{"archive", "list", "--job", "shop"},
		{"restore", "--job", "shop", "--archive", "agent-1/shop/missing.tar.zst.age", "--identity", id, "--yes"},
		{"discover"},
	} {
		_, o, e := h.run(args...)
		all += o + e
	}
	for _, secret := range []string{s3Secret, secretKey} {
		if strings.Contains(all, secret) {
			t.Errorf("secret %.8q... leaked into output", secret)
		}
	}
}

func TestArchiveInspectWithoutRecordedRecipients(t *testing.T) {
	h := newHarness(t, true, appContainer())
	id, rec := h.keygen()
	rcpts, err := parseAgeRecipients(strings.NewReader(rec))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w, err := archivepkg.NewWriter(&buf, rcpts)
	if err != nil {
		t.Fatal(err)
	}
	// An archive made before manifests listed their recipients.
	if err := w.Close(archivepkg.Manifest{Format: archivepkg.FormatVersion, Job: "shop", AgentID: "agent-1", AgentName: "host-1"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "old.tar.zst.age")
	if err := os.WriteFile(file, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := h.mustRun("archive", "inspect", file, "--identity", id); !strings.Contains(out, "Recipients: not recorded") {
		t.Errorf("inspect output lacks the not-recorded line:\n%s", out)
	}
	if out := h.mustRun("archive", "inspect", file, "--identity", id, "--json"); strings.Contains(out, `"recipients"`) {
		t.Errorf("json output must omit recipients:\n%s", out)
	}
}
