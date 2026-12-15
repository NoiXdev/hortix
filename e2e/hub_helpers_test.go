//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/moby/moby/api/types/container"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	hubAdminPassword = "e2e-admin-password" //nolint:gosec // test password
	e2eAgentName     = "e2e-agent"
)

// hubConfig declares the MinIO target (reached as minio:9000 on the test
// network), a default policy firing every minute and a config admin.
const hubConfig = `hub:
  grpc_public_addr: hub:8443
  public_url: http://localhost:8080
  secret_key: ${HORTIX_SECRET_KEY}
targets:
  - id: minio
    type: s3
    s3:
      endpoint: minio:9000
      bucket: ` + bucket + `
      access_key: ${S3_ACCESS}
      secret_key: ${S3_SECRET}
      path_style: true
      insecure: true
policies:
  - id: every-minute
    default: true
    schedule: "*/1 * * * *"
    targets: [minio]
    retention:
      keep_last: 2
users:
  - username: admin
    role: admin
    password_file: /etc/hortix/admin_password
`

func randomKeyHex(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// eventually polls cond every second until it holds or timeout passes.
func eventually(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", timeout, what)
		}
		time.Sleep(time.Second)
	}
}

func dockerSocket() testcontainers.CustomizeRequestOption {
	return testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
		hc.Binds = append(hc.Binds, "/var/run/docker.sock:/var/run/docker.sock")
	})
}

func fileOf(path, content string) testcontainers.ContainerFile {
	return testcontainers.ContainerFile{Reader: strings.NewReader(content), ContainerFilePath: path, FileMode: 0o600}
}

// containerLogs returns everything the container wrote so far.
func containerLogs(t *testing.T, ctx context.Context, ctr testcontainers.Container) string {
	t.Helper()
	rc, err := ctr.Logs(ctx)
	if err != nil {
		t.Fatalf("container logs: %v", err)
	}
	defer func() { _ = rc.Close() }()
	b, _ := io.ReadAll(rc)
	return string(b)
}

// requireRunning fails the test at once when ctr has exited.
func requireRunning(t *testing.T, ctx context.Context, ctr testcontainers.Container) {
	t.Helper()
	st, err := ctr.State(ctx)
	if err != nil {
		t.Fatalf("container state: %v", err)
	}
	if !st.Running {
		t.Fatalf("container exited (code %d)", st.ExitCode)
	}
}

// stopHub stops the hub as `docker stop` does (SIGTERM, and a kill after
// Docker's default 10 s timeout) and fails the test unless the hub exits 0
// within that time. A hub still running 9 s after SIGTERM gets SIGQUIT
// instead of the kill: the Go runtime then writes every goroutine's stack
// to its log, which the failure includes, so a hang at shutdown can be
// diagnosed.
func stopHub(t *testing.T, ctx context.Context, hub testcontainers.Container) {
	t.Helper()
	signalContainer(t, hub, "SIGTERM")
	deadline := time.Now().Add(9 * time.Second)
	for time.Now().Before(deadline) {
		st, err := hub.State(ctx)
		if err != nil {
			t.Fatalf("hub state: %v", err)
		}
		if !st.Running {
			if st.ExitCode != 0 {
				t.Fatalf("hub exit code after SIGTERM = %d, want 0; hub log:\n%s", st.ExitCode, containerLogs(t, ctx, hub))
			}
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	signalContainer(t, hub, "SIGQUIT")
	eventually(t, 10*time.Second, "the hub to exit on SIGQUIT", func() bool {
		st, err := hub.State(ctx)
		return err == nil && !st.Running
	})
	t.Fatalf("hub still running 9 s after SIGTERM (docker stop would kill it: exit 137); hub log with the goroutine dump:\n%s",
		containerLogs(t, ctx, hub))
}

// signalContainer sends sig to the main process of ctr.
func signalContainer(t *testing.T, ctr testcontainers.Container, sig string) {
	t.Helper()
	if out, err := exec.Command("docker", "kill", "--signal="+sig, ctr.GetContainerID()).CombinedOutput(); err != nil {
		t.Fatalf("send %s to %s: %v\n%s", sig, ctr.GetContainerID(), err, out)
	}
}

func startHub(t *testing.T, ctx context.Context, nw *testcontainers.DockerNetwork) testcontainers.Container {
	t.Helper()
	return startHubWith(t, ctx, nw, hubConfig, map[string]string{"S3_ACCESS": minioUser, "S3_SECRET": minioPass})
}

// startHubWith starts a hub (reached as hub on nw) with config as its
// config file, the config admin's password file and env on top of a random
// HORTIX_SECRET_KEY.
func startHubWith(t *testing.T, ctx context.Context, nw *testcontainers.DockerNetwork, config string, env map[string]string) testcontainers.Container {
	t.Helper()
	all := map[string]string{"HORTIX_SECRET_KEY": randomKeyHex(t)}
	maps.Copy(all, env)
	ctr, err := testcontainers.Run(ctx, helperImage,
		testcontainers.WithCmd("hub"),
		network.WithNetwork([]string{"hub"}, nw),
		testcontainers.WithExposedPorts("8080/tcp"),
		testcontainers.WithEnv(all),
		testcontainers.WithFiles(
			fileOf("/etc/hortix/hortix.yml", config),
			fileOf("/etc/hortix/admin_password", hubAdminPassword),
		),
		testcontainers.WithWaitStrategy(wait.ForHTTP("/api/v1/status").WithPort("8080/tcp").WithStartupTimeout(time.Minute)),
	)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start hub: %v", err)
	}
	return ctr
}

// startAgent starts an agent that enrolls with token at hub:8443 and logs
// the hub's and its own output when the test fails.
func startAgent(t *testing.T, ctx context.Context, nw *testcontainers.DockerNetwork, hub testcontainers.Container, token string) testcontainers.Container {
	t.Helper()
	return startAgentNamed(t, ctx, nw, hub, token, e2eAgentName)
}

// startAgentNamed is startAgent for an agent called name, reachable as name
// on nw.
func startAgentNamed(t *testing.T, ctx context.Context, nw *testcontainers.DockerNetwork, hub testcontainers.Container, token, name string) testcontainers.Container {
	t.Helper()
	ctr, err := testcontainers.Run(ctx, helperImage,
		testcontainers.WithCmd("agent"),
		network.WithNetwork([]string{name}, nw),
		testcontainers.WithEnv(map[string]string{
			"HORTIX_HUB_URL": "hub:8443", "HORTIX_ENROLL_TOKEN": token, "HORTIX_AGENT_NAME": name,
			"HORTIX_AGENT_DISCOVERY_INTERVAL": "10s",
		}),
		dockerSocket(),
	)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start agent: %v", err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("hub logs:\n%s", containerLogs(t, context.Background(), hub))
			t.Logf("agent logs:\n%s", containerLogs(t, context.Background(), ctr))
		}
	})
	return ctr
}

func startMariaDB(t *testing.T, ctx context.Context) {
	t.Helper()
	maria, err := testcontainers.Run(ctx, "mariadb:11",
		testcontainers.WithEnv(map[string]string{"MYSQL_ROOT_PASSWORD": dbPassword, "MYSQL_DATABASE": "shop"}),
		testcontainers.WithLabels(map[string]string{"hortix.job": "e2e", "hortix.db": "mysql", "hortix.db.databases": "shop"}),
		testcontainers.WithWaitStrategy(wait.ForLog(`port: 3306\s`).AsRegexp().WithStartupTimeout(3*time.Minute)),
	)
	testcontainers.CleanupContainer(t, maria)
	if err != nil {
		t.Fatalf("start mariadb: %v", err)
	}
}

// hubAPI is a logged-in client of the hub's REST API.
type hubAPI struct {
	t      *testing.T
	base   string
	cookie *http.Cookie
}

func newHubAPI(t *testing.T, ctx context.Context, hub testcontainers.Container) *hubAPI {
	t.Helper()
	endpoint, err := hub.PortEndpoint(ctx, "8080/tcp", "http")
	if err != nil {
		t.Fatal(err)
	}
	a := &hubAPI{t: t, base: endpoint}
	var resp *http.Response
	if code := a.call(http.MethodPost, "/api/v1/session", map[string]string{"username": "admin", "password": hubAdminPassword}, nil, &resp); code != http.StatusOK {
		t.Fatalf("login = %d", code)
	}
	for _, c := range resp.Cookies() {
		if c.Name == "hortix_session" {
			a.cookie = c
		}
	}
	if a.cookie == nil {
		t.Fatal("login set no session cookie")
	}
	return a
}

