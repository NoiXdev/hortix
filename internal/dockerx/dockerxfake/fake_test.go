package dockerxfake_test

import (
	"context"
	"errors"
	"io"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
)

func TestFakeRecordsCalls(t *testing.T) {
	ctx := context.Background()
	f := dockerxfake.New(
		dockerx.Container{ID: "a1", Name: "shop-app", Running: true},
		dockerx.Container{ID: "d1", Name: "shop-db", Running: true},
	)
	f.ExecFunc = func(_ string, _, _ []string, _ io.Reader, out io.Writer) (dockerx.ExecResult, error) {
		_, _ = io.WriteString(out, "dump")
		return dockerx.ExecResult{ExitCode: 0}, nil
	}

	var _ dockerx.Engine = f
	if err := f.Stop(ctx, "a1", time.Second); err != nil {
		t.Fatal(err)
	}
	if f.Containers[0].Running {
		t.Fatal("Stop should clear Running")
	}
	if _, err := f.Exec(ctx, "d1", []string{"mysqldump"}, []string{"MYSQL_PWD=x"}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := f.CopyFrom(ctx, "shop-app", "/data"); err != nil {
		t.Fatal(err)
	}
	if err := f.Start(ctx, "shop-app"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.RunHelper(ctx, dockerx.HelperSpec{Image: "alpine", VolumesFrom: "shop-app"}); err != nil {
		t.Fatal(err)
	}

	want := []string{"stop shop-app", "exec shop-db", "copy shop-app /data", "start shop-app", "helper shop-app"}
	if got := f.CallLog(); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if len(f.Execs) != 1 || f.Execs[0].Env[0] != "MYSQL_PWD=x" || f.Execs[0].Cmd[0] != "mysqldump" {
		t.Fatalf("execs = %+v", f.Execs)
	}
	if !f.Containers[0].Running {
		t.Fatal("Start should set Running")
	}
}

func TestFakeExecOnStoppedAndInjectedErrors(t *testing.T) {
	ctx := context.Background()
	f := dockerxfake.New(dockerx.Container{ID: "a1", Name: "shop-app"})
	if _, err := f.Exec(ctx, "a1", []string{"true"}, nil, nil, io.Discard); !errors.Is(err, dockerx.ErrNotRunning) {
		t.Fatalf("exec on stopped = %v", err)
	}
	boom := errors.New("boom")
	f.Err["start"] = boom
	if err := f.Start(ctx, "a1"); !errors.Is(err, boom) {
		t.Fatalf("start = %v", err)
	}
	if f.Containers[0].Running {
		t.Fatal("failed Start must not change state")
	}
	f.EngineInfo.SwarmActive = true
	if info, _ := f.Info(ctx); !info.SwarmActive {
		t.Fatal("SwarmActive not returned")
	}
}

func TestFakeConcurrentUse(t *testing.T) {
	ctx := context.Background()
	f := dockerxfake.New(dockerx.Container{ID: "a1", Name: "app", Running: true, Labels: map[string]string{"k": "v"}})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = f.Stop(ctx, "app", time.Second)
			_ = f.Start(ctx, "app")
			_, _ = f.Exec(ctx, "app", []string{"true"}, nil, nil, io.Discard)
			_, _ = f.RunHelper(ctx, dockerx.HelperSpec{VolumesFrom: "app"})
			_ = f.ExecLog()
			_ = f.HelperLog()
			_ = f.CallLog()
			f.ContainerSnapshot()[0].Labels["k"] = "changed" // a copy, must not race
		}()
	}
	wg.Wait()
	if got := f.ContainerSnapshot()[0].Labels["k"]; got != "v" {
		t.Fatalf("snapshot aliases internal labels: %q", got)
	}
}

func TestFakeImageExists(t *testing.T) {
	ctx := context.Background()
	f := dockerxfake.New()
	if ok, err := f.ImageExists(ctx, "noixdev/hortix:1"); !ok || err != nil {
		t.Fatalf("default image = %v, %v; want present", ok, err)
	}
	f.SetImageMissing("noixdev/hortix:1")
	if ok, err := f.ImageExists(ctx, "noixdev/hortix:1"); ok || err != nil {
		t.Fatalf("missing image = %v, %v; want absent", ok, err)
	}
	if ok, _ := f.ImageExists(ctx, "other:1"); !ok {
		t.Fatal("other image should stay present")
	}
	boom := errors.New("daemon gone")
	f.Err["image"] = boom
	if _, err := f.ImageExists(ctx, "other:1"); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want injected", err)
	}
	if got, want := f.CallLog(), []string{"image noixdev/hortix:1", "image noixdev/hortix:1", "image other:1", "image other:1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %q, want %q", got, want)
	}
}
