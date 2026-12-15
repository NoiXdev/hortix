package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"time"

	"filippo.io/age"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/backup"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/jobrun"
	"github.com/noixdev/hortix/internal/restore"
	"github.com/noixdev/hortix/internal/retention"
	"github.com/noixdev/hortix/internal/target"
)

// errBadKey is the only error a malformed file key gives; it never echoes
// the input.
var errBadKey = errors.New("the key could not be read")

// errHostChanged fails a run whose plan no longer reads as the one the
// admin confirmed (RestoreRun.expected_lines).
var errHostChanged = errors.New("the host changed since the plan; plan again; nothing was changed")

// RestoreHandler plans and runs restores the hub asks for, with the restore
// engine of internal/restore.
//
// The archive file key of a request (it opens that archive only) is taken
// from the message, used for that request only and never logged, stored or
// put into an error. Targets builds
// a target from its spec; Discover lists the jobs of this host; Policy
// returns the cached effective policy, whose job policy supplies the targets,
// recipients and database credentials of the safety backup. AgentName and
// Version are recorded in the safety archive's manifest. Now defaults to
// time.Now and Log (nil discards) receives one line per request.
type RestoreHandler struct {
	Engine      dockerx.Engine
	ScratchDir  string
	AgentID     string
	AgentName   string
	Version     string
	HelperImage string
	Targets     func(*agentpb.TargetSpec) (target.Target, error)
	Discover    func(ctx context.Context) ([]discovery.Job, error)
	Policy      func() *agentpb.EffectivePolicy // current cached policy
	Now         func() time.Time
	Log         *slog.Logger
}

func (h *RestoreHandler) now() time.Time {
	if h.Now == nil {
		return time.Now()
	}
	return h.Now()
}

func (h *RestoreHandler) log() *slog.Logger {
	if h.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Log
}

// Plan works out what restoring m would do, without changing anything. On
// failure only restore_id and error are set.
func (h *RestoreHandler) Plan(ctx context.Context, m *agentpb.RestorePlan) *agentpb.RestorePlanned {
	out := &agentpb.RestorePlanned{RestoreId: m.GetRestoreId()}
	manifest, plan, err := h.plan(ctx, m)
	if err != nil {
		out.Error = err.Error()
		h.log().Info("restore planned", "restore_id", m.GetRestoreId(), "job", m.GetJob(), "error", out.GetError())
		return out
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		out.Error = fmt.Sprintf("encode manifest: %v", err)
		return out
	}
	out.ManifestJson = raw
	out.Lines = restore.Describe(plan)
	out.Stop = plan.Stop
	for _, e := range plan.Unmapped {
		out.Unmapped = append(out.Unmapped, e.Path)
	}
	h.log().Info("restore planned", "restore_id", m.GetRestoreId(), "job", m.GetJob(), "error", "")
	return out
}

func (h *RestoreHandler) plan(ctx context.Context, m *agentpb.RestorePlan) (archive.Manifest, restore.Plan, error) {
	src := m.GetSource()
	job, err := h.findJob(ctx, m.GetJob())
	if err != nil {
		return archive.Manifest{}, restore.Plan{}, err
	}
	// A key sent along is parsed even when the manifest is known, so a
	// malformed key fails the plan rather than the run. A well-formed but
	// wrong key only fails at verify, during Run.
	var ids []age.Identity
	if len(m.GetFileKey()) > 0 || len(src.GetManifestJson()) == 0 {
		if ids, err = parseFileKey(m.GetFileKey()); err != nil {
			return archive.Manifest{}, restore.Plan{}, err
		}
	}
	var manifest archive.Manifest
	if raw := src.GetManifestJson(); len(raw) > 0 {
		if manifest, err = archive.DecodeManifest(bytes.NewReader(raw)); err != nil {
			return archive.Manifest{}, restore.Plan{}, err
		}
	} else {
		local, release, err := h.download(ctx, src)
		if err != nil {
			return archive.Manifest{}, restore.Plan{}, err
		}
		manifest, err = restore.ReadManifestFile(local, ids)
		release()
		if err != nil {
			return archive.Manifest{}, restore.Plan{}, err
		}
	}
	if err := checkArchive(manifest, job.Name, src.GetSourceAgentId()); err != nil {
		return archive.Manifest{}, restore.Plan{}, err
	}
	plan, err := restore.BuildPlan(manifest, job, selection(m.GetSelection()))
	if err != nil {
		return archive.Manifest{}, restore.Plan{}, err
	}
	return manifest, plan, nil
}

