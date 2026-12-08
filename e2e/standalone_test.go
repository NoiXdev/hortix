//go:build e2e

package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
)

// TestStandaloneAgent runs an agent without a hub: its config file declares
// the target and a default policy firing every minute, and an archive of the
// labeled MariaDB appears in MinIO.
func TestStandaloneAgent(t *testing.T) {
	requireHelperImage(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	nw, err := network.New(ctx)
	if err != nil {
		t.Fatalf("create network: %v", err)
	}
	testcontainers.CleanupNetwork(t, nw)
	_, s3 := startMinio(t, ctx, network.WithNetwork([]string{"minio"}, nw))
	startMariaDB(t, ctx)

	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	cfg := `agent:
  name: standalone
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
encryption:
  recipients:
    - ` + id.Recipient().String() + `
`
	agentCtr, err := testcontainers.Run(ctx, helperImage,
		testcontainers.WithCmd("agent"),
		network.WithNetwork([]string{"agent"}, nw),
		testcontainers.WithEnv(map[string]string{"S3_ACCESS": minioUser, "S3_SECRET": minioPass, "HORTIX_AGENT_DISCOVERY_INTERVAL": "10s"}),
		testcontainers.WithFiles(fileOf("/etc/hortix/hortix.yml", cfg)),
		dockerSocket(),
	)
	testcontainers.CleanupContainer(t, agentCtr)
	if err != nil {
		t.Fatalf("start agent: %v", err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("agent logs:\n%s", containerLogs(t, context.Background(), agentCtr))
		}
	})

	eventually(t, 150*time.Second, "an archive of job e2e in MinIO", func() bool {
		requireRunning(t, ctx, agentCtr)
		for _, k := range archives(t, ctx, s3, "") {
			if strings.Contains(k, "/e2e/") {
				return true
			}
		}
		return false
	})
}
