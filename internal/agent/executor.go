package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/backup"
	"github.com/noixdev/hortix/internal/dbcreds"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/jobrun"
	"github.com/noixdev/hortix/internal/retention"
	"github.com/noixdev/hortix/internal/target"
)

// Executor runs one backup job with the Plan 1 runner and uploads the
// archive to the targets of the job's policy.
//
// HelperImage is the image for helper containers; backups do not use it.
// Targets builds a target from its spec. Now defaults to time.Now and Log
// (nil discards) receives one line per run. OnStart, when set, is called once
// the job lock is held and before anything else happens; it is not called for
// a run skipped because the job is busy.
type Executor struct {
	Engine                                      dockerx.Engine
	ScratchDir, AgentID, AgentName, HelperImage string
	Version                                     string
	Targets                                     func(spec *agentpb.TargetSpec) (target.Target, error)
	Now                                         func() time.Time
	Log                                         *slog.Logger
	OnStart                                     func(runID, job string, trigger agentpb.Trigger, startedAt time.Time)
}

func (e *Executor) now() time.Time {
	if e.Now == nil {
		return time.Now()
	}
	return e.Now()
}

func (e *Executor) log() *slog.Logger {
	if e.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return e.Log
}

// Run backs up job under pol, whose targets, recipients and credentials come
// from p. It never returns nil and never panics on a bad policy: every
// failure is a result with status FAILED.
//
//   - The job is busy (its lock is held): SKIPPED_BUSY, nothing runs.
//   - Every target got the archive: OK, even when retention failed on one
//     (that target's error is set and repeated in warnings).
//   - At least one target got it and at least one did not: PARTIAL.
//   - Anything else: FAILED.
//
// A job with discovery problems is backed up without retention, so an
// incomplete archive never rotates out complete ones.
func (e *Executor) Run(ctx context.Context, job discovery.Job, pol *agentpb.PolicySpec, p *agentpb.EffectivePolicy, trigger agentpb.Trigger) *agentpb.RunResult {
	started := e.now()
	r := &agentpb.RunResult{
		RunId: uuid.NewString(), Job: job.Name, Trigger: trigger,
		StartedAt: timestamppb.New(started), Problems: problemsPB(job.Problems),
	}
	lock, err := backup.LockJob(e.ScratchDir, job.Name)
	if err != nil {
		r.Status = agentpb.Status_STATUS_FAILED
		if errors.Is(err, backup.ErrJobBusy) {
			r.Status = agentpb.Status_STATUS_SKIPPED_BUSY
		}
		return e.finish(r, err)
	}
	defer func() { _ = lock.Unlock() }()
	if e.OnStart != nil {
		e.OnStart(r.GetRunId(), job.Name, trigger, started)
	}

	recipients, err := parseRecipients(p.GetRecipients())
	if err != nil {
		r.Status = agentpb.Status_STATUS_FAILED
		return e.finish(r, err)
	}
	specs, targets, err := policyTargets(e.Targets, pol, p)
	if err != nil {
		r.Status = agentpb.Status_STATUS_FAILED
		return e.finish(r, err)
	}
	runner := backup.NewRunner(e.Engine, backup.Options{
		AgentID: e.AgentID, AgentName: e.AgentName, HortixVersion: e.Version, ScratchDir: e.ScratchDir,
		Recipients: recipients, RecipientLines: recipientLines(p.GetRecipients()), Lookup: credentialLookup(p), Now: e.Now, HeldLock: lock,
	})
	keep := retention.Policy{
		KeepLast: int(pol.GetKeepLast()), KeepDaily: int(pol.GetKeepDaily()),
		KeepWeekly: int(pol.GetKeepWeekly()), KeepMonthly: int(pol.GetKeepMonthly()),
	}
	out, err := jobrun.Execute(ctx, runner, job, targets, keep, jobrun.ExecOptions{
		AgentID: e.AgentID, Now: e.Now, SkipRetention: len(job.Problems) > 0,
	})
	fillOutcome(r, specs, out)
	e.removeLocalArchive(r, out.Backup.ArchivePath)
	_ = lock.Unlock()
	if r.GetStatus() == agentpb.Status_STATUS_OK {
		err = nil // a retention failure is a warning only
	}
	return e.finish(r, err)
}

// removeLocalArchive deletes an archive jobrun kept because not every target
// got it. The agent has no re-upload path, so a kept archive would only fill
// the scratch volume until every job fails its free-space check. A failed
// removal is a warning.
func (e *Executor) removeLocalArchive(r *agentpb.RunResult, path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		msg := fmt.Sprintf("remove local archive %s: %v", path, err)
		r.Warnings = append(r.Warnings, msg)
		e.log().Warn("backup run: cannot remove local archive", "job", r.GetJob(), "run_id", r.GetRunId(), "path", path, "err", err)
	}
}

// finish stamps the end time and the error text and logs the run. Plan 1
// errors never carry secrets.
func (e *Executor) finish(r *agentpb.RunResult, err error) *agentpb.RunResult {
	r.FinishedAt = timestamppb.New(e.now())
	if err != nil {
		r.Error = err.Error()
	}
	e.log().Info("backup run finished", "job", r.GetJob(), "run_id", r.GetRunId(),
		"trigger", r.GetTrigger().String(), "status", r.GetStatus().String(), "error", r.GetError())
	return r
}

