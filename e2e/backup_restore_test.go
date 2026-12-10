//go:build e2e

// Package e2e runs the hortix binary against a real Docker daemon: a backup
// of a labeled MariaDB, PostgreSQL and file volume to MinIO, followed by a
// restore. Build the helper image first with `make image`.
package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/noixdev/hortix/internal/dockerx"
)

const (
	helperImage = "hortix:dev"
	// minio/minio is no longer published on Docker Hub; the Bitnami legacy
	// image still is and runs an unmodified MinIO server.
	minioImage = "bitnamilegacy/minio:2025.7.23-debian-12-r5"
	minioUser  = "hortixaccess"
	minioPass  = "hortixsecret-123"
	bucket     = "hortix-e2e"
	dbPassword = "e2e-db-password"
	agentID    = "e2e-agent"
)

func randHex(t *testing.T) string {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// cli runs the host-built hortix binary with the given environment.
type cli struct {
	t   *testing.T
	bin string
	env []string
}

func (c *cli) run(args ...string) (string, error) {
	c.t.Helper()
	cmd := exec.Command(c.bin, args...) //nolint:gosec // test binary built by this test
	cmd.Env = append(os.Environ(), c.env...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if err != nil {
		return out.String(), fmt.Errorf("hortix %v: %w\nstdout: %s\nstderr: %s", args, err, out.String(), errOut.String())
	}
	return out.String(), nil
}

func (c *cli) mustRun(args ...string) string {
	c.t.Helper()
	out, err := c.run(args...)
	if err != nil {
		c.t.Fatal(err)
	}
	return out
}

func buildBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "hortix")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/hortix")
	cmd.Dir = ".."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func requireHelperImage(t *testing.T) {
	t.Helper()
	if out, err := exec.Command("docker", "image", "inspect", helperImage).CombinedOutput(); err != nil {
		t.Skipf("image %s not found (run `make image` first): %v\n%s", helperImage, err, out)
	}
}

// minioStartedLog is the log line of MinIO's final start (see startMinio).
// The wait library's deadline error does not name the strategy that timed
// out, so a failed start says what it waited for.
const minioStartedLog = "** Starting MinIO **"

// startMinio starts MinIO with the bucket created; opts customize the
// container (for example its network). The Bitnami image first runs MinIO
// for its setup, which already answers the health check, then stops and
// restarts it: the wait is for the final start, or a fast test meets
// "connection refused" in between.
func startMinio(t *testing.T, ctx context.Context, opts ...testcontainers.ContainerCustomizer) (endpoint string, client *minio.Client) {
	t.Helper()
	ctr, err := testcontainers.Run(ctx, minioImage, append([]testcontainers.ContainerCustomizer{
		testcontainers.WithExposedPorts("9000/tcp"),
		testcontainers.WithEnv(map[string]string{"MINIO_ROOT_USER": minioUser, "MINIO_ROOT_PASSWORD": minioPass}),
		testcontainers.WithWaitStrategy(wait.ForAll(
			wait.ForLog(minioStartedLog),
			wait.ForHTTP("/minio/health/ready").WithPort("9000/tcp"),
		).WithDeadline(2 * time.Minute)),
	}, opts...)...)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start minio (waiting up to 2m for the %q log line and /minio/health/ready): %v", minioStartedLog, err)
	}
	endpoint, err = ctr.PortEndpoint(ctx, "9000/tcp", "")
	if err != nil {
		t.Fatal(err)
	}
	client, err = minio.New(endpoint, &minio.Options{Creds: credentials.NewStaticV4(minioUser, minioPass, "")})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
		t.Fatalf("make bucket: %v", err)
	}
	return endpoint, client
}

// stack is the labeled application: two databases and a volume-backed app.
// The app mounts its labeled volume at /data, a second labeled volume nested
// at /data/cache and an unlabeled volume at /etc/app holding the single-file
// path /etc/app/app.conf; /data/tmp is excluded from backups.
type stack struct {
	t                    *testing.T
	ctx                  context.Context
	eng                  dockerx.Engine
	maria, pg, app       string // container IDs
	volume, inner, confs string
}

func (s *stack) exec(id string, env []string, cmd ...string) string {
	s.t.Helper()
	var out bytes.Buffer
	res, err := s.eng.Exec(s.ctx, id, cmd, env, nil, &out)
	if err != nil || res.ExitCode != 0 {
		s.t.Fatalf("exec %v: %v exit=%d %s", cmd, err, res.ExitCode, res.Stderr)
	}
	return strings.TrimSpace(out.String())
}

func (s *stack) mariaSQL(stmt string) string {
	return s.exec(s.maria, []string{"MYSQL_PWD=" + dbPassword}, "mariadb", "-uroot", "-N", "-B", "-D", "shop", "-e", stmt)
}

