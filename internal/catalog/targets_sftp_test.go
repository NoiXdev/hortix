package catalog

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/config"
)

const (
	sftpHostKey      = "SHA256:uNiVztksCsDhcc0u9e8BujQXVUpKZIDTMczCvj3tD2s"
	targetPrivateKey = `SELECT private_key_sealed FROM targets WHERE id = ?`
	targetBlobs      = `SELECT length(access_key_sealed), length(secret_key_sealed), length(private_key_sealed) FROM targets WHERE id = ?`
)

func sftpTarget(name string) Target {
	return Target{Name: name, Type: "sftp", SFTP: SFTPSettings{
		Host: "backup.example.com", Port: 23, User: "u123", Path: "/backups", HostKey: sftpHostKey,
		PrivateKey: "PK-" + name,
	}}
}

// blobLengths returns the lengths of a target's sealed access key, secret key
// and private key.
func (f *fixture) blobLengths(t *testing.T, id string) [3]int {
	t.Helper()
	var n [3]int
	if err := f.db.QueryRow(targetBlobs, id).Scan(&n[0], &n[1], &n[2]); err != nil {
		t.Fatalf("read blobs: %v", err)
	}
	return n
}

func TestCatalogSFTPTargetRoundTrip(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)

	in := sftpTarget("box")
	// An S3 block sent along with an SFTP target is not stored.
	in.S3 = S3Settings{Bucket: "stray", AccessKey: "AK-stray", SecretKey: "SK-stray"}
	created, err := f.cat.CreateTarget(ctx, in)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	want := sftpTarget("box")
	want.ID = created.ID
	want.SFTP.PrivateKey = ""
	want.HasPrivateKey = true
	want.CreatedAt, want.UpdatedAt = f.clk.now(), f.clk.now()
	if created != want {
		t.Fatalf("created = %+v, want %+v", created, want)
	}
	if got := f.target(t, created.ID); got != want {
		t.Fatalf("get = %+v, want %+v", got, want)
	}
	if s := f.secret(t, targetPrivateKey, created.ID, "target:"+created.ID+":private_key"); s != "PK-box" {
		t.Fatalf("private key = %q", s)
	}
	if n := f.blobLengths(t, created.ID); n[0] != 0 || n[1] != 0 || n[2] == 0 {
		t.Fatalf("blob lengths = %v, want empty S3 secrets and a sealed private key", n)
	}

	// An update with an empty key keeps the stored one.
	f.clk.advance(time.Minute)
	upd := created
	upd.SFTP.Port, upd.SFTP.Path = 0, "/srv/backups"
	got, err := f.cat.UpdateTarget(ctx, upd)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if got.SFTP.Port != 0 || got.SFTP.Path != "/srv/backups" || !got.HasPrivateKey || got.SFTP.PrivateKey != "" {
		t.Fatalf("updated = %+v", got)
	}
	if s := f.secret(t, targetPrivateKey, created.ID, "target:"+created.ID+":private_key"); s != "PK-box" {
		t.Fatalf("private key after update = %q, want kept", s)
	}

	// A new key replaces it.
	upd.SFTP.PrivateKey = "PK-new"
	if _, err := f.cat.UpdateTarget(ctx, upd); err != nil {
		t.Fatalf("update key: %v", err)
	}
	if s := f.secret(t, targetPrivateKey, created.ID, "target:"+created.ID+":private_key"); s != "PK-new" {
		t.Fatalf("private key = %q, want PK-new", s)
	}

	// The type cannot change, in either direction; the error names the field.
	toS3 := s3Target("box")
	toS3.ID = created.ID
	if _, err := f.cat.UpdateTarget(ctx, toS3); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "type: cannot change") {
		t.Fatalf("type change: err = %v, want ErrInvalid with \"type: cannot change\"", err)
	}
	s3 := f.createTarget(t, "s3")
	toSFTP := sftpTarget("s3")
	toSFTP.ID = s3.ID
	if _, err := f.cat.UpdateTarget(ctx, toSFTP); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "type: cannot change") {
		t.Fatalf("type change: err = %v, want ErrInvalid with \"type: cannot change\"", err)
	}

	// An empty type keeps the current one.
	keep := upd
	keep.Type = ""
	keep.SFTP.PrivateKey = ""
	if kept, err := f.cat.UpdateTarget(ctx, keep); err != nil || kept.Type != "sftp" || !kept.HasPrivateKey {
		t.Fatalf("update without type = %+v, %v; want the sftp type kept", kept, err)
	}
	if n := f.blobLengths(t, s3.ID); n[0] == 0 || n[1] == 0 || n[2] != 0 {
		t.Fatalf("S3 blob lengths = %v, want sealed S3 secrets and no private key", n)
	}

	// A duplicate reseals the key under the new id.
	dup, err := f.cat.DuplicateTarget(ctx, created.ID, "box-copy")
	if err != nil {
		t.Fatalf("duplicate: %v", err)
	}
	if dup.Type != "sftp" || dup.SFTP.Host != "backup.example.com" || !dup.HasPrivateKey || dup.HasAccessKey {
		t.Fatalf("duplicate = %+v", dup)
	}
	if s := f.secret(t, targetPrivateKey, dup.ID, "target:"+dup.ID+":private_key"); s != "PK-new" {
		t.Fatalf("duplicate private key = %q", s)
	}

	// Validation errors never carry the key.
	bad := sftpTarget("bad")
	bad.SFTP.HostKey = "nope"
	if _, err := f.cat.CreateTarget(ctx, bad); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "PK-") {
		t.Fatalf("create bad: err = %v", err)
	}
}

