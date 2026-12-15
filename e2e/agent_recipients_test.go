//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/minio/minio-go/v7"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"

	"github.com/noixdev/hortix/internal/archive"
)

const (
	recipientsHostA = "host-a"
	recipientsHostB = "host-b"
)

// TestAgentRecipientsE2E proves that a host's key opens that host's
// archives and no others: A's key comes from the config file, B's from the
// REST API, and the hub key opens both.
func TestAgentRecipientsE2E(t *testing.T) {
	requireHelperImage(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	// Both keys are X25519, like the hub key: age refuses to mix classic and
	// post-quantum recipients in one archive.
	idA, err := age.GenerateX25519Identity() //nolint:staticcheck // SA1019: X25519 recipients are accepted per host
	if err != nil {
		t.Fatal(err)
	}
	idB, err := age.GenerateX25519Identity() //nolint:staticcheck // SA1019: X25519 recipients are accepted per host
	if err != nil {
		t.Fatal(err)
	}
	recA, recB := idA.Recipient().String(), idB.Recipient().String()

	nw, err := network.New(ctx)
	if err != nil {
		t.Fatalf("create network: %v", err)
	}
	testcontainers.CleanupNetwork(t, nw)
	_, s3 := startMinio(t, ctx, network.WithNetwork([]string{"minio"}, nw))
	startMariaDB(t, ctx)

	// KA reaches host A through the config file.
	cfg := hubConfig + "encryption:\n  agents:\n    - name: " + recipientsHostA + "\n      recipients:\n        - " + recA + "\n"
	hub := startHubWith(t, ctx, nw, cfg, map[string]string{"S3_ACCESS": minioUser, "S3_SECRET": minioPass})
	agA := startAgentNamed(t, ctx, nw, hub, enrollToken(t, ctx, hub), recipientsHostA)
	agB := startAgentNamed(t, ctx, nw, hub, enrollToken(t, ctx, hub), recipientsHostB)

	api := newHubAPI(t, ctx, hub)
	var a, b apiAgent
	eventually(t, 2*time.Minute, "both agents online", func() bool {
		requireRunning(t, ctx, agA)
		requireRunning(t, ctx, agB)
		var okA, okB bool
		a, okA = api.agent(recipientsHostA)
		b, okB = api.agent(recipientsHostB)
		return okA && okB && a.Online && b.Online
	})
	eventually(t, time.Minute, "job e2e on both agents", func() bool {
		return api.jobPresent(a.ID, "e2e") && api.jobPresent(b.ID, "e2e")
	})

	// KB reaches host B through the API; the hub pushes the new policy.
	if code := api.call(http.MethodPut, "/api/v1/agents/"+b.ID+"/recipients", map[string][]string{"recipients": {recB}}, nil); code != http.StatusNoContent {
		t.Fatalf("PUT recipients = %d, want 204", code)
	}
	var view struct {
		Encryption struct {
			Keys []struct {
				Recipient string `json:"recipient"`
				Managed   bool   `json:"managed"`
			} `json:"keys"`
		} `json:"encryption"`
	}
	if code := api.call(http.MethodGet, "/api/v1/agents/"+a.ID, nil, &view); code != http.StatusOK {
		t.Fatalf("get agent A = %d", code)
	}
	if k := view.Encryption.Keys; len(k) != 1 || k[0].Recipient != recA || !k[0].Managed {
		t.Fatalf("host A keys = %+v, want only KA, managed", k)
	}

	var reveal struct {
		Identity string `json:"identity"`
	}
	if code := api.call(http.MethodPost, "/api/v1/encryption/reveal", nil, &reveal); code != http.StatusOK {
		t.Fatalf("reveal hub key = %d", code)
	}
	hubIDs, err := age.ParseIdentities(strings.NewReader(reveal.Identity))
	if err != nil {
		t.Fatal("parse the revealed hub identity")
	}

	// One backup each. The push after the PUT is asynchronous, so a run that
	// started before it landed is repeated until the archive carries the key.
	awayFromMinute(5, 40)
	manifestA := backupCarrying(t, ctx, api, s3, hubIDs, a.ID, recA)
	manifestB := backupCarrying(t, ctx, api, s3, hubIDs, b.ID, recB)

	archA := latestArchive(t, ctx, s3, a.ID)
	archB := latestArchive(t, ctx, s3, b.ID)

	for _, tc := range []struct {
		name  string
		data  []byte
		ids   []age.Identity
		opens bool
	}{
		{"KA opens A", archA, []age.Identity{idA}, true},
		{"KA fails on B", archB, []age.Identity{idA}, false},
		{"KB opens B", archB, []age.Identity{idB}, true},
		{"KB fails on A", archA, []age.Identity{idB}, false},
		{"hub key opens A", archA, hubIDs, true},
		{"hub key opens B", archB, hubIDs, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := archive.ReadManifest(bytes.NewReader(tc.data), tc.ids)
			if tc.opens && err != nil {
				t.Fatalf("archive does not open: %v", err)
			}
			if !tc.opens {
				if err == nil {
					t.Fatal("archive opens with a key of another host")
				}
				// Only "no key matches" proves the key is the reason.
				var noMatch *age.NoIdentityMatchError
				if !errors.As(err, &noMatch) {
					t.Fatalf("error = %v, want age's no-identity-match error", err)
				}
			}
		})
	}

	hubRecs := hubWideRecipients(t, api)
	for _, m := range []struct {
		host, own, other string
		got              []string
	}{
		{recipientsHostA, recA, recB, manifestA.Recipients},
		{recipientsHostB, recB, recA, manifestB.Recipients},
	} {
		if !slices.Contains(m.got, m.own) {
			t.Errorf("%s manifest recipients %v lack its own key", m.host, m.got)
		}
		if slices.Contains(m.got, m.other) {
			t.Errorf("%s manifest recipients %v carry the key of the other host", m.host, m.got)
		}
		for _, h := range hubRecs {
			if !slices.Contains(m.got, h) {
				t.Errorf("%s manifest recipients %v lack hub recipient %s", m.host, m.got, h)
			}
		}
	}
}