func (s *stack) pgSQL(stmt string) string {
	return s.exec(s.pg, []string{"PGPASSWORD=" + dbPassword}, "psql", "-U", "postgres", "-d", "shop", "-At", "-c", stmt)
}

// sh runs a shell script in the app container and returns its output.
func (s *stack) sh(script string) string {
	return s.exec(s.app, nil, "sh", "-c", script)
}

func (s *stack) cat(path string) string {
	return s.exec(s.app, nil, "cat", path)
}

func startStack(t *testing.T, ctx context.Context) *stack {
	t.Helper()
	eng, err := dockerx.NewMoby("")
	if err != nil {
		t.Fatalf("connect to docker: %v", err)
	}
	suffix := randHex(t)
	s := &stack{t: t, ctx: ctx, eng: eng, volume: "e2e-uploads-" + suffix, inner: "e2e-cache-" + suffix, confs: "e2e-conf-" + suffix}

	maria, err := testcontainers.Run(ctx, "mariadb:11",
		testcontainers.WithEnv(map[string]string{"MYSQL_ROOT_PASSWORD": dbPassword}),
		testcontainers.WithLabels(map[string]string{"hortix.job": "e2e", "hortix.db": "mysql", "hortix.db.databases": "shop"}),
		testcontainers.WithWaitStrategy(wait.ForLog(`port: 3306\s`).AsRegexp().WithStartupTimeout(3*time.Minute)),
	)
	testcontainers.CleanupContainer(t, maria)
	if err != nil {
		t.Fatalf("start mariadb: %v", err)
	}
	pg, err := testcontainers.Run(ctx, "postgres:17",
		testcontainers.WithEnv(map[string]string{"POSTGRES_PASSWORD": dbPassword}),
		testcontainers.WithLabels(map[string]string{"hortix.job": "e2e", "hortix.db": "postgres", "hortix.db.databases": "shop"}),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(3*time.Minute)),
	)
	testcontainers.CleanupContainer(t, pg)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	app, err := testcontainers.Run(ctx, "alpine:3.22",
		testcontainers.WithCmd("sleep", "3600"),
		testcontainers.WithMounts(
			testcontainers.VolumeMount(s.volume, "/data"),
			testcontainers.VolumeMount(s.inner, "/data/cache"),
			testcontainers.VolumeMount(s.confs, "/etc/app"),
		),
		testcontainers.WithLabels(map[string]string{
			"hortix.job": "e2e", "hortix.volumes": s.volume + "," + s.inner, "hortix.paths": "/etc/app/app.conf",
			"hortix.exclude": "tmp", "hortix.stop": "true",
		}),
	)
	testcontainers.CleanupContainer(t, app)
	if err != nil {
		t.Fatalf("start app: %v", err)
	}
	s.maria, s.pg, s.app = maria.GetContainerID(), pg.GetContainerID(), app.GetContainerID()
	t.Cleanup(func() {
		_ = exec.Command("docker", "volume", "rm", "-f", s.volume, s.inner, s.confs).Run() //nolint:gosec // volume names are generated here
	})

	s.exec(s.pg, []string{"PGPASSWORD=" + dbPassword}, "psql", "-U", "postgres", "-At", "-c", "CREATE DATABASE shop")
	s.exec(s.maria, []string{"MYSQL_PWD=" + dbPassword}, "mariadb", "-uroot", "-e", "CREATE DATABASE shop")
	s.mariaSQL("CREATE TABLE items (id INT PRIMARY KEY, name VARCHAR(20)); INSERT INTO items VALUES (1, 'maria-original')")
	s.pgSQL("CREATE TABLE items (id INT PRIMARY KEY, name VARCHAR(20)); INSERT INTO items VALUES (1, 'pg-original')")
	s.sh("echo original > /data/note.txt && echo inner-original > /data/cache/inner.txt && echo conf-original > /etc/app/app.conf")
	return s
}

var archiveKeyRe = regexp.MustCompile(`\S+\.tar\.zst\.age`)

// listKeys returns the keys of the given KIND (backup or pre-restore) from
// `hortix archive list`.
func listKeys(c *cli, kind string) []string {
	var keys []string
	for line := range strings.SplitSeq(c.mustRun("archive", "list", "--job", "e2e"), "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && f[1] == kind {
			keys = append(keys, archiveKeyRe.FindString(line))
		}
	}
	return keys
}

