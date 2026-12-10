//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/network"
)

const restoreJob = "e2e-restore"

// restoreHubConfig is hubConfig with a retention that keeps every archive
// the test makes: the schedule still fires every minute, so a scheduled run
// may fall into the restore and must then be skipped_busy.
var restoreHubConfig = strings.Replace(hubConfig, "keep_last: 2", "keep_last: 20", 1)

type apiArchive struct {
	Key         string  `json:"key"`
	TargetID    string  `json:"target_id"`
	Kind        string  `json:"kind"`
	RunID       *string `json:"run_id"`
	HasManifest bool    `json:"has_manifest"`
}

type apiRestore struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Plan  *struct {
		Lines []string `json:"lines"`
	} `json:"plan"`
	Error            string     `json:"error"`
	SafetyArchiveKey string     `json:"safety_archive_key"`
	LeftStopped      bool       `json:"left_stopped"`
	StartedAt        *time.Time `json:"started_at"`
	FinishedAt       *time.Time `json:"finished_at"`
}

func (a *hubAPI) archiveList(agentID, job string) []apiArchive {
	var body struct {
		Archives []apiArchive `json:"archives"`
	}
	if code := a.call(http.MethodGet, "/api/v1/jobs/"+agentID+"/"+job+"/archives", nil, &body); code != http.StatusOK {
		a.t.Fatalf("list archives = %d", code)
	}
	return body.Archives
}

func (a *hubAPI) restore(id string) apiRestore {
	var r apiRestore
	if code := a.call(http.MethodGet, "/api/v1/restores/"+id, nil, &r); code != http.StatusOK {
		a.t.Fatalf("get restore %s = %d", id, code)
	}
	return r
}

// waitRestore polls the restore until it leaves the from state and fails
// the test unless it then is in want.
func (a *hubAPI) waitRestore(id, from, want string, timeout time.Duration) apiRestore {
	a.t.Helper()
	var r apiRestore
	eventually(a.t, timeout, "restore "+id+" to leave "+from, func() bool {
		r = a.restore(id)
		return r.State != from
	})
	if r.State != want {
		a.t.Fatalf("restore %s state = %s (error %q), want %s", id, r.State, r.Error, want)
	}
	return r
}

type apiAuditEntry struct {
	Action string `json:"action"`
	Object string `json:"object"`
}

// hasAudit reports whether the audit log has an entry of action on object.
func (a *hubAPI) hasAudit(action, object string) bool {
	var body struct {
		Entries []apiAuditEntry `json:"entries"`
	}
	if code := a.call(http.MethodGet, "/api/v1/audit?limit=500", nil, &body); code != http.StatusOK {
		a.t.Fatalf("list audit = %d", code)
	}
	return slices.Contains(body.Entries, apiAuditEntry{Action: action, Object: object})
}

// shellIn runs script in ctr and returns its trimmed output.
func shellIn(t *testing.T, ctx context.Context, ctr testcontainers.Container, script string) string {
	t.Helper()
	code, out, err := ctr.Exec(ctx, []string{"sh", "-c", script}, tcexec.Multiplexed())
	if err != nil {
		t.Fatalf("exec %q: %v", script, err)
	}
	b, _ := io.ReadAll(out)
	if code != 0 {
		t.Fatalf("exec %q: exit %d: %s", script, code, b)
	}
	return strings.TrimSpace(string(b))
}

// awayFromMinute waits until the wall clock's second lies in [from, to], so
// that a step keeps clear of the scheduled run at the minute boundary.
func awayFromMinute(from, to int) {
	if s := time.Now().Second(); s >= from && s <= to {
		return
	}
	next := time.Now().Truncate(time.Minute).Add(time.Duration(from) * time.Second)
	if !next.After(time.Now()) {
		next = next.Add(time.Minute)
	}
	time.Sleep(time.Until(next))
}

