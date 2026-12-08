package cli

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
	"github.com/noixdev/hortix/internal/target"
	"github.com/noixdev/hortix/internal/target/targetfake"
)

const s3Secret = "s3-secret-key-value-9f3a" //nolint:gosec // test secret

func appContainer() dockerx.Container {
	return dockerx.Container{
		ID: "a1", Name: "shop-app", Image: "shop/app:1", Running: true,
		ComposeProject: "shop", ComposeService: "app", ComposeNumber: 1,
		Mounts: []dockerx.Mount{{Type: "volume", Name: "shop_uploads", Destination: "/var/www/uploads"}},
		Labels: map[string]string{"hortix.job": "shop", "hortix.volumes": "uploads", "hortix.stop": "true"},
	}
}

func workerContainer() dockerx.Container {
	return dockerx.Container{
		ID: "w1", Name: "shop-worker", Image: "shop/app:1", Running: true,
		ComposeProject: "shop", ComposeService: "worker", ComposeNumber: 1,
		Mounts: []dockerx.Mount{{Type: "volume", Name: "shop_queue", Destination: "/queue"}},
		Labels: map[string]string{"hortix.job": "shop", "hortix.volumes": "queue"},
	}
}

func dockerTar(t *testing.T, root string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, h := range []*tar.Header{
		{Typeflag: tar.TypeDir, Name: root + "/", Mode: 0o755},
		{Typeflag: tar.TypeReg, Name: root + "/a.txt", Mode: 0o644, Size: 1},
	} {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := tw.Write([]byte("A")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type harness struct {
	t       *testing.T
	eng     *dockerxfake.Engine
	targets []target.Target
	fake    *targetfake.Target
	env     map[string]string
	stdin   string
	reader  io.Reader // overrides stdin when set
	ctx     context.Context
	clock   time.Time
	data    string
}

func newHarness(t *testing.T, withTarget bool, cs ...dockerx.Container) *harness {
	t.Helper()
	h := &harness{
		t: t, eng: dockerxfake.New(cs...),
		clock: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC),
		data:  t.TempDir(),
	}
	h.eng.CopyFromFunc = func(_, p string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(dockerTar(t, filepath.Base(p)))), nil
	}
	h.eng.RunHelperFunc = func(hs dockerx.HelperSpec) (dockerx.ExecResult, error) {
		_, _ = io.Copy(io.Discard, hs.Stdin)
		return dockerx.ExecResult{}, nil
	}
	if withTarget {
		h.fake = targetfake.New("fake")
		h.targets = []target.Target{h.fake}
	}
	h.env = map[string]string{
		"HORTIX_DATA_DIR": h.data, "HORTIX_AGENT_ID": "agent-1", "HORTIX_AGENT_NAME": "box",
	}
	return h
}

func (h *harness) run(args ...string) (code int, stdout, stderr string) {
	h.t.Helper()
	stdin := h.reader
	if stdin == nil {
		stdin = strings.NewReader(h.stdin)
	}
	ctx := h.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	d := Deps{
		Engine:  func(context.Context) (dockerx.Engine, error) { return h.eng, nil },
		Targets: func(Config) ([]target.Target, error) { return h.targets, nil },
		Stdin:   stdin,
		Now: func() time.Time {
			h.clock = h.clock.Add(time.Second)
			return h.clock
		},
		Getenv:   func(k string) string { return h.env[k] },
		Hostname: func() (string, error) { return "host", nil },
	}
	var out, errOut bytes.Buffer
	code = newRegistryWith(d).run(ctx, args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func (h *harness) mustRun(args ...string) string {
	h.t.Helper()
	code, out, errOut := h.run(args...)
	if code != 0 {
		h.t.Fatalf("hortix %v: exit %d\nstdout: %s\nstderr: %s", args, code, out, errOut)
	}
	return out
}

// keygen creates an identity file and returns its path and recipient; extra
// is passed to the command (for example --post-quantum).
func (h *harness) keygen(extra ...string) (path, recipient string) {
	h.t.Helper()
	path = filepath.Join(h.t.TempDir(), "key.txt")
	recipient = strings.TrimSpace(h.mustRun(append([]string{"keygen", "--out", path}, extra...)...))
	return path, recipient
}

var keptRe = regexp.MustCompile(`archive kept at (\S+)`)

// backupLocal runs a target-less backup and returns the archive path.
func (h *harness) backupLocal(job, recipient string) string {
	h.t.Helper()
	out := h.mustRun("backup", "--job", job, "--recipient", recipient)
	m := keptRe.FindStringSubmatch(out)
	if m == nil {
		h.t.Fatalf("no archive path in output %q", out)
	}
	h.eng.Calls, h.eng.Helpers = nil, nil // later assertions look at the restore only
	return m[1]
}
