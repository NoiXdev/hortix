package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/dockerx"
)

// entryMembers returns the tar member names of every volume/path entry.
func entryMembers(t *testing.T, path string, id age.Identity) map[string][]string {
	t.Helper()
	f, err := os.Open(path) //nolint:gosec // test path
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	m, err := archive.ReadManifest(f, []age.Identity{id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	err = archive.Extract(f, []age.Identity{id}, func(e archive.Entry) bool { return e.Kind != archive.KindDB }, m,
		func(e archive.Entry, r io.Reader) error {
			tr := tar.NewReader(r)
			for {
				h, err := tr.Next()
				if errors.Is(err, io.EOF) {
					return nil
				}
				if err != nil {
					return err
				}
				out[e.Path] = append(out[e.Path], h.Name)
			}
		})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestNestedMountsLeftOutOfParentEntry(t *testing.T) {
	app := dockerx.Container{
		ID: "a1", Name: "shop-app", Image: "shop/app:1", Running: true,
		Mounts: []dockerx.Mount{
			{Type: "volume", Name: "outer", Destination: "/data"},
			{Type: "volume", Name: "inner", Destination: "/data/c[1]"},
			{Type: "bind", Source: "/srv/logs", Destination: "/data/logs"},
		},
		Labels: map[string]string{"hortix.job": "shop", "hortix.volumes": "outer,inner", "hortix.exclude": "*.tmp"},
	}
	fx := newFixture(t, app)
	trees := map[string]map[string][]byte{
		"/data": {
			"a.txt": []byte("a"), "b.tmp": []byte("t"), "c1": []byte("not the mount"),
			"c[1]/x": []byte("nested"), "logs/l": []byte("log"), "logsx": []byte("kept"),
		},
		"/data/c[1]": {"x": []byte("nested"), "y.tmp": []byte("t")},
	}
	fx.f.CopyFromFunc = func(_, p string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(dockerTar(t, filepath.Base(p), trees[p]))), nil
	}
	res, err := fx.runner().Run(context.Background(), fx.job())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	got := entryMembers(t, res.ArchivePath, fx.id)
	for k := range got {
		slices.Sort(got[k])
	}
	want := map[string][]string{
		"volumes/shop-app/outer": {"a.txt", "c1", "logsx"},
		"volumes/shop-app/inner": {"x"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entry members = %q\nwant %q", got, want)
	}
}

func TestNestedIgnoresTmpfs(t *testing.T) {
	app := dockerx.Container{
		ID: "a1", Name: "shop-app", Image: "shop/app:1", Running: true,
		Mounts: []dockerx.Mount{
			{Type: "volume", Name: "outer", Destination: "/data"},
			{Type: "tmpfs", Destination: "/data/tmp"},
		},
		Labels: map[string]string{"hortix.job": "shop", "hortix.volumes": "outer"},
	}
	fx := newFixture(t, app)
	tree := map[string][]byte{"a.txt": []byte("a"), "tmp/t": []byte("scratch")}
	fx.f.CopyFromFunc = func(_, p string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(dockerTar(t, filepath.Base(p), tree))), nil
	}
	res, err := fx.runner().Run(context.Background(), fx.job())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	got := entryMembers(t, res.ArchivePath, fx.id)
	for k := range got {
		slices.Sort(got[k])
	}
	want := map[string][]string{"volumes/shop-app/outer": {"a.txt", "tmp/t"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entry members = %q\nwant %q", got, want)
	}
}