func TestBackupRestoreRoundTrip(t *testing.T) {
	requireHelperImage(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	bin := buildBinary(t)
	endpoint, mc := startMinio(t, ctx)
	s := startStack(t, ctx)

	prefix := "e2e-" + randHex(t)
	c := &cli{t: t, bin: bin, env: []string{
		"HORTIX_DATA_DIR=" + t.TempDir(),
		"HORTIX_AGENT_ID=" + agentID,
		"HORTIX_HELPER_IMAGE=" + helperImage,
		"HORTIX_S3_ENDPOINT=" + endpoint,
		"HORTIX_S3_BUCKET=" + bucket,
		"HORTIX_S3_PREFIX=" + prefix,
		"HORTIX_S3_ACCESS_KEY=" + minioUser,
		"HORTIX_S3_SECRET_KEY=" + minioPass,
		"HORTIX_S3_PATH_STYLE=true",
		"HORTIX_S3_INSECURE=true",
	}}

	identity := filepath.Join(t.TempDir(), "key.txt")
	recipient := strings.TrimSpace(c.mustRun("keygen", "--out", identity))

	if out := c.mustRun("discover"); !strings.Contains(out, "e2e") || strings.Contains(out, "problem:") {
		t.Fatalf("discover output:\n%s", out)
	}

	out := c.mustRun("backup", "--job", "e2e", "--recipient", recipient)
	if !strings.Contains(out, "e2e: ok ") {
		t.Fatalf("backup output: %s", out)
	}
	keys := listKeys(c, "backup")
	if len(keys) != 1 {
		t.Fatalf("archive list shows %v, want one backup", keys)
	}
	inspect := c.mustRun("archive", "inspect", keys[0], "--identity", identity)
	for _, kind := range []string{"db", "db-globals", "volume", "path"} {
		found := false
		for line := range strings.SplitSeq(inspect, "\n") {
			if f := strings.Fields(line); len(f) > 0 && f[0] == kind {
				found = true
			}
		}
		if !found {
			t.Errorf("inspect output has no %q entry:\n%s", kind, inspect)
		}
	}

	// Mutate everything the backup covers.
	s.mariaSQL("UPDATE items SET name = 'maria-changed'; INSERT INTO items VALUES (2, 'maria-extra')")
	s.pgSQL("UPDATE items SET name = 'pg-changed'; INSERT INTO items VALUES (2, 'pg-extra')")
	s.sh("echo changed > /data/note.txt && echo inner-changed > /data/cache/inner.txt && echo conf-changed > /etc/app/app.conf")
	// Excluded from backups: must survive the restore. A stray file must not.
	s.sh("mkdir -p /data/tmp && echo kept > /data/tmp/keep.txt && echo stray > /data/stray.txt")

	c.mustRun("restore", "--job", "e2e", "--archive", keys[0], "--identity", identity, "--yes")

	if got := s.mariaSQL("SELECT name FROM items ORDER BY id"); got != "maria-original" {
		t.Errorf("mariadb rows after restore = %q, want maria-original", got)
	}
	if got := s.pgSQL("SELECT name FROM items ORDER BY id"); got != "pg-original" {
		t.Errorf("postgres rows after restore = %q, want pg-original", got)
	}
	for path, want := range map[string]string{
		"/data/note.txt":        "original",       // labeled volume
		"/data/cache/inner.txt": "inner-original", // nested labeled volume
		"/etc/app/app.conf":     "conf-original",  // single-file path
		"/data/tmp/keep.txt":    "kept",           // hortix.exclude
	} {
		if got := s.cat(path); got != want {
			t.Errorf("%s after restore = %q, want %q", path, got, want)
		}
	}
	if got := s.sh("test -e /data/stray.txt && echo present || echo absent"); got != "absent" {
		t.Errorf("/data/stray.txt after restore: %s, want removed by the clean restore", got)
	}

	preRestore := 0
	for obj := range mc.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: prefix + "/" + agentID + "/e2e/pre-restore/", Recursive: true}) {
		if obj.Err != nil {
			t.Fatal(obj.Err)
		}
		preRestore++
	}
	if preRestore != 1 {
		t.Errorf("%d pre-restore objects in MinIO, want 1", preRestore)
	}
	if got := listKeys(c, "pre-restore"); len(got) != 1 {
		t.Errorf("archive list shows pre-restore %v, want one", got)
	}

	// Retention: four more backups with --keep-last 2 leave two regular ones;
	// the pre-restore archive is not subject to GFS.
	for range 4 {
		time.Sleep(1100 * time.Millisecond) // archive names have one-second resolution
		c.mustRun("backup", "--job", "e2e", "--recipient", recipient, "--keep-last", "2")
	}
	if got := listKeys(c, "backup"); len(got) != 2 {
		t.Errorf("%d regular archives after retention, want 2: %v", len(got), got)
	}
	if got := listKeys(c, "pre-restore"); len(got) != 1 {
		t.Errorf("pre-restore archive count = %d after retention, want 1", len(got))
	}
}