// parseRecipients accepts X25519 and post-quantum hybrid recipients. Having
// none is an error: archives are never written unencrypted.
func parseRecipients(lines []string) ([]age.Recipient, error) {
	if len(lines) == 0 {
		return nil, errors.New("no encryption recipients in the policy")
	}
	rs, err := age.ParseRecipients(strings.NewReader(strings.Join(lines, "\n"))) //nolint:staticcheck // deliberate: X25519 recipients are the default kind
	if err != nil {
		return nil, fmt.Errorf("parse recipients: %w", err)
	}
	if len(rs) == 0 {
		return nil, errors.New("no encryption recipients in the policy")
	}
	return rs, nil
}

// recipientLines returns the trimmed, non-empty lines of a recipient list, as
// recorded in the manifest of the archives encrypted to them.
func recipientLines(lines []string) []string {
	var out []string
	for _, l := range lines {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// policyTargets builds pol's targets, in order, from p's target specs.
func policyTargets(build func(*agentpb.TargetSpec) (target.Target, error), pol *agentpb.PolicySpec, p *agentpb.EffectivePolicy) ([]*agentpb.TargetSpec, []target.Target, error) {
	ids := pol.GetTargetIds()
	if len(ids) == 0 {
		return nil, nil, fmt.Errorf("policy %s has no targets", pol.GetId())
	}
	byID := make(map[string]*agentpb.TargetSpec, len(p.GetTargets()))
	for _, s := range p.GetTargets() {
		byID[s.GetId()] = s
	}
	specs := make([]*agentpb.TargetSpec, 0, len(ids))
	targets := make([]target.Target, 0, len(ids))
	for _, id := range ids {
		spec, ok := byID[id]
		if !ok {
			return nil, nil, fmt.Errorf("target %s is not in the effective policy", id)
		}
		t, err := build(spec)
		if err != nil {
			return nil, nil, fmt.Errorf("create target %s: %w", id, err)
		}
		specs = append(specs, spec)
		targets = append(targets, t)
	}
	return specs, targets, nil
}

// fillOutcome copies jobrun's outcome into r and sets the status. specs and
// out.Targets are in the same order (jobrun keeps the order of its targets).
func fillOutcome(r *agentpb.RunResult, specs []*agentpb.TargetSpec, out jobrun.Outcome) {
	b := out.Backup
	r.ArchiveName, r.SizeBytes, r.ArchiveSha256 = b.ArchiveName, b.Size, b.SHA256
	for _, s := range b.Steps {
		r.Steps = append(r.Steps, &agentpb.Step{Name: s.Name, Ok: s.OK, Message: s.Message, DurationMs: s.Duration.Milliseconds()})
	}
	r.Warnings = append(r.Warnings, out.Warnings...)
	uploaded := 0
	for i, tr := range out.Targets {
		to := &agentpb.TargetOutcome{Uploaded: tr.Uploaded, DeletedCount: int32(len(tr.Deleted))} //nolint:gosec // bounded by the archives of one job
		if i < len(specs) {
			to.TargetId = specs[i].GetId()
		}
		if tr.Err != nil {
			to.Error = tr.Err.Error()
		}
		if tr.Uploaded {
			uploaded++
			if tr.Err != nil {
				r.Warnings = append(r.Warnings, to.GetError())
			}
		}
		r.Targets = append(r.Targets, to)
	}
	switch {
	case uploaded > 0 && uploaded == len(specs):
		r.Status = agentpb.Status_STATUS_OK
	case uploaded > 0:
		r.Status = agentpb.Status_STATUS_PARTIAL
	default:
		r.Status = agentpb.Status_STATUS_FAILED
	}
	if uploaded > 0 {
		if raw, err := json.Marshal(b.Manifest); err == nil {
			r.ManifestJson = raw
		}
	}
}

func problemsPB(ps []discovery.Problem) []*agentpb.Problem {
	out := make([]*agentpb.Problem, 0, len(ps))
	for _, p := range ps {
		out = append(out, &agentpb.Problem{Container: p.Container, Label: p.Label, Message: p.Message})
	}
	return out
}

// releaseHint says how a credential is released to a job.
const releaseHint = "allow it for this job on the hub, or list the job under the credential's jobs in the standalone config"

// credentialLookup resolves hortix.db.credential ids from p's credentials.
// A credential is released only to the jobs it lists, and one that lists
// none to no job, so a container of another job on this host that names it
// does not get the password. Its errors name the id and job only, never
// the password.
func credentialLookup(p *agentpb.EffectivePolicy) dbcreds.Lookup {
	return func(_ context.Context, job, id string) (dbcreds.Credentials, error) {
		for _, c := range p.GetCredentials() {
			if c.GetId() != id {
				continue
			}
			if !slices.Contains(c.GetJobs(), job) {
				return dbcreds.Credentials{}, fmt.Errorf("credential %s is not released for job %s: %s", id, job, releaseHint)
			}
			return dbcreds.Credentials{User: c.GetUser(), Password: c.GetPassword()}, nil
		}
		return dbcreds.Credentials{}, fmt.Errorf("credential %s is not available on this agent: %s", id, releaseHint)
	}
}
