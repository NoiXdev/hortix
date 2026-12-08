//go:build integration

package dockerx_test

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/noixdev/hortix/internal/dockerx"
)

const testImage = "alpine:3.22"

func TestMobyRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	raw, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatalf("docker client: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	if _, err := raw.ImageInspect(ctx, testImage); err != nil {
		resp, perr := raw.ImagePull(ctx, testImage, client.ImagePullOptions{})
		if perr != nil {
			t.Fatalf("pull %s: %v", testImage, perr)
		}
		_, _ = io.Copy(io.Discard, resp)
		_ = resp.Close()
	}

	b := make([]byte, 4)
	_, _ = rand.Read(b)
	name := "hortix-it-" + hex.EncodeToString(b)
	vol := name + "-vol"
	id := runTestContainer(ctx, t, raw, name, vol)

	eng, err := dockerx.NewMoby("")
	if err != nil {
		t.Fatalf("NewMoby: %v", err)
	}

	info, err := eng.Info(ctx)
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.SwarmActive {
		t.Fatal("swarm unexpectedly active")
	}

	cs, err := eng.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	var got *dockerx.Container
	for i := range cs {
		if cs[i].ID == id {
			got = &cs[i]
		}
	}
	if got == nil {
		t.Fatalf("container %s not listed", name)
	}
	if got.Name != name || !got.Running || got.Labels["hortix.job"] != "t" {
		t.Fatalf("unexpected container: %+v", got)
	}
	if len(got.Mounts) != 1 || got.Mounts[0].Type != "volume" || got.Mounts[0].Destination != "/data" || got.Mounts[0].Name != vol {
		t.Fatalf("unexpected mounts: %+v", got.Mounts)
	}
	if got.ComposeProject != "" || got.ComposeService != "" || got.ComposeNumber != 0 {
		t.Fatalf("compose fields should be empty: %+v", got)
	}

	var out strings.Builder
	res, err := eng.Exec(ctx, id, []string{"sh", "-c", `echo hi > /data/a && echo -n err >&2; echo "$HX"; exit 3`}, []string{"HX=v"}, nil, &out)
	if err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if res.ExitCode != 3 || res.Stderr != "err" || out.String() != "v\n" {
		t.Fatalf("Exec result = %+v stdout=%q", res, out.String())
	}

	out.Reset()
	res, err = eng.Exec(ctx, id, []string{"cat"}, nil, strings.NewReader("piped"), &out)
	if err != nil || res.ExitCode != 0 || out.String() != "piped" {
		t.Fatalf("Exec stdin: %+v %v stdout=%q", res, err, out.String())
	}

	if err := eng.Stop(ctx, id, 2*time.Second); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := eng.Stop(ctx, id, 2*time.Second); err != nil {
		t.Fatalf("Stop on stopped: %v", err)
	}

	rc, err := eng.CopyFrom(ctx, id, "/data")
	if err != nil {
		t.Fatalf("CopyFrom: %v", err)
	}
	if !tarHas(t, rc, "data/a") {
		t.Fatal("tar lacks data/a")
	}
	_ = rc.Close()

	if _, err := eng.Exec(ctx, id, []string{"true"}, nil, nil, io.Discard); !errors.Is(err, dockerx.ErrNotRunning) {
		t.Fatalf("Exec on stopped = %v, want ErrNotRunning", err)
	}

	hres, err := eng.RunHelper(ctx, dockerx.HelperSpec{Image: testImage, VolumesFrom: id, Cmd: []string{"cat", "/data/a"}})
	if err != nil || hres.ExitCode != 0 {
		t.Fatalf("RunHelper = %+v, %v", hres, err)
	}
	hres, err = eng.RunHelper(ctx, dockerx.HelperSpec{
		Image: testImage, VolumesFrom: id, Cmd: []string{"sh", "-c", "cat > /data/b; echo oops >&2; exit 4"},
		Stdin: strings.NewReader("payload"),
	})
	if err != nil || hres.ExitCode != 4 || hres.Stderr != "oops\n" {
		t.Fatalf("RunHelper stdin = %+v, %v", hres, err)
	}
	hres, err = eng.RunHelper(ctx, dockerx.HelperSpec{Image: testImage, VolumesFrom: id, Cmd: []string{"sh", "-c", `test "$(cat /data/b)" = payload`}})
	if err != nil || hres.ExitCode != 0 {
		t.Fatalf("payload did not reach /data/b: %+v, %v", hres, err)
	}

	boom := errors.New("source broke")
	if _, err := eng.RunHelper(ctx, dockerx.HelperSpec{
		Image: testImage, VolumesFrom: id, Cmd: []string{"cat"}, Stdin: failingReader("partial", boom),
	}); !errors.Is(err, boom) {
		t.Fatalf("RunHelper with failing stdin = %v, want wrapped source error", err)
	}

	cctx, ccancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer ccancel()
	began := time.Now()
	_, err = eng.RunHelper(cctx, dockerx.HelperSpec{Image: testImage, VolumesFrom: id, Cmd: []string{"sleep", "60"}, Stdin: zeroReader{}})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("RunHelper with blocked stdin and cancelled ctx = %v, want deadline exceeded", err)
	}
	if d := time.Since(began); d > 10*time.Second {
		t.Fatalf("RunHelper took %v after cancel", d)
	}

	if ok, err := eng.ImageExists(ctx, testImage); !ok || err != nil {
		t.Fatalf("ImageExists(%s) = %v, %v; want present", testImage, ok, err)
	}
	if ok, err := eng.ImageExists(ctx, "hortix-no-such-image:0"); ok || err != nil {
		t.Fatalf("ImageExists(missing) = %v, %v; want absent without error", ok, err)
	}
	if _, err := eng.RunHelper(ctx, dockerx.HelperSpec{Image: "hortix-no-such-image:0", VolumesFrom: id}); err == nil ||
		!strings.Contains(err.Error(), "helper image hortix-no-such-image:0 not found locally") {
		t.Fatalf("missing image error = %v", err)
	}

	if err := eng.Start(ctx, id); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := eng.Exec(ctx, id, []string{"cat"}, nil, failingReader("partial", boom), io.Discard); !errors.Is(err, boom) {
		t.Fatalf("Exec with failing stdin = %v, want wrapped source error", err)
	}
	if err := eng.Start(ctx, id); err != nil {
		t.Fatalf("Start on running: %v", err)
	}
}