// hubWideRecipients lists the hub key and the global encryption.recipients.
func hubWideRecipients(t *testing.T, api *hubAPI) []string {
	t.Helper()
	var body struct {
		Recipients []string `json:"recipients"`
	}
	if code := api.call(http.MethodGet, "/api/v1/encryption/recipients", nil, &body); code != http.StatusOK {
		t.Fatalf("list recipients = %d", code)
	}
	return body.Recipients
}

// backupCarrying runs the job e2e of the agent now until the newest archive
// of the agent lists want in its manifest, and returns that manifest.
func backupCarrying(t *testing.T, ctx context.Context, api *hubAPI, s3 *minio.Client, hubIDs []age.Identity, agentID, want string) archive.Manifest {
	t.Helper()
	seen := map[string]bool{}
	for _, r := range api.runs(agentID) {
		seen[r.ID] = true
	}
	var m archive.Manifest
	for attempt := 1; attempt <= 6; attempt++ {
		if code := api.call(http.MethodPost, "/api/v1/jobs/"+agentID+"/e2e/run", nil, nil); code != http.StatusAccepted {
			t.Fatalf("run now = %d, want 202", code)
		}
		var run apiRun
		eventually(t, 2*time.Minute, "the manual run of "+agentID+" to finish", func() bool {
			for _, r := range api.runs(agentID) {
				if !seen[r.ID] && r.Trigger == "manual" && r.Status != "running" {
					run = r
					return true
				}
			}
			return false
		})
		seen[run.ID] = true
		if run.Status != "ok" {
			t.Fatalf("manual run %s status = %s, want ok", run.ID, run.Status)
		}
		var err error
		if m, err = archive.ReadManifest(bytes.NewReader(latestArchive(t, ctx, s3, agentID)), hubIDs); err != nil {
			t.Fatalf("read manifest of %s with the hub key: %v", agentID, err)
		}
		if slices.Contains(m.Recipients, want) {
			return m
		}
		time.Sleep(5 * time.Second)
	}
	t.Fatalf("no archive of %s lists the key %s; last manifest recipients %v", agentID, want, m.Recipients)
	return m
}

// latestArchive downloads the newest archive of the agent's job e2e.
func latestArchive(t *testing.T, ctx context.Context, s3 *minio.Client, agentID string) []byte {
	t.Helper()
	var newest minio.ObjectInfo
	for obj := range s3.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: agentID + "/e2e/", Recursive: true}) {
		if obj.Err != nil {
			t.Fatalf("list archives of %s: %v", agentID, obj.Err)
		}
		if strings.Contains(obj.Key, "/pre-restore/") {
			continue
		}
		if newest.Key == "" || obj.LastModified.After(newest.LastModified) {
			newest = obj
		}
	}
	if newest.Key == "" {
		t.Fatalf("no archive of %s", agentID)
	}
	o, err := s3.GetObject(ctx, bucket, newest.Key, minio.GetObjectOptions{})
	if err != nil {
		t.Fatalf("get %s: %v", newest.Key, err)
	}
	defer func() { _ = o.Close() }()
	data, err := io.ReadAll(o)
	if err != nil {
		t.Fatalf("read %s: %v", newest.Key, err)
	}
	return data
}
