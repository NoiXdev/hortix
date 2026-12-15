package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/backup"
	"github.com/noixdev/hortix/internal/dockerx"
)

type progressEvent struct{ stage, detail string }

func (fx *restoreFixture) run(t *testing.T, msg *agentpb.RestoreRun) (*agentpb.RestoreResult, []progressEvent) {
	t.Helper()
	var events []progressEvent
	got := fx.h.Run(context.Background(), msg, func(stage, detail string) {
		events = append(events, progressEvent{stage, detail})
	})
	if got.GetRestoreId() != "r-1" || !got.GetStartedAt().AsTime().Equal(execNow) || !got.GetFinishedAt().AsTime().Equal(execNow) {
		t.Errorf("result = %+v", got)
	}
	if d := fx.downloads(); len(d) != 0 {
		t.Errorf("archives left in scratch: %v", d)
	}
	if lock, err := backup.LockJob(fx.scratch, restoreJob); err != nil {
		t.Errorf("job lock still held: %v", err)
	} else {
		_ = lock.Unlock()
	}
	return got, events
}

func TestRunHappyPath(t *testing.T) {
	fx := newRestoreFixture(t, restoreJob)
	msg := fx.runMsg()
	seeded, _ := fx.store.Data(restoreArchiveKey)
	msg.Source.ArchiveSha256 = fmt.Sprintf("%x", sha256.Sum256(seeded))
	msg.Source.SourceAgentId = execAgent
	got, events := fx.run(t, msg)
	if !got.GetOk() || got.GetError() != "" || got.GetContainersLeftStopped() {
		t.Fatalf("result = %+v", got)
	}
	want := []progressEvent{{"download", ""}, {"verify", ""}, {"safety_backup", ""}, {"stop", ""}, {"restore_entry", dataEntry().Path}, {"start", ""}}
	if !slices.Equal(events, want) {
		t.Errorf("progress = %v\nwant       %v", events, want)
	}
	prefix := execAgent + "/" + restoreJob + "/pre-restore/"
	if !strings.HasPrefix(got.GetSafetyArchiveKey(), prefix) {
		t.Errorf("safety key = %q, want prefix %q", got.GetSafetyArchiveKey(), prefix)
	}
	if data, ok := fx.store.Data(got.GetSafetyArchiveKey()); !ok {
		t.Errorf("safety archive not uploaded; keys = %v", fx.store.Keys())
	} else if want := fmt.Sprintf("%x", sha256.Sum256(data)); got.GetSafetyArchiveSha256() != want {
		t.Errorf("safety digest = %q, want %q", got.GetSafetyArchiveSha256(), want)
	}
	var sm archive.Manifest
	if err := json.Unmarshal(got.GetSafetyManifestJson(), &sm); err != nil || sm.Job != restoreJob {
		t.Errorf("safety manifest = %+v, %v", sm, err)
	}
	if !slices.Equal(sm.Recipients, fx.policy.GetRecipients()) {
		t.Errorf("safety manifest recipients = %v, want %v", sm.Recipients, fx.policy.GetRecipients())
	}
	if want := []string{"stop app-web", "helper w1", "start app-web"}; !slices.Equal(fx.touched(), want) {
		t.Errorf("engine = %v, want %v", fx.touched(), want)
	}
	if entries, _ := filepath.Glob(filepath.Join(fx.scratch, "*.tar.zst.age")); len(entries) != 0 {
		t.Errorf("local safety archive kept: %v", entries)
	}
}

func TestRunBusyJob(t *testing.T) {
	fx := newRestoreFixture(t, restoreJob)
	lock, err := backup.LockJob(fx.scratch, restoreJob)
	if err != nil {
		t.Fatal(err)
	}
	var events []progressEvent
	got := fx.h.Run(context.Background(), fx.runMsg(), func(stage, detail string) {
		events = append(events, progressEvent{stage, detail})
	})
	_ = lock.Unlock()
	if got.GetOk() || got.GetError() != "job app is busy; nothing was changed" {
		t.Fatalf("result = %+v", got)
	}
	if len(fx.touched()) != 0 {
		t.Errorf("engine touched: %v", fx.touched())
	}
	if d := fx.downloads(); len(d) != 0 {
		t.Errorf("downloads left: %v", d)
	}
	if len(fx.store.Keys()) != 1 {
		t.Errorf("safety backup uploaded: %v", fx.store.Keys())
	}
}