// sftpFile is baseFile plus a managed SFTP target "box".
func sftpFile(key string) config.File {
	return fileWith(func(f *config.File) {
		f.Targets = append(f.Targets, config.Target{ID: "box", Name: "Box", Type: "sftp", SFTP: &config.SFTP{
			Host: "backup.example.com", Port: 23, User: "u123", Path: "/backups", PrivateKey: key, HostKey: sftpHostKey,
		}})
	})
}

func TestReconcileSFTPTarget(t *testing.T) {
	f := newFixture(t)
	f.reconcile(t, sftpFile("file-pk-1"))

	want := Target{ID: "box", Name: "Box", Type: "sftp", SFTP: SFTPSettings{
		Host: "backup.example.com", Port: 23, User: "u123", Path: "/backups", HostKey: sftpHostKey,
	}, Managed: true, HasPrivateKey: true, CreatedAt: f.clk.now(), UpdatedAt: f.clk.now()}
	if got := f.target(t, "box"); got != want {
		t.Fatalf("target = %+v, want %+v", got, want)
	}
	if s := f.secret(t, targetPrivateKey, "box", "target:box:private_key"); s != "file-pk-1" {
		t.Fatalf("private key = %q", s)
	}
	if n := f.blobLengths(t, "box"); n[0] != 0 || n[1] != 0 {
		t.Fatalf("blob lengths = %v, want empty S3 secrets", n)
	}

	// The same file changes nothing.
	f.clk.advance(time.Minute)
	var sealedBefore []byte
	if err := f.db.QueryRow(targetPrivateKey, "box").Scan(&sealedBefore); err != nil {
		t.Fatal(err)
	}
	f.reconcile(t, sftpFile("file-pk-1"))
	if got := f.target(t, "box"); !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("unchanged file touched the target: %+v", got)
	}
	var sealedAfter []byte
	if err := f.db.QueryRow(targetPrivateKey, "box").Scan(&sealedAfter); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sealedAfter, sealedBefore) {
		t.Fatal("unchanged file resealed the private key")
	}

	// A new key file content reseals the key.
	f.reconcile(t, sftpFile("file-pk-2"))
	if s := f.secret(t, targetPrivateKey, "box", "target:box:private_key"); s != "file-pk-2" {
		t.Fatalf("private key after change = %q, want file-pk-2", s)
	}
	if got := f.target(t, "box"); !got.UpdatedAt.Equal(f.clk.now()) {
		t.Fatalf("changed key did not update the target: %+v", got)
	}

	// The file is authoritative: it may switch a managed target's type, and
	// the secrets of the old type are dropped, with a warning.
	warns := f.reconcile(t, fileWith(func(file *config.File) {
		file.Targets = append(file.Targets, config.Target{ID: "box", Name: "Box", Type: "s3",
			S3: &config.S3{Bucket: "b", AccessKey: "box-ak", SecretKey: "box-sk"}})
	}))
	wantWarn := "target box changed type from sftp to s3; archives on the old storage are no longer managed"
	if !reflect.DeepEqual(warns, []string{wantWarn}) {
		t.Fatalf("warnings = %q, want [%q]", warns, wantWarn)
	}
	got := f.target(t, "box")
	if got.Type != "s3" || got.S3.Bucket != "b" || got.SFTP != (SFTPSettings{}) || got.HasPrivateKey || !got.HasSecretKey {
		t.Fatalf("after type switch = %+v", got)
	}
	if n := f.blobLengths(t, "box"); n[2] != 0 {
		t.Fatalf("blob lengths = %v, want the private key dropped", n)
	}
	warns = f.reconcile(t, sftpFile("file-pk-3"))
	wantWarn = "target box changed type from s3 to sftp; archives on the old storage are no longer managed"
	if !reflect.DeepEqual(warns, []string{wantWarn}) {
		t.Fatalf("warnings = %q, want [%q]", warns, wantWarn)
	}
	got = f.target(t, "box")
	if got.Type != "sftp" || got.S3 != (S3Settings{}) || got.HasAccessKey || got.HasSecretKey || !got.HasPrivateKey {
		t.Fatalf("after switching back = %+v", got)
	}
}

func TestEffectiveCarriesSFTP(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.reconcile(t, fileWith(func(file *config.File) {
		file.Targets[0] = config.Target{ID: "main", Name: "Main", Type: "sftp", SFTP: &config.SFTP{
			Host: "backup.example.com", Port: 23, User: "u123", Path: "/backups", PrivateKey: "file-pk", HostKey: sftpHostKey,
		}}
	}))
	ep, err := f.cat.Effective(ctx, f.addAgent(t, "web"), []string{"age1a"}, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []*agentpb.TargetSpec{{Id: "main", Name: "Main", Type: "sftp", Sftp: &agentpb.SFTPSpec{
		Host: "backup.example.com", Port: 23, User: "u123", Path: "/backups", PrivateKey: "file-pk", HostKey: sftpHostKey,
	}}}
	if len(ep.GetTargets()) != 1 || !proto.Equal(ep.GetTargets()[0], want[0]) {
		t.Fatalf("targets = %v, want %v", ep.GetTargets(), want)
	}
}