// Run executes the restore m asks for, safety backup first, and reports
// each stage to progress (nil ignores them). When m carries the confirmed
// plan lines, a plan that reads differently now fails the run before any
// change. The job lock is held from
// before the safety backup to the end; the downloaded archive is always
// removed.
func (h *RestoreHandler) Run(ctx context.Context, m *agentpb.RestoreRun, progress func(stage, detail string)) *agentpb.RestoreResult {
	if progress == nil {
		progress = func(string, string) {}
	}
	res := &agentpb.RestoreResult{RestoreId: m.GetRestoreId(), StartedAt: timestamppb.New(h.now())}
	err := h.run(ctx, m, progress, res)
	res.FinishedAt = timestamppb.New(h.now())
	if err != nil {
		res.Error = err.Error()
		res.ContainersLeftStopped = errors.Is(err, restore.ErrLeftStopped)
	} else {
		res.Ok = true
	}
	h.log().Info("restore finished", "restore_id", m.GetRestoreId(), "job", m.GetJob(),
		"ok", res.GetOk(), "containers_left_stopped", res.GetContainersLeftStopped(), "error", res.GetError())
	return res
}

func (h *RestoreHandler) run(ctx context.Context, m *agentpb.RestoreRun, progress func(stage, detail string), res *agentpb.RestoreResult) error {
	ids, err := parseFileKey(m.GetFileKey())
	if err != nil {
		return err
	}
	job, err := h.findJob(ctx, m.GetJob())
	if err != nil {
		return err
	}
	// The policy is resolved first, so a job without one fails before the
	// download.
	p := h.Policy()
	pol, ok := ResolvePolicy(p, job.Name)
	if !ok {
		return fmt.Errorf("no policy applies to job %s; the safety backup needs a target", job.Name)
	}
	progress("download", "")
	local, release, err := h.download(ctx, m.GetSource())
	if errors.Is(err, errDigestMismatch) {
		return fmt.Errorf("%w; nothing was changed", err)
	}
	if err != nil {
		return err
	}
	defer release()
	manifest, err := restore.ReadManifestFile(local, ids)
	if err != nil {
		return err
	}
	if err := checkArchive(manifest, job.Name, m.GetSource().GetSourceAgentId()); err != nil {
		return fmt.Errorf("%w; nothing was changed", err)
	}
	plan, err := restore.BuildPlan(manifest, job, selection(m.GetSelection()))
	if err != nil {
		return err
	}
	if want := m.GetExpectedLines(); len(want) > 0 && !slices.Equal(restore.Describe(plan), want) {
		return errHostChanged
	}
	lock, err := backup.LockJob(h.ScratchDir, job.Name)
	if errors.Is(err, backup.ErrJobBusy) {
		return fmt.Errorf("job %s is busy; nothing was changed", job.Name)
	}
	if err != nil {
		return fmt.Errorf("lock job %s: %w", job.Name, err)
	}
	defer func() { _ = lock.Unlock() }()

	safety, err := h.safety(p, pol, lock, res)
	if err != nil {
		return fmt.Errorf("prepare the safety backup: %w; nothing was changed", err)
	}
	r := restore.NewRestorer(h.Engine, h.HelperImage, credentialLookup(p), safety)
	r.Progress = progress
	return r.Execute(ctx, plan, job, local, ids, manifest)
}