func runTestContainer(ctx context.Context, t *testing.T, raw *client.Client, name, vol string) string {
	t.Helper()
	t.Cleanup(func() {
		bg, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, _ = raw.ContainerRemove(bg, name, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
		_, _ = raw.VolumeRemove(bg, vol, client.VolumeRemoveOptions{Force: true})
	})
	res, err := raw.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name:   name,
		Config: &container.Config{Image: testImage, Cmd: []string{"sleep", "300"}, Labels: map[string]string{"hortix.job": "t"}},
		HostConfig: &container.HostConfig{
			Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: vol, Target: "/data"}},
		},
	})
	if err != nil {
		t.Fatalf("create container: %v", err)
	}
	if _, err := raw.ContainerStart(ctx, res.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatalf("start container: %v", err)
	}
	return res.ID
}

func tarHas(t *testing.T, r io.Reader, want string) bool {
	t.Helper()
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return false
		}
		if err != nil {
			t.Fatalf("read tar: %v", err)
		}
		if h.Name == want {
			return true
		}
	}
}

// failingReader yields data and then fails with err instead of io.EOF.
func failingReader(data string, err error) io.Reader {
	return io.MultiReader(strings.NewReader(data), errReader{err})
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

// zeroReader never ends and never blocks, so a pump copying it blocks in
// the connection write once the buffers fill.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }
