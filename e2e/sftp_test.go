//go:build e2e

package e2e

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
	"golang.org/x/crypto/ssh"
)

const (
	// sftpImage is OpenSSH on Alpine with the internal-sftp subsystem,
	// pinned by tag; it makes its host keys at first start.
	sftpImage = "linuxserver/openssh-server:10.3_p1-r2-ls246"
	sftpUser  = "hortix"
	// sftpPath is the target's remote path, below the user's home (/config).
	sftpPath = "/config/backups"
)

// sftpHubConfig declares a managed SFTP target (reached as sftp:2222 on the
// test network) as the only target of a default policy that never fires on
// its own during the test, and a config admin.
func sftpHubConfig(hostKey string) string {
	return `hub:
  grpc_public_addr: hub:8443
  public_url: http://localhost:8080
  secret_key: ${HORTIX_SECRET_KEY}
targets:
  - id: nas
    type: sftp
    sftp:
      host: sftp
      port: 2222
      user: ` + sftpUser + `
      path: ` + sftpPath + `
      private_key: ${SFTP_PRIVATE_KEY}
      host_key: ` + hostKey + `
policies:
  - id: yearly
    default: true
    schedule: "0 0 1 1 *"
    targets: [nas]
    retention:
      keep_last: 2
users:
  - username: admin
    role: admin
    password_file: /etc/hortix/admin_password
`
}

// newClientKey makes an ED25519 key pair: the OpenSSH PEM private key and
// the authorized_keys line of its public key.
func newClientKey(t *testing.T) (privateKey, authorized string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block)), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
}

// sftpExec runs cmd in the SFTP server container and returns its output; it
// fails the test on a non-zero exit.
func sftpExec(t *testing.T, ctx context.Context, ctr testcontainers.Container, cmd ...string) string {
	t.Helper()
	code, r, err := ctr.Exec(ctx, cmd, tcexec.Multiplexed())
	if err != nil {
		t.Fatalf("exec %v: %v", cmd, err)
	}
	b, _ := io.ReadAll(r)
	if code != 0 {
		t.Fatalf("exec %v: exit %d: %s", cmd, code, b)
	}
	return string(b)
}

// startSFTPServer starts the SFTP server as sftp on nw, accepting key for
// sftpUser, and returns it with a SHA256 fingerprint of its host key.
func startSFTPServer(t *testing.T, ctx context.Context, nw *testcontainers.DockerNetwork, authorized string) (testcontainers.Container, string) {
	t.Helper()
	ctr, err := testcontainers.Run(ctx, sftpImage,
		network.WithNetwork([]string{"sftp"}, nw),
		testcontainers.WithEnv(map[string]string{
			"PUID": "1000", "PGID": "1000", "USER_NAME": sftpUser,
			"PUBLIC_KEY": authorized, "PASSWORD_ACCESS": "false",
		}),
		testcontainers.WithWaitStrategy(wait.ForLog("[ls.io-init] done.").WithStartupTimeout(2*time.Minute)),
	)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start sftp server: %v", err)
	}
	// The way the docs tell an operator to get the fingerprint, run next to
	// the server: any SHA256 line of ssh-keyscan | ssh-keygen -lf - works.
	// Never a disabled host-key check.
	var fingerprint string
	eventually(t, time.Minute, "the SFTP host key fingerprint", func() bool {
		code, r, err := ctr.Exec(ctx, []string{"sh", "-c", "ssh-keyscan -p 2222 127.0.0.1 2>/dev/null | ssh-keygen -lf -"}, tcexec.Multiplexed())
		if err != nil || code != 0 {
			return false
		}
		b, _ := io.ReadAll(r)
		// The first SHA256 line is enough whatever its key type: the client
		// re-dials once per host-key family until the server offers the
		// pinned one.
		for _, f := range strings.Fields(string(b)) {
			if strings.HasPrefix(f, "SHA256:") {
				fingerprint = f
				return true
			}
		}
		return false
	})
	return ctr, fingerprint
}

// TestHubAgentSFTPRoundTrip backs a job up through the hub to a managed
// SFTP target: hub, agent and an OpenSSH server on one network; run now; the
// archive lands under <path>/<agent-id>/<job>/ on the server.
func TestHubAgentSFTPRoundTrip(t *testing.T) {
	requireHelperImage(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	nw, err := network.New(ctx)
	if err != nil {
		t.Fatalf("create network: %v", err)
	}
	testcontainers.CleanupNetwork(t, nw)
	privateKey, authorized := newClientKey(t)
	server, fingerprint := startSFTPServer(t, ctx, nw, authorized)
	t.Logf("SFTP host key %s", fingerprint)
	startMariaDB(t, ctx)

	hub := startHubWith(t, ctx, nw, sftpHubConfig(fingerprint), map[string]string{"SFTP_PRIVATE_KEY": privateKey})
	token := enrollToken(t, ctx, hub)
	agentCtr, err := testcontainers.Run(ctx, helperImage,
		testcontainers.WithCmd("agent"),
		network.WithNetwork([]string{"agent"}, nw),
		testcontainers.WithEnv(map[string]string{
			"HORTIX_HUB_URL": "hub:8443", "HORTIX_ENROLL_TOKEN": token, "HORTIX_AGENT_NAME": e2eAgentName,
			"HORTIX_AGENT_DISCOVERY_INTERVAL": "10s",
		}),
		dockerSocket(),
	)
	testcontainers.CleanupContainer(t, agentCtr)
	if err != nil {
		t.Fatalf("start agent: %v", err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("hub logs:\n%s", containerLogs(t, context.Background(), hub))
			t.Logf("agent logs:\n%s", containerLogs(t, context.Background(), agentCtr))
		}
	})

	api := newHubAPI(t, ctx, hub)
	var ag apiAgent
	eventually(t, 2*time.Minute, "the agent online", func() bool {
		var ok bool
		requireRunning(t, ctx, agentCtr)
		ag, ok = api.agent(e2eAgentName)
		return ok && ag.Online
	})
	eventually(t, time.Minute, "job e2e in the inventory", func() bool { return api.jobPresent(ag.ID, "e2e") })

	if code := api.call(http.MethodPost, "/api/v1/jobs/"+ag.ID+"/e2e/run", nil, nil); code != http.StatusAccepted {
		t.Fatalf("run now = %d, want 202", code)
	}
	var manual apiRun
	eventually(t, 3*time.Minute, "the manual run to finish", func() bool {
		for _, r := range api.runs(ag.ID) {
			if r.Trigger == "manual" && r.Status != "running" {
				manual = r
				return true
			}
		}
		return false
	})
	if manual.Status != "ok" {
		t.Fatalf("manual run %s status = %s, want ok", manual.ID, manual.Status)
	}

	dir := sftpPath + "/" + ag.ID + "/e2e"
	files := strings.Fields(sftpExec(t, ctx, server, "sh", "-c", "test ! -d "+dir+" || find "+dir+" -type f"))
	var archives []string
	for _, f := range files {
		if strings.HasSuffix(f, ".partial") {
			t.Errorf("a partial upload was left behind: %s", f)
			continue
		}
		archives = append(archives, f)
	}
	if len(archives) == 0 {
		t.Fatalf("no archive under %s/ (files: %v)", dir, files)
	}
	t.Logf("agent %s: manual run %s ok, archives on the SFTP server: %v", ag.ID, manual.ID, archives)
}