// safety returns the pre-restore backup of the job under pol: encrypted to
// the policy's recipients (the hub's among them), uploaded to pol's targets
// under the pre-restore prefix and run under the held job lock. It records
// the archive key and manifest in res.
func (h *RestoreHandler) safety(p *agentpb.EffectivePolicy, pol *agentpb.PolicySpec, held *backup.Lock, res *agentpb.RestoreResult) (restore.SafetyBackup, error) {
	recipients, err := parseRecipients(p.GetRecipients())
	if err != nil {
		return nil, err
	}
	_, targets, err := policyTargets(h.Targets, pol, p)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, j discovery.Job) error {
		runner := backup.NewRunner(h.Engine, backup.Options{
			AgentID: h.AgentID, AgentName: h.AgentName, HortixVersion: h.Version, ScratchDir: h.ScratchDir,
			Recipients: recipients, RecipientLines: recipientLines(p.GetRecipients()), Lookup: credentialLookup(p), Now: h.Now, HeldLock: held,
		})
		out, err := jobrun.Execute(ctx, runner, j, targets, retention.Policy{}, jobrun.ExecOptions{
			AgentID: h.AgentID, PreRestore: true, Now: h.Now,
		})
		// jobrun keeps the archive when an upload failed; the agent has no
		// re-upload path, so it would only fill the scratch volume.
		if path := out.Backup.ArchivePath; path != "" {
			if rerr := os.Remove(path); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
				h.log().Warn("restore: cannot remove the local safety archive", "restore_id", res.GetRestoreId(), "path", path, "err", rerr)
			}
		}
		if err != nil {
			return err
		}
		res.SafetyArchiveKey = target.PreRestoreKey(h.AgentID, j.Name, out.Backup.ArchiveName)
		res.SafetyArchiveSha256 = out.Backup.SHA256
		if raw, err := json.Marshal(out.Backup.Manifest); err != nil {
			h.log().Warn("restore: cannot encode the safety manifest", "restore_id", res.GetRestoreId(), "err", err)
		} else {
			res.SafetyManifestJson = raw
		}
		return nil
	}, nil
}

func (h *RestoreHandler) findJob(ctx context.Context, name string) (discovery.Job, error) {
	jobs, err := h.Discover(ctx)
	if err != nil {
		return discovery.Job{}, fmt.Errorf("discover jobs: %w", err)
	}
	for _, j := range jobs {
		if j.Name == name {
			return j, nil
		}
	}
	return discovery.Job{}, fmt.Errorf("job %s not found on this host", name)
}

// download fetches the archive of src into the scratch directory; release
// removes it.
func (h *RestoreHandler) download(ctx context.Context, src *agentpb.RestoreSource) (string, func(), error) {
	t, err := h.Targets(src.GetTarget())
	if err != nil {
		return "", nil, fmt.Errorf("create target %s: %w", src.GetTarget().GetId(), err)
	}
	key := src.GetArchiveKey()
	rc, err := t.Get(ctx, key)
	if errors.Is(err, target.ErrNotFound) {
		return "", nil, fmt.Errorf("archive %s not found on target %s", key, t.Name())
	}
	if err != nil {
		return "", nil, fmt.Errorf("fetch archive %s: %w", key, err)
	}
	local, release, err := backup.Download(rc, h.ScratchDir)
	if err != nil {
		return "", nil, err
	}
	if want := src.GetArchiveSha256(); want != "" {
		got, err := archive.FileSHA256(local)
		if err != nil {
			release()
			return "", nil, err
		}
		if got != want {
			release()
			return "", nil, errDigestMismatch
		}
	}
	return local, release, nil
}

// errDigestMismatch refuses a downloaded archive whose SHA-256 is not the
// one the producing agent reported: it was replaced on the target.
var errDigestMismatch = errors.New("archive does not match the digest the hub recorded for it")

// parseFileKey turns the request's archive file key into the identity
// that opens that archive only. Its error never carries the input.
func parseFileKey(raw []byte) ([]age.Identity, error) {
	id, err := archive.FileKeyIdentity(raw)
	if err != nil {
		return nil, errBadKey
	}
	return []age.Identity{id}, nil
}

// checkArchive refuses an archive of another job, or one whose manifest
// names another agent than sourceAgent (when the hub sent one).
func checkArchive(m archive.Manifest, job, sourceAgent string) error {
	if m.Job != job {
		return fmt.Errorf("archive belongs to job %q, not %q", m.Job, job)
	}
	if sourceAgent != "" && m.AgentID != sourceAgent {
		return fmt.Errorf("archive was made by agent %q, not by %s", m.AgentID, sourceAgent)
	}
	return nil
}

func selection(s *agentpb.RestoreSelection) restore.Selection {
	return restore.Selection{All: s.GetAll(), Paths: s.GetPaths(), IncludeGlobals: s.GetIncludeGlobals()}
}
