//go:build integration

package target_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/wait"
	"golang.org/x/crypto/ssh"

	"github.com/noixdev/hortix/internal/target"
)

// sftpImage is OpenSSH on Alpine with the internal-sftp subsystem; it makes
// RSA, ECDSA and ED25519 host keys at first start.
const sftpImage = "linuxserver/openssh-server:10.3_p1-r2-ls246"

const (
	sftpUser = "hortix"
	// sftpRoot is the configured remote path: below the user's home (/config).
	sftpRoot = "/config/backups"
)

type sftpServer struct {
	c          testcontainers.Container
	host       string
	port       int
	privateKey string
	hostKey    string // SHA256 fingerprint of the server's ED25519 host key
	// hostKeys maps every host key family the server has to its fingerprint.
	hostKeys map[string]string
}

func startSFTP(t *testing.T) *sftpServer {
	t.Helper()
	ctx := context.Background()
	key, signer := newSSHKey(t)
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        sftpImage,
			ExposedPorts: []string{"2222/tcp"},
			Env: map[string]string{
				"PUID":            "1000",
				"PGID":            "1000",
				"USER_NAME":       sftpUser,
				"PUBLIC_KEY":      strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))),
				"PASSWORD_ACCESS": "false",
			},
			WaitingFor: wait.ForAll(
				wait.ForLog("[ls.io-init] done."),
				wait.ForListeningPort("2222/tcp"),
			).WithDeadline(2 * time.Minute),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start sftp server: %v", err)
	}
	t.Cleanup(func() { _ = testcontainers.TerminateContainer(c) })

	host, err := c.Host(ctx)
	if err != nil {
		t.Fatalf("host: %v", err)
	}
	mapped, err := c.MappedPort(ctx, "2222/tcp")
	if err != nil {
		t.Fatalf("port: %v", err)
	}
	port, err := strconv.Atoi(mapped.Port())
	if err != nil {
		t.Fatalf("port %q: %v", mapped.Port(), err)
	}
	// The way an operator gets the fingerprint: ssh-keygen -lf on the host
	// key (or ssh-keyscan | ssh-keygen -lf -), usually the ED25519 line.
	keys := map[string]string{}
	for _, fam := range []string{"ed25519", "ecdsa", "rsa"} {
		out := execOut(t, c, "ssh-keygen", "-lf", "/config/ssh_host_keys/ssh_host_"+fam+"_key.pub")
		fields := strings.Fields(out)
		if len(fields) < 2 || !strings.HasPrefix(fields[1], "SHA256:") {
			t.Fatalf("ssh-keygen -lf output %q", out)
		}
		keys[fam] = fields[1]
	}
	return &sftpServer{c: c, host: host, port: port, privateKey: key, hostKey: keys["ed25519"], hostKeys: keys}
}