// TestHubAgentRestoreRoundTrip backs up a labelled volume through the hub,
// changes it and restores the archive through the hub's REST API, as the
// web wizard does.
func TestHubAgentRestoreRoundTrip(t *testing.T) {
	requireHelperImage(t)
	if !strings.Contains(restoreHubConfig, "keep_last: 20") {
		t.Fatal("restoreHubConfig did not raise keep_last; hubConfig changed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	nw, err := network.New(ctx)
	if err != nil {
		t.Fatalf("create network: %v", err)
	}
	testcontainers.CleanupNetwork(t, nw)
	_, s3 := startMinio(t, ctx, network.WithNetwork([]string{"minio"}, nw))

	// 1. The app: a labelled volume holding v1, stopped during backups and
	// the restore. It exits on SIGTERM at once (a bare sleep as PID 1 would
	// wait for Docker's 10 s kill, stretching every backup into the next
	// scheduled run). The volume is removed after the container (cleanups
	// run last-in first-out).
	volume := "e2e-restore-data-" + randHex(t)
	t.Cleanup(func() {
		_ = exec.Command("docker", "volume", "rm", "-f", volume).Run() //nolint:gosec // volume name generated here
	})
	app, err := testcontainers.Run(ctx, "alpine:3.22",
		testcontainers.WithCmd("sh", "-c", "trap 'exit 0' TERM; sleep 3600 & wait"),
		testcontainers.WithMounts(testcontainers.VolumeMount(volume, "/data")),
		testcontainers.WithLabels(map[string]string{"hortix.job": restoreJob, "hortix.volumes": volume, "hortix.stop": "true"}),
	)
	testcontainers.CleanupContainer(t, app)
	if err != nil {
		t.Fatalf("start app: %v", err)
	}
	shellIn(t, ctx, app, "echo v1 > /data/note.txt")

	hub := startHubWith(t, ctx, nw, restoreHubConfig, map[string]string{"S3_ACCESS": minioUser, "S3_SECRET": minioPass})
	agentCtr := startAgent(t, ctx, nw, hub, enrollToken(t, ctx, hub))
	api := newHubAPI(t, ctx, hub)
	var ag apiAgent
	eventually(t, 2*time.Minute, "the agent online", func() bool {
		var ok bool
		requireRunning(t, ctx, agentCtr)
		ag, ok = api.agent(e2eAgentName)
		return ok && ag.Online
	})
	eventually(t, time.Minute, "job "+restoreJob+" in the inventory", func() bool { return api.jobPresent(ag.ID, restoreJob) })

	// 2. Run now, clear of the scheduled run at the minute boundary.
	awayFromMinute(10, 40)
	if code := api.call(http.MethodPost, "/api/v1/jobs/"+ag.ID+"/"+restoreJob+"/run", nil, nil); code != http.StatusAccepted {
		t.Fatalf("run now = %d, want 202", code)
	}
	var manual apiRun
	eventually(t, 2*time.Minute, "the manual run to finish", func() bool {
		for _, r := range api.runs(ag.ID) {
			if r.Job == restoreJob && r.Trigger == "manual" && r.Status != "running" {
				manual = r
				return true
			}
		}
		return false
	})
	if manual.Status != "ok" {
		var detail struct {
			Result json.RawMessage `json:"result"`
		}
		api.call(http.MethodGet, "/api/v1/runs/"+manual.ID, nil, &detail)
		t.Fatalf("manual run %s status = %s, want ok; result: %s", manual.ID, manual.Status, detail.Result)
	}

	// 3. The volume changes after the backup.
	shellIn(t, ctx, app, "echo v2 > /data/note.txt")

	// 4. The run's archive is listed with its manifest known to the hub.
	var source apiArchive
	for _, a := range api.archiveList(ag.ID, restoreJob) {
		if a.RunID != nil && *a.RunID == manual.ID {
			source = a
		}
	}
	if source.Key == "" {
		t.Fatalf("no archive of run %s in the listing: %+v", manual.ID, api.archiveList(ag.ID, restoreJob))
	}
	if source.Kind != "backup" || !source.HasManifest {
		t.Fatalf("archive %s: kind %s, has_manifest %v; want backup with a manifest", source.Key, source.Kind, source.HasManifest)
	}

	// Plan the restore of every entry onto the same host.
	var planned struct {
		ID string `json:"id"`
	}
	if code := api.call(http.MethodPost, "/api/v1/restores", map[string]any{
		"source_agent": ag.ID, "job": restoreJob, "archive_key": source.Key, "target_id": source.TargetID,
		"target_agent": ag.ID, "selection": map[string]any{"all": true},
	}, &planned); code != http.StatusAccepted {
		t.Fatalf("plan restore = %d, want 202", code)
	}
	r := api.waitRestore(planned.ID, "planning", "planned", 2*time.Minute)
	if r.Plan == nil || !slices.ContainsFunc(r.Plan.Lines, func(l string) bool { return strings.Contains(l, "will replace contents") }) {
		t.Fatalf("plan of restore %s has no volume line: %+v", r.ID, r.Plan)
	}
	t.Logf("restore %s planned: %q", r.ID, r.Plan.Lines)

	// Start it, typing the job name, clear of the minute boundary: a
	// scheduled backup running at the start would make the job busy.
	awayFromMinute(10, 35)
	if code := api.call(http.MethodPost, "/api/v1/restores/"+r.ID+"/start", map[string]string{"confirm": restoreJob}, nil); code != http.StatusAccepted {
		t.Fatalf("start restore = %d, want 202", code)
	}
	r = api.waitRestore(r.ID, "running", "finished", 5*time.Minute)

	// 5. The volume holds v1 again and the app runs.
	if r.LeftStopped {
		t.Errorf("restore %s left containers stopped", r.ID)
	}
	requireRunning(t, ctx, app)
	if got := shellIn(t, ctx, app, "cat /data/note.txt"); got != "v1" {
		t.Errorf("/data/note.txt after the restore = %q, want v1", got)
	}

	// The safety backup is in the bucket and listed as a pre-restore
	// archive with its manifest.
	if r.SafetyArchiveKey == "" {
		t.Fatalf("restore %s names no safety archive", r.ID)
	}
	if keys := archives(t, ctx, s3, ag.ID+"/"+restoreJob+"/pre-restore/"); !slices.Contains(keys, r.SafetyArchiveKey) {
		t.Errorf("safety archive %s not in the bucket's pre-restore archives %v", r.SafetyArchiveKey, keys)
	}
	var safety *apiArchive
	listing := api.archiveList(ag.ID, restoreJob)
	for i := range listing {
		if listing[i].Key == r.SafetyArchiveKey {
			safety = &listing[i]
		}
	}
	if safety == nil || safety.Kind != "pre-restore" || !safety.HasManifest {
		t.Errorf("safety archive %s listed as %+v; want kind pre-restore with a manifest", r.SafetyArchiveKey, safety)
	}

	if !api.hasAudit("restore.start", ag.ID+"/"+restoreJob) {
		t.Errorf("no audit entry restore.start on %s/%s", ag.ID, restoreJob)
	}

	// No backup ran during the restore: a run started in its window was
	// skipped as busy. This is a guard, not a provoked case: it can only
	// fail if a scheduled run happens to land inside the restore window.
	if r.StartedAt == nil || r.FinishedAt == nil {
		t.Fatalf("finished restore %s: started_at %v, finished_at %v", r.ID, r.StartedAt, r.FinishedAt)
	}
	for _, run := range api.runs(ag.ID) {
		inside := !run.StartedAt.Before(*r.StartedAt) && !run.StartedAt.After(*r.FinishedAt)
		if run.Job == restoreJob && inside && run.Status != "skipped_busy" {
			t.Errorf("run %s (%s) started at %s during the restore (%s to %s)", run.ID, run.Status, run.StartedAt, r.StartedAt, r.FinishedAt)
		}
	}
	t.Logf("restore %s finished: %s to %s, safety archive %s", r.ID, r.StartedAt, r.FinishedAt, r.SafetyArchiveKey)
}