func TestRunNoPolicy(t *testing.T) {
	fx := newRestoreFixture(t, restoreJob)
	fx.policy.DefaultPolicyId = ""
	got, events := fx.run(t, fx.runMsg())
	if got.GetOk() || got.GetError() != "no policy applies to job app; the safety backup needs a target" {
		t.Fatalf("result = %+v", got)
	}
	if len(fx.touched()) != 0 || got.GetContainersLeftStopped() {
		t.Errorf("engine touched: %v", fx.touched())
	}
	// The policy is resolved before the download: nothing was fetched.
	if len(events) != 0 || slices.ContainsFunc(fx.store.Calls(), func(c string) bool { return strings.HasPrefix(c, "get ") }) {
		t.Errorf("downloaded without a policy: progress %v, target calls %v", events, fx.store.Calls())
	}
}

func TestRunJobMismatch(t *testing.T) {
	fx := newRestoreFixture(t, "other")
	got, events := fx.run(t, fx.runMsg())
	if got.GetOk() || got.GetError() != `archive belongs to job "other", not "app"; nothing was changed` {
		t.Fatalf("result = %+v", got)
	}
	if len(fx.touched()) != 0 {
		t.Errorf("engine touched: %v", fx.touched())
	}
	if !slices.Equal(events, []progressEvent{{"download", ""}}) {
		t.Errorf("progress = %v", events)
	}
}

func TestRunFailures(t *testing.T) {
	tests := []struct {
		name        string
		setup       func(fx *restoreFixture, m *agentpb.RestoreRun)
		wantErr     string
		leftStopped bool
		touched     []string
		// safety is true when the safety backup ran and must be recorded.
		safety bool
	}{
		{
			name:    "bad key",
			setup:   func(_ *restoreFixture, m *agentpb.RestoreRun) { m.FileKey = []byte("AGE-SECRET-KEY-NOT-A-KEY") },
			wantErr: "the key could not be read",
		},
		{
			name:    "job missing",
			setup:   func(_ *restoreFixture, m *agentpb.RestoreRun) { m.Job = "ghost" },
			wantErr: "job ghost not found on this host",
		},
		{
			name: "policy target unusable",
			setup: func(fx *restoreFixture, _ *agentpb.RestoreRun) {
				fx.policy.Policies[0].TargetIds = []string{"elsewhere"}
			},
			wantErr: "target elsewhere is not in the effective policy",
		},
		{
			name:    "archive differs from the recorded digest",
			setup:   func(_ *restoreFixture, m *agentpb.RestoreRun) { m.Source.ArchiveSha256 = strings.Repeat("0", 64) },
			wantErr: "archive does not match the digest the hub recorded for it; nothing was changed",
		},
		{
			name:    "archive made by another agent",
			setup:   func(_ *restoreFixture, m *agentpb.RestoreRun) { m.Source.SourceAgentId = "agent-2" },
			wantErr: `archive was made by agent "agent-1", not by agent-2; nothing was changed`,
		},
		{
			name: "safety backup fails",
			setup: func(fx *restoreFixture, _ *agentpb.RestoreRun) {
				fx.store.SetErr("put", errors.New("bucket full"))
			},
			wantErr: "safety backup failed; nothing was changed",
		},
		{
			name: "write fails",
			setup: func(fx *restoreFixture, _ *agentpb.RestoreRun) {
				fx.eng.RunHelperFunc = func(h dockerx.HelperSpec) (dockerx.ExecResult, error) {
					_, _ = io.Copy(io.Discard, h.Stdin)
					return dockerx.ExecResult{ExitCode: 1, Stderr: "no space left"}, nil
				}
			},
			wantErr: "containers left stopped: app-web", leftStopped: true,
			touched: []string{"stop app-web", "helper w1"}, safety: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newRestoreFixture(t, restoreJob)
			msg := fx.runMsg()
			tt.setup(fx, msg)
			got, _ := fx.run(t, msg)
			if got.GetOk() || !strings.Contains(got.GetError(), tt.wantErr) {
				t.Fatalf("error = %q, want %q", got.GetError(), tt.wantErr)
			}
			if got.GetContainersLeftStopped() != tt.leftStopped {
				t.Errorf("containers_left_stopped = %v", got.GetContainersLeftStopped())
			}
			if !slices.Equal(fx.touched(), tt.touched) {
				t.Errorf("engine = %v, want %v", fx.touched(), tt.touched)
			}
			if tt.safety && (got.GetSafetyArchiveKey() == "" || len(got.GetSafetyManifestJson()) == 0) {
				t.Errorf("safety backup not recorded: key %q, manifest %d bytes", got.GetSafetyArchiveKey(), len(got.GetSafetyManifestJson()))
			}
			if strings.Contains(got.GetError(), "NOT-A-KEY") || strings.Contains(got.GetError(), fx.key.String()) {
				t.Errorf("identity in error: %q", got.GetError())
			}
		})
	}
}