// execOut runs cmd in the container as the SFTP user (so files it creates
// stay writable over SFTP) and returns its output; it fails the test on a
// non-zero exit.
func execOut(t *testing.T, c testcontainers.Container, cmd ...string) string {
	t.Helper()
	code, r, err := c.Exec(context.Background(), cmd, tcexec.Multiplexed(), tcexec.WithUser("1000:1000"))
	if err != nil {
		t.Fatalf("exec %v: %v", cmd, err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("exec %v: read output: %v", cmd, err)
	}
	if code != 0 {
		t.Fatalf("exec %v: exit %d: %s", cmd, code, b)
	}
	return string(b)
}

func (s *sftpServer) target(t *testing.T, hostKey string) target.Target {
	t.Helper()
	return s.targetAt(t, hostKey, sftpRoot)
}

func (s *sftpServer) targetAt(t *testing.T, hostKey, root string) target.Target {
	t.Helper()
	tg, err := target.NewSFTP(target.SFTPConfig{
		Name: "nas", Host: s.host, Port: s.port, User: sftpUser, Path: root,
		PrivateKey: s.privateKey, HostKey: hostKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	return tg
}

// remoteFiles lists every regular file below sftpRoot, as the server sees it.
func (s *sftpServer) remoteFiles(t *testing.T) []string {
	t.Helper()
	out := execOut(t, s.c, "sh", "-c", "test ! -d "+sftpRoot+" || find "+sftpRoot+" -type f")
	return strings.Fields(out)
}

func TestSFTP(t *testing.T) {
	srv := startSFTP(t)
	ctx := context.Background()
	tg := srv.target(t, srv.hostKey)
	if tg.Name() != "nas" {
		t.Errorf("Name = %q", tg.Name())
	}

	if objs, err := tg.List(ctx, ""); err != nil || len(objs) != 0 {
		t.Fatalf("list before any put = %+v, %v", objs, err)
	}

	for _, k := range []string{"a1/shop/b.age", "a1/shop/a.age", "a2/other/c.age", "a1/shopping/x.age"} {
		body := "data-" + k
		if err := tg.Put(ctx, k, strings.NewReader(body), int64(len(body))); err != nil {
			t.Fatalf("put %s: %v", k, err)
		}
	}

	for _, q := range []string{"a1/shop", "a1/shop/"} {
		objs, err := tg.List(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(objs) != 2 || objs[0].Key != "a1/shop/a.age" || objs[1].Key != "a1/shop/b.age" {
			t.Fatalf("List(%q) = %+v", q, objs)
		}
		if objs[0].Size != int64(len("data-a1/shop/a.age")) || objs[0].ModTime.IsZero() {
			t.Errorf("info = %+v", objs[0])
		}
	}
	all, err := tg.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, o := range all {
		keys = append(keys, o.Key)
	}
	if got := strings.Join(keys, ","); got != "a1/shop/a.age,a1/shop/b.age,a1/shopping/x.age,a2/other/c.age" {
		t.Errorf("List(\"\") = %s", got)
	}
	if objs, err := tg.List(ctx, "a9/none"); err != nil || len(objs) != 0 {
		t.Errorf("List(missing dir) = %+v, %v", objs, err)
	}

	rc, err := tg.Get(ctx, "a1/shop/a.age")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(b) != "data-a1/shop/a.age" {
		t.Errorf("get = %q", b)
	}

	if _, err := tg.Get(ctx, "a1/shop/missing"); !errors.Is(err, target.ErrNotFound) {
		t.Errorf("get missing: %v", err)
	}

	// Overwriting an existing key replaces it.
	if err := tg.Put(ctx, "a1/shop/a.age", strings.NewReader("v2"), 2); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	rc, err = tg.Get(ctx, "a1/shop/a.age")
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(rc)
	_ = rc.Close()
	if string(b) != "v2" {
		t.Errorf("get after overwrite = %q", b)
	}

	if err := tg.Delete(ctx, "a1/shop/a.age"); err != nil {
		t.Fatal(err)
	}
	if err := tg.Delete(ctx, "a1/shop/a.age"); err != nil {
		t.Errorf("delete missing: %v", err)
	}
	objs, _ := tg.List(ctx, "a1/shop/")
	if len(objs) != 1 {
		t.Errorf("after delete: %+v", objs)
	}

	// A streamed upload of unknown size, larger than one SFTP packet.
	const size = 3<<20 + 12345
	want := sha256.New()
	_, _ = io.Copy(want, &patternReader{n: size})
	if err := tg.Put(ctx, "a1/shop/big.age", &patternReader{n: size}, -1); err != nil {
		t.Fatalf("put -1: %v", err)
	}
	rc, err = tg.Get(ctx, "a1/shop/big.age")
	if err != nil {
		t.Fatal(err)
	}
	got := sha256.New()
	if _, err := io.Copy(got, rc); err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	if !bytes.Equal(got.Sum(nil), want.Sum(nil)) {
		t.Error("downloaded content differs from uploaded content")
	}

	for _, f := range srv.remoteFiles(t) {
		if strings.HasSuffix(f, ".partial") {
			t.Errorf("leftover partial file %s", f)
		}
	}
}

var errReaderBroke = errors.New("reader broke")

// failingReader yields n bytes, then fails.
type failingReader struct{ n, pos int64 }

func (r *failingReader) Read(p []byte) (int, error) {
	if r.pos >= r.n {
		return 0, errReaderBroke
	}
	if rem := r.n - r.pos; int64(len(p)) > rem {
		p = p[:rem]
	}
	for i := range p {
		p[i] = 'x'
	}
	r.pos += int64(len(p))
	return len(p), nil
}

func TestSFTPInterruptedPutLeavesNoArchive(t *testing.T) {
	srv := startSFTP(t)
	ctx := context.Background()
	tg := srv.target(t, srv.hostKey)

	err := tg.Put(ctx, "a1/shop/x.age", &failingReader{n: 1 << 20}, -1)
	if !errors.Is(err, errReaderBroke) {
		t.Fatalf("put = %v, want the reader's error", err)
	}
	if _, err := tg.Get(ctx, "a1/shop/x.age"); !errors.Is(err, target.ErrNotFound) {
		t.Errorf("get after interrupted put: %v", err)
	}
	if objs, err := tg.List(ctx, ""); err != nil || len(objs) != 0 {
		t.Errorf("list after interrupted put = %+v, %v", objs, err)
	}
	if files := srv.remoteFiles(t); len(files) != 0 {
		t.Errorf("files on the server after an interrupted put: %v", files)
	}
}

// cancelingReader yields n bytes, then cancels its context and keeps yielding
// data (up to limit), so the upload fails only because the connection is cut,
// as when an agent shuts down mid-transfer.
type cancelingReader struct {
	n, limit, pos int64
	cancel        context.CancelFunc
}

func (r *cancelingReader) Read(p []byte) (int, error) {
	if r.pos >= r.limit {
		return 0, io.EOF
	}
	if r.pos >= r.n {
		r.cancel()
	}
	if rem := r.limit - r.pos; int64(len(p)) > rem {
		p = p[:rem]
	}
	for i := range p {
		p[i] = 'x'
	}
	r.pos += int64(len(p))
	return len(p), nil
}

func TestSFTPCanceledPutLeavesNoArchive(t *testing.T) {
	srv := startSFTP(t)
	tg := srv.target(t, srv.hostKey)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := tg.Put(ctx, "a1/shop/x.age", &cancelingReader{n: 1 << 20, limit: 1 << 30, cancel: cancel}, -1)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("put = %v, want context.Canceled", err)
	}
	// The connection is gone, so the .partial may remain; the final name must not exist.
	for _, f := range srv.remoteFiles(t) {
		if strings.HasSuffix(f, "/a1/shop/x.age") {
			t.Errorf("archive under its final name after a canceled put: %s", f)
		}
	}
	bg := context.Background()
	if _, err := tg.Get(bg, "a1/shop/x.age"); !errors.Is(err, target.ErrNotFound) {
		t.Errorf("get after canceled put: %v", err)
	}
	if objs, err := tg.List(bg, ""); err != nil || len(objs) != 0 {
		t.Errorf("list after canceled put = %+v, %v", objs, err)
	}
}
