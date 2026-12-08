//go:build integration

package extract_test

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/noixdev/hortix/internal/dockerx"
)

const (
	helperImage = "hortix:dev"
	appImage    = "alpine:3.22"
)

// TestHelperExtractKeepsNestedVolume reproduces the nested-mount data loss:
// two local named volumes share a device, so only the mount table tells the
// helper that /data/cache belongs to another volume.
func TestHelperExtractKeepsNestedVolume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	raw, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatalf("docker client: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	if _, err := raw.ImageInspect(ctx, helperImage); err != nil {
		t.Skipf("image %s not found (run `make image` first): %v", helperImage, err)
	}
	pull(ctx, t, raw, appImage)

	b := make([]byte, 4)
	_, _ = rand.Read(b)
	name := "hortix-it-extract-" + hex.EncodeToString(b)
	outer, inner := name+"-outer", name+"-inner"
	t.Cleanup(func() {
		bg, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, _ = raw.ContainerRemove(bg, name, client.ContainerRemoveOptions{Force: true})
		_, _ = raw.VolumeRemove(bg, outer, client.VolumeRemoveOptions{Force: true})
		_, _ = raw.VolumeRemove(bg, inner, client.VolumeRemoveOptions{Force: true})
	})
	created, err := raw.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name:   name,
		Config: &container.Config{Image: appImage, Cmd: []string{"sleep", "300"}},
		HostConfig: &container.HostConfig{Mounts: []mount.Mount{
			{Type: mount.TypeVolume, Source: outer, Target: "/data"},
			{Type: mount.TypeVolume, Source: inner, Target: "/data/cache"},
		}},
	})
	if err != nil {
		t.Fatalf("create container: %v", err)
	}
	if _, err := raw.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatalf("start container: %v", err)
	}

	eng, err := dockerx.NewMoby("")
	if err != nil {
		t.Fatal(err)
	}
	sh := func(script string) (int, string) {
		t.Helper()
		var out bytes.Buffer
		res, err := eng.Exec(ctx, created.ID, []string{"sh", "-c", script}, nil, nil, &out)
		if err != nil {
			t.Fatalf("exec %q: %v", script, err)
		}
		return res.ExitCode, strings.TrimSpace(out.String())
	}
	if code, _ := sh("echo precious > /data/cache/precious && echo old > /data/old"); code != 0 {
		t.Fatal("setup failed")
	}

	res, err := eng.RunHelper(ctx, dockerx.HelperSpec{
		Image:       helperImage,
		VolumesFrom: created.ID,
		Cmd:         []string{"/usr/local/bin/hortix", "helper", "extract", "--dest", "/data", "--clean"},
		Stdin:       tarOf(t, map[string]string{"new.txt": "new", "cache/from-parent": "x"}),
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("helper extract = %+v, %v", res, err)
	}

	if _, got := sh("cat /data/cache/precious"); got != "precious" {
		t.Errorf("nested volume file = %q, want precious", got)
	}
	if code, _ := sh("test -e /data/cache/from-parent"); code == 0 {
		t.Error("entry below the nested mount was written into it")
	}
	if code, _ := sh("test -e /data/old"); code == 0 {
		t.Error("--clean kept /data/old")
	}
	if _, got := sh("cat /data/new.txt"); got != "new" {
		t.Errorf("new.txt = %q, want new", got)
	}
}

func pull(ctx context.Context, t *testing.T, raw *client.Client, ref string) {
	t.Helper()
	if _, err := raw.ImageInspect(ctx, ref); err == nil {
		return
	}
	resp, err := raw.ImagePull(ctx, ref, client.ImagePullOptions{})
	if err != nil {
		t.Fatalf("pull %s: %v", ref, err)
	}
	_, _ = io.Copy(io.Discard, resp)
	_ = resp.Close()
}

func tarOf(t *testing.T, files map[string]string) io.Reader {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}
