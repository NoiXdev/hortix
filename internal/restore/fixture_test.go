package restore_test

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
	"github.com/noixdev/hortix/internal/restore"
)

const dbPassword = `s3cr et"pa's$word` //nolint:gosec // test secret

func dbContainer(kind string) dockerx.Container {
	env := "MYSQL_ROOT_PASSWORD=" + dbPassword
	if kind == "postgres" {
		env = "POSTGRES_PASSWORD=" + dbPassword
	}
	return dockerx.Container{
		ID: "d1", Name: "shop-db", Image: kind + ":1", Running: true,
		ComposeProject: "shop", ComposeService: "db", ComposeNumber: 1,
		Env:    []string{env},
		Labels: map[string]string{"hortix.job": "shop", "hortix.db": kind, "hortix.db.databases": "shop"},
	}
}

func appContainer() dockerx.Container {
	return dockerx.Container{
		ID: "a1", Name: "shop-app", Image: "shop/app:1", Running: true,
		ComposeProject: "shop", ComposeService: "app", ComposeNumber: 1,
		Mounts: []dockerx.Mount{
			{Type: "volume", Name: "shop_uploads", Destination: "/var/www/uploads"},
			{Type: "bind", Source: "/srv/storage", Destination: "/var/www/storage"},
		},
		Labels: map[string]string{
			"hortix.job": "shop", "hortix.volumes": "uploads", "hortix.paths": "/var/www/storage", "hortix.stop": "true",
		},
	}
}

func workerContainer() dockerx.Container {
	return dockerx.Container{
		ID: "w1", Name: "shop-worker", Image: "shop/app:1", Running: true,
		ComposeProject: "shop", ComposeService: "worker", ComposeNumber: 1,
		Mounts: []dockerx.Mount{{Type: "volume", Name: "shop_queue", Destination: "/queue"}},
		Labels: map[string]string{"hortix.job": "shop", "hortix.volumes": "queue", "hortix.stop": "true"},
	}
}

func dockerTar(t *testing.T, root string, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	must(t, tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: root + "/", Mode: 0o755}))
	for _, n := range slices.Sorted(mapKeys(files)) {
		must(t, tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: root + "/" + n, Mode: 0o644, Size: int64(len(files[n]))}))
		_, err := tw.Write([]byte(files[n]))
		must(t, err)
	}
	must(t, tw.Close())
	return buf.Bytes()
}

func mapKeys(m map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// item is one archive entry to write: a dump (file) or a tree.
type item struct {
	entry archive.Entry
	file  string
	tree  map[string]string
}

type fixture struct {
	t       *testing.T
	f       *dockerxfake.Engine
	key     *age.HybridIdentity
	job     discovery.Job
	path    string
	m       archive.Manifest
	safety  func(ctx context.Context, job discovery.Job) error
	helpers []helperRun // recorded by RunHelperFunc
	items   []item
}

type helperRun struct {
	dest  string
	files []string // tar member names of stdin
}

// newFixture builds a real archive from items and a fake engine with cs.
func newFixture(t *testing.T, items []item, cs ...dockerx.Container) *fixture {
	t.Helper()
	key, err := age.GenerateHybridIdentity()
	must(t, err)
	fx := &fixture{t: t, key: key, f: dockerxfake.New(cs...)}
	fx.safety = func(context.Context, discovery.Job) error {
		fx.f.Calls = append(fx.f.Calls, "safety")
		return nil
	}
	fx.f.RunHelperFunc = func(h dockerx.HelperSpec) (dockerx.ExecResult, error) {
		run := helperRun{dest: h.Cmd[slices.Index(h.Cmd, "--dest")+1]}
		tr := tar.NewReader(h.Stdin)
		for {
			hdr, err := tr.Next()
			if err != nil {
				break
			}
			run.files = append(run.files, hdr.Name)
		}
		_, _ = io.Copy(io.Discard, h.Stdin)
		fx.helpers = append(fx.helpers, run)
		return dockerx.ExecResult{}, nil
	}

	fx.path = filepath.Join(t.TempDir(), "shop.tar.zst.age")
	fx.items = items
	writeArchive(t, fx.path, key, items, nil)

	f, err := os.Open(fx.path) //nolint:gosec // test path
	must(t, err)
	defer func() { _ = f.Close() }()
	fx.m, err = archive.ReadManifest(f, []age.Identity{key})
	must(t, err)

	jobs, err := discovery.Discover(context.Background(), fx.f)
	must(t, err)
	for _, j := range jobs {
		if j.Name == "shop" {
			fx.job = j
		}
	}
	fx.f.Calls = nil
	return fx
}

func (fx *fixture) ids() []age.Identity { return []age.Identity{fx.key} }

func (fx *fixture) plan(sel restore.Selection) restore.Plan {
	fx.t.Helper()
	p, err := restore.BuildPlan(fx.m, fx.job, sel)
	must(fx.t, err)
	return p
}

func (fx *fixture) execute(ctx context.Context, p restore.Plan) error {
	r := restore.NewRestorer(fx.f, "noixdev/hortix:test", nil, fx.safety)
	return r.Execute(ctx, p, fx.job, fx.path, fx.ids(), fx.m)
}

// calls returns the call log without the preflight container listing and
// helper image check.
func (fx *fixture) calls() []string {
	var out []string
	for _, c := range fx.f.CallLog() {
		if c != "list" && !strings.HasPrefix(c, "image ") {
			out = append(out, c)
		}
	}
	return out
}

func filesItems() []item {
	return []item{
		{
			entry: archive.Entry{Kind: archive.KindVolume, Service: "app", Name: "uploads", Path: archive.VolumePath("app", "uploads"), MountDestination: "/var/www/uploads"},
			tree:  map[string]string{"a.txt": "A", "sub/b.txt": "B"},
		},
		{
			entry: archive.Entry{Kind: archive.KindPath, Service: "app", Name: "/var/www/storage", Path: archive.PathPath("app", "/var/www/storage")},
			tree:  map[string]string{"c.txt": "C"},
		},
	}
}

func dbItem(content string) item {
	return item{entry: archive.Entry{Kind: archive.KindDB, Service: "db", Name: "shop", Path: archive.DBPath("db", "shop", ".sql")}, file: content}
}

func testTime() time.Time { return time.Date(2026, 12, 8, 10, 11, 12, 0, time.UTC) }

// writeArchive writes items as an archive at path. A non-nil entries replaces
// the manifest's entries (checksums), so the archive can claim content it
// does not hold.
func writeArchive(t *testing.T, path string, key *age.HybridIdentity, items []item, entries []archive.Entry) {
	t.Helper()
	out, err := os.Create(path) //nolint:gosec // test path
	must(t, err)
	w, err := archive.NewWriter(out, []age.Recipient{key.Recipient()})
	must(t, err)
	w.SpoolDir = t.TempDir()
	m := archive.Manifest{Job: "shop", AgentID: "agent-1", AgentName: "host-1", HortixVersion: "1.2.3", CreatedAt: testTime()}
	for _, it := range items {
		var e archive.Entry
		if it.tree != nil {
			e, err = w.AddTree(it.entry, bytes.NewReader(dockerTar(t, "root", it.tree)), nil)
		} else {
			e, err = w.AddFile(it.entry, strings.NewReader(it.file))
		}
		must(t, err)
		m.Entries = append(m.Entries, e)
	}
	if entries != nil {
		m.Entries = entries
	}
	must(t, w.Close(m))
	must(t, out.Close())
}
