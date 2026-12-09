//go:build integration

package target_test

import (
	"context"
	"strings"
	"testing"
)

func TestSFTPListSkipsPartialUploads(t *testing.T) {
	srv := startSFTP(t)
	ctx := context.Background()
	tg := srv.target(t, srv.hostKey)

	// An upload cut by a dropped connection can leave a .partial behind.
	execOut(t, srv.c, "sh", "-c", "mkdir -p "+sftpRoot+"/a1/shop && echo x > "+sftpRoot+"/a1/shop/y.age.partial")
	if err := tg.Put(ctx, "a1/shop/x.age", strings.NewReader("x"), 1); err != nil {
		t.Fatal(err)
	}
	objs, err := tg.List(ctx, "a1/shop")
	if err != nil || len(objs) != 1 || objs[0].Key != "a1/shop/x.age" {
		t.Errorf("list = %+v, %v", objs, err)
	}
}

func TestSFTPSymlinkedRoot(t *testing.T) {
	srv := startSFTP(t)
	ctx := context.Background()
	// The configured path is a link to the real directory, as with a NAS share,
	// and a1 inside it links to another real directory.
	execOut(t, srv.c, "sh", "-c", "mkdir -p /config/data/a1real && ln -s /config/data /config/linked && ln -s a1real /config/data/a1")
	tg := srv.targetAt(t, srv.hostKey, "/config/linked")

	for _, k := range []string{"a1/shop/x.age", "a2/other/y.age"} {
		if err := tg.Put(ctx, k, strings.NewReader("x"), 1); err != nil {
			t.Fatalf("put %s: %v", k, err)
		}
	}
	objs, err := tg.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	// From the root, a1 is a symlink and not followed; its files appear under
	// the real directory's name.
	var keys []string
	for _, o := range objs {
		keys = append(keys, o.Key)
	}
	if got := strings.Join(keys, ","); got != "a1real/shop/x.age,a2/other/y.age" {
		t.Errorf("List(\"\") = %s", got)
	}
	for _, q := range []string{"a1/shop", "a1"} {
		objs, err := tg.List(ctx, q)
		if err != nil || len(objs) != 1 || objs[0].Key != "a1/shop/x.age" {
			t.Errorf("List(%q) = %+v, %v", q, objs, err)
		}
	}
	if objs, err := tg.List(ctx, "a2/other"); err != nil || len(objs) != 1 || objs[0].Key != "a2/other/y.age" {
		t.Errorf("List(a2/other) = %+v, %v", objs, err)
	}
	if err := tg.Delete(ctx, "a1/shop/x.age"); err != nil {
		t.Fatal(err)
	}
	if objs, err := tg.List(ctx, "a1"); err != nil || len(objs) != 0 {
		t.Errorf("after delete: %+v, %v", objs, err)
	}
}