// call sends body as JSON, decodes the answer into out (if set) and returns
// the status code; respOut, if set, receives the response.
func (a *hubAPI) call(method, path string, body, out any, respOut ...**http.Response) int {
	a.t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			a.t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, a.base+path, rd)
	if err != nil {
		a.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if a.cookie != nil {
		req.AddCookie(a.cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode < 300 {
		if err := json.Unmarshal(raw, out); err != nil {
			a.t.Fatalf("%s %s: decode %q: %v", method, path, raw, err)
		}
	}
	for _, r := range respOut {
		*r = resp
	}
	return resp.StatusCode
}

type apiAgent struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
}

func (a *hubAPI) agent(name string) (apiAgent, bool) {
	var body struct {
		Agents []apiAgent `json:"agents"`
	}
	a.call(http.MethodGet, "/api/v1/agents", nil, &body)
	for _, ag := range body.Agents {
		if ag.Name == name {
			return ag, true
		}
	}
	return apiAgent{}, false
}

type apiRun struct {
	ID        string    `json:"id"`
	AgentID   string    `json:"agent_id"`
	Job       string    `json:"job"`
	Trigger   string    `json:"trigger"`
	Status    string    `json:"status"`
	StartedAt time.Time `json:"started_at"`
}

func (a *hubAPI) runs(agentID string) []apiRun {
	var body struct {
		Runs []apiRun `json:"runs"`
	}
	if code := a.call(http.MethodGet, "/api/v1/runs?limit=500&agent="+agentID, nil, &body); code != http.StatusOK {
		a.t.Fatalf("list runs = %d", code)
	}
	return body.Runs
}

func (a *hubAPI) jobPresent(agentID, job string) bool {
	var body struct {
		Present bool `json:"present"`
	}
	return a.call(http.MethodGet, "/api/v1/jobs/"+agentID+"/"+job, nil, &body) == http.StatusOK && body.Present
}

// waitHubUp waits until the hub answers its status endpoint.
func waitHubUp(t *testing.T, ctx context.Context, hub testcontainers.Container) {
	t.Helper()
	eventually(t, time.Minute, "the hub to answer", func() bool {
		endpoint, err := hub.PortEndpoint(ctx, "8080/tcp", "http")
		if err != nil {
			return false
		}
		resp, err := http.Get(endpoint + "/api/v1/status") //nolint:gosec // test URL
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
}

// enrollToken runs `hortix token create` inside the hub container.
func enrollToken(t *testing.T, ctx context.Context, hub testcontainers.Container) string {
	t.Helper()
	code, out, err := hub.Exec(ctx, []string{"hortix", "token", "create"}, tcexec.Multiplexed())
	if err != nil {
		t.Fatalf("token create: %v", err)
	}
	b, _ := io.ReadAll(out)
	tok := regexp.MustCompile(`hxa1\.\S+`).FindString(string(b))
	if code != 0 || tok == "" {
		t.Fatalf("token create exit %d: %s", code, b)
	}
	return tok
}

// archives lists the object keys under prefix.
func archives(t *testing.T, ctx context.Context, client *minio.Client, prefix string) []string {
	t.Helper()
	var keys []string
	for obj := range client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if obj.Err != nil {
			t.Fatalf("list %s: %v", prefix, obj.Err)
		}
		keys = append(keys, obj.Key)
	}
	return keys
}

// scheduledRunIDs are the run ids of the agent's finished scheduled runs, in
// log order.
func scheduledRunIDs(logs string) []string {
	re := regexp.MustCompile(`msg="backup run finished" job=e2e run_id=(\S+) trigger=TRIGGER_SCHEDULE`)
	var ids []string
	for _, m := range re.FindAllStringSubmatch(logs, -1) {
		ids = append(ids, m[1])
	}
	return ids
}
