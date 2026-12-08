// Package jobrun runs a backup job end to end: archive it with the backup
// runner, upload the archive to every target, apply retention per target and
// remove the local archive.
package jobrun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/backup"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/retention"
	"github.com/noixdev/hortix/internal/target"
)

const preRestoreDir = "pre-restore/"

// TargetResult is the outcome for one target. Uploaded is true once the
// archive is stored, even if retention failed afterwards (Err is then set).
type TargetResult struct {
	Target   string
	Uploaded bool
	Deleted  []string
	Err      error
}

// Outcome describes a run. Warnings lists failed backup steps that did not
// fail the run (for example a failing post hook) and local cleanup problems.
type Outcome struct {
	Backup   backup.Result
	Targets  []TargetResult
	Warnings []string
}

// ExecOptions configure Execute. PreRestore uploads under
// target.PreRestoreKey and skips GFS retention. SkipRetention uploads but
// deletes nothing (a job with label problems must not rotate out complete
// archives). KeepLocal keeps the local archive after successful uploads.
type ExecOptions struct {
	AgentID                              string
	KeepLocal, PreRestore, SkipRetention bool
	Now                                  func() time.Time
}

// Execute backs up job and uploads the archive to every target, in order.
//
// If the backup fails nothing is uploaded and its error is returned. Upload
// and retention failures are recorded per target and do not stop the other
// targets; the returned error then reads "N of M targets failed" and wraps the
// individual errors. The local archive is removed only when every upload
// succeeded and KeepLocal is false; otherwise it stays and Outcome.Backup.
// ArchivePath names it. Without targets the archive is kept as well.
func Execute(ctx context.Context, r *backup.Runner, job discovery.Job, targets []target.Target, p retention.Policy, o ExecOptions) (Outcome, error) {
	now := o.Now
	if now == nil {
		now = time.Now
	}
	res, err := r.Run(ctx, job)
	out := Outcome{Backup: res, Warnings: failedSteps(res)}
	if err != nil {
		return out, fmt.Errorf("back up job %s: %w", job.Name, err)
	}

	key := target.ArchiveKey(o.AgentID, res.Job, res.ArchiveName)
	if o.PreRestore {
		key = target.PreRestoreKey(o.AgentID, res.Job, res.ArchiveName)
	}

	var errs []error
	allUploaded := true
	for _, t := range targets {
		tr := TargetResult{Target: t.Name()}
		if err := upload(ctx, t, key, res.ArchivePath); err != nil {
			allUploaded = false
			tr.Err = fmt.Errorf("upload to target %s: %w", t.Name(), err)
		} else {
			tr.Uploaded = true
			if !o.PreRestore && !o.SkipRetention {
				tr.Deleted, err = ApplyRetention(ctx, t, o.AgentID, res.Job, p, now())
				if err != nil {
					tr.Err = fmt.Errorf("apply retention on target %s: %w", t.Name(), err)
				}
			}
		}
		if tr.Err != nil {
			errs = append(errs, tr.Err)
		}
		out.Targets = append(out.Targets, tr)
	}

	if allUploaded && len(targets) > 0 && !o.KeepLocal {
		if err := os.Remove(res.ArchivePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			out.Warnings = append(out.Warnings, fmt.Sprintf("remove local archive %s: %v", res.ArchivePath, err))
		} else {
			out.Backup.ArchivePath = ""
		}
	}

	if len(errs) > 0 {
		failed := 0
		for _, tr := range out.Targets {
			if tr.Err != nil {
				failed++
			}
		}
		return out, fmt.Errorf("%d of %d targets failed: %w", failed, len(targets), errors.Join(errs...))
	}
	return out, nil
}

// upload sends the file at path to t with a fresh reader.
func upload(ctx context.Context, t target.Target, key, path string) error {
	f, err := os.Open(path) //nolint:gosec // path is the archive the runner just wrote
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat archive: %w", err)
	}
	return t.Put(ctx, key, f, st.Size())
}

func failedSteps(res backup.Result) []string {
	var out []string
	for _, s := range res.Steps {
		if !s.OK {
			out = append(out, fmt.Sprintf("step %q failed: %s", s.Name, s.Message))
		}
	}
	return out
}

// ApplyRetention applies the GFS policy to the archives of job under
// <agentID>/<job>/ on t and removes pre-restore archives older than
// retention.PreRestoreTTL. It returns the deleted keys.
//
// Only direct children whose name parses with archive.ParseName and whose
// parsed job equals job take part in GFS; pre-restore objects are judged by
// the time in their name, not their modification time. Everything else is left
// alone. A failed delete does not stop the others; the errors are joined.
func ApplyRetention(ctx context.Context, t target.Target, agentID, job string, p retention.Policy, now time.Time) ([]string, error) {
	prefix := agentID + "/" + job + "/"
	objs, err := t.List(ctx, prefix)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", prefix, err)
	}

	var items []retention.Item
	var expired []string
	for _, obj := range objs {
		rel, ok := strings.CutPrefix(obj.Key, prefix)
		if !ok {
			continue
		}
		if name, pre := strings.CutPrefix(rel, preRestoreDir); pre {
			if parsedJob, at, ok := archive.ParseName(name); ok && parsedJob == job && now.Sub(at) > retention.PreRestoreTTL {
				expired = append(expired, obj.Key)
			}
			continue
		}
		if strings.Contains(rel, "/") {
			continue
		}
		if parsedJob, at, ok := archive.ParseName(rel); ok && parsedJob == job {
			items = append(items, retention.Item{Key: obj.Key, Time: at})
		}
	}

	_, drop := retention.Select(items, p)
	for _, it := range drop {
		expired = append(expired, it.Key)
	}

	var deleted []string
	var errs []error
	for _, key := range expired {
		if err := t.Delete(ctx, key); err != nil {
			errs = append(errs, fmt.Errorf("delete %s: %w", key, err))
			continue
		}
		deleted = append(deleted, key)
	}
	return deleted, errors.Join(errs...)
}