func TestRunWithoutProgress(t *testing.T) {
	fx := newRestoreFixture(t, restoreJob)
	if got := fx.h.Run(context.Background(), fx.runMsg(), nil); !got.GetOk() {
		t.Fatalf("result = %+v", got)
	}
}

func cacheContainer() dockerx.Container {
	return dockerx.Container{
		ID: "c1", Name: "app-cache", Image: "redis:7", Running: true,
		ComposeProject: "app", ComposeService: "cache", ComposeNumber: 1,
		Mounts: []dockerx.Mount{{Type: "volume", Name: "redis", Destination: "/redis"}},
		Labels: map[string]string{"hortix.job": restoreJob, "hortix.volumes": "redis"},
	}
}

// TestRunExpectedLines checks that the run executes only the plan the
// admin confirmed: a host that changed since planning fails the restore
// before anything is stopped or backed up.
func TestRunExpectedLines(t *testing.T) {
	const changed = "the host changed since the plan; plan again; nothing was changed"
	tests := []struct {
		name    string
		mutate  func(fx *restoreFixture, m *agentpb.RestoreRun)
		wantErr string
	}{
		{
			name:   "plan unchanged",
			mutate: func(*restoreFixture, *agentpb.RestoreRun) {},
		},
		{
			name:   "no expected lines (old hub)",
			mutate: func(_ *restoreFixture, m *agentpb.RestoreRun) { m.ExpectedLines = nil },
		},
		{
			name: "skipped service now present",
			mutate: func(fx *restoreFixture, _ *agentpb.RestoreRun) {
				fx.eng.Containers = append(fx.eng.Containers, cacheContainer())
			},
			wantErr: changed,
		},
		{
			name: "lines reordered",
			mutate: func(_ *restoreFixture, m *agentpb.RestoreRun) {
				slices.Reverse(m.ExpectedLines)
			},
			wantErr: changed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newRestoreFixture(t, restoreJob, dataEntry(), cacheEntry())
			planned := fx.h.Plan(context.Background(), fx.planMsg(true))
			if planned.GetError() != "" || len(planned.GetLines()) < 2 {
				t.Fatalf("planned = %+v", planned)
			}
			msg := fx.runMsg()
			msg.ExpectedLines = slices.Clone(planned.GetLines())
			tt.mutate(fx, msg)
			got, events := fx.run(t, msg)
			if tt.wantErr == "" {
				if !got.GetOk() {
					t.Fatalf("result = %+v", got)
				}
				return
			}
			if got.GetOk() || got.GetError() != tt.wantErr || got.GetContainersLeftStopped() {
				t.Fatalf("result = %+v, want error %q", got, tt.wantErr)
			}
			if len(fx.touched()) != 0 {
				t.Errorf("engine touched: %v", fx.touched())
			}
			if len(fx.store.Keys()) != 1 || got.GetSafetyArchiveKey() != "" {
				t.Errorf("safety backup uploaded: %v", fx.store.Keys())
			}
			if !slices.Equal(events, []progressEvent{{"download", ""}}) {
				t.Errorf("progress = %v", events)
			}
		})
	}
}
