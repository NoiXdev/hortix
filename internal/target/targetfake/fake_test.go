package targetfake_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/target"
	"github.com/noixdev/hortix/internal/target/targetfake"
)

func TestFake(t *testing.T) {
	ctx := context.Background()
	f := targetfake.New("fake")
	if err := f.Put(ctx, "a/b", strings.NewReader("x"), -1); err != nil {
		t.Fatal(err)
	}
	objs, _ := f.List(ctx, "a/")
	if len(objs) != 1 || objs[0].Key != "a/b" || objs[0].Size != 1 {
		t.Fatalf("list = %+v", objs)
	}
	rc, err := f.Get(ctx, "a/b")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(rc); string(b) != "x" {
		t.Errorf("get = %q", b)
	}
	if _, err := f.Get(ctx, "nope"); !errors.Is(err, target.ErrNotFound) {
		t.Errorf("missing get: %v", err)
	}
	boom := errors.New("boom")
	f.SetErr("delete", boom)
	if err := f.Delete(ctx, "a/b"); !errors.Is(err, boom) {
		t.Errorf("injected: %v", err)
	}
	f.SetErr("delete", nil)
	if err := f.Delete(ctx, "a/b"); err != nil || len(f.Keys()) != 0 {
		t.Errorf("delete: %v %v", err, f.Keys())
	}
	if len(f.Calls()) != 6 {
		t.Errorf("calls = %v", f.Calls())
	}
}

func TestFakeListDirectorySemantics(t *testing.T) {
	ctx := context.Background()
	f := targetfake.New("fake")
	for _, k := range []string{"a1/shop/x", "a1/shopping/x"} {
		_ = f.Put(ctx, k, strings.NewReader("x"), 1)
	}
	for _, prefix := range []string{"a1/shop", "a1/shop/"} {
		objs, _ := f.List(ctx, prefix)
		if len(objs) != 1 || objs[0].Key != "a1/shop/x" {
			t.Errorf("List(%q) = %+v", prefix, objs)
		}
	}
	if objs, _ := f.List(ctx, ""); len(objs) != 2 {
		t.Errorf("List(\"\") = %+v", objs)
	}
}
