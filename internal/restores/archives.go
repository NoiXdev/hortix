package restores

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/runs"
	"github.com/noixdev/hortix/internal/target"
)

// Archive kinds.
const (
	// KindBackup is an archive a backup run made.
	KindBackup = "backup"
	// KindPreRestore is the safety backup a restore made before it wrote.
	KindPreRestore = "pre-restore"
)

// preRestoreDir is the directory of the pre-restore archives below a job's
// archives.
const preRestoreDir = "pre-restore/"

// defaultListTimeout bounds the listing of one target when Lister.Timeout
// is zero.
const defaultListTimeout = 30 * time.Second

// Archive is one archive object on a target. Key is relative to the
// target's prefix; CreatedAt is the time in its name. RunID is the run that
// made it, when the run history knows it with its manifest; HasManifest
// tells whether the hub knows the archive's manifest (from that run, or
// from the restore that made a pre-restore archive).
type Archive struct {
	Key, TargetID, TargetName, Name, Kind string
	CreatedAt                             time.Time
	SizeBytes                             int64
	RunID                                 string
	HasManifest                           bool
}

// TargetError is a target whose archives could not be listed.
type TargetError struct {
	TargetID, TargetName, Error string
}

// Listing is the archives of a job on every target, newest first, and the
// targets that could not be listed.
type Listing struct {
	Archives     []Archive
	TargetErrors []TargetError
}

// Lister lists a job's archives straight from the storage targets of the
// catalogue. It only lists: it never reads or decrypts an archive. Targets
// builds a target from its spec (target.FromSpec); Timeout (0 is 30 s)
// bounds each target's listing.
type Lister struct {
	Catalog interface {
		ListTargets(ctx context.Context) ([]catalog.Target, error)
		TargetSpec(ctx context.Context, id string) (*agentpb.TargetSpec, error)
	}
	Runs interface {
		ArchiveRuns(ctx context.Context, key runs.JobKey) (map[string]string, error)
		Get(ctx context.Context, id uuid.UUID) (runs.Run, *agentpb.RunResult, error)
	}
	Store   *Store
	Targets func(*agentpb.TargetSpec) (target.Target, error)
	Timeout time.Duration
}

// List lists "<agent-id>/<job>/" on every catalogue target concurrently. It
// keeps the direct children that are archives of the job and the job's
// archives in "pre-restore/"; everything else there is ignored, as
// retention ignores it. A target that fails or times out is reported in
// TargetErrors and the others are listed still.
func (l *Lister) List(ctx context.Context, key runs.JobKey) (Listing, error) {
	targets, err := l.Catalog.ListTargets(ctx)
	if err != nil {
		return Listing{}, fmt.Errorf("list archives of %s/%s: %w", key.AgentID, key.Job, err)
	}
	history, err := l.Runs.ArchiveRuns(ctx, key)
	if err != nil {
		return Listing{}, fmt.Errorf("list archives of %s/%s: %w", key.AgentID, key.Job, err)
	}
	safety, err := l.Store.safetyKeys(ctx, key)
	if err != nil {
		return Listing{}, fmt.Errorf("list archives of %s/%s: %w", key.AgentID, key.Job, err)
	}

	type listed struct {
		objs []target.ObjectInfo
		err  error
	}
	prefix := key.AgentID.String() + "/" + key.Job + "/"
	results := make([]listed, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			objs, err := l.listTarget(ctx, t.ID, prefix)
			results[i] = listed{objs: objs, err: err}
		}()
	}
	wg.Wait()

	out := Listing{Archives: []Archive{}, TargetErrors: []TargetError{}}
	for i, t := range targets {
		if err := results[i].err; err != nil {
			out.TargetErrors = append(out.TargetErrors, TargetError{TargetID: t.ID, TargetName: t.Name, Error: err.Error()})
			continue
		}
		for _, obj := range results[i].objs {
			a, ok := archiveOf(obj, prefix, key.Job)
			if !ok {
				continue
			}
			a.TargetID, a.TargetName = t.ID, t.Name
			if a.Kind == KindBackup {
				a.RunID = history[a.Name]
			}
			a.HasManifest = a.RunID != "" || safety[a.Key]
			out.Archives = append(out.Archives, a)
		}
	}
	slices.SortFunc(out.Archives, func(a, b Archive) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(a.TargetName, b.TargetName), cmp.Compare(a.Key, b.Key))
	})
	slices.SortFunc(out.TargetErrors, func(a, b TargetError) int {
		return cmp.Or(cmp.Compare(a.TargetName, b.TargetName), cmp.Compare(a.TargetID, b.TargetID))
	})
	return out, nil
}

// listTarget lists prefix on target id within the timeout. It returns at
// the timeout even if the target does not heed its context.
func (l *Lister) listTarget(ctx context.Context, id, prefix string) ([]target.ObjectInfo, error) {
	timeout := l.Timeout
	if timeout <= 0 {
		timeout = defaultListTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type listed struct {
		objs []target.ObjectInfo
		err  error
	}
	done := make(chan listed, 1)
	go func() {
		objs, err := l.listSpec(ctx, id, prefix)
		done <- listed{objs, err}
	}()
	select {
	case r := <-done:
		return r.objs, r.err
	case <-ctx.Done():
		return nil, fmt.Errorf("list archives: %w", ctx.Err())
	}
}

func (l *Lister) listSpec(ctx context.Context, id, prefix string) ([]target.ObjectInfo, error) {
	spec, err := l.Catalog.TargetSpec(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load target: %w", err)
	}
	t, err := l.Targets(spec)
	if err != nil {
		return nil, fmt.Errorf("open target: %w", err)
	}
	objs, err := t.List(ctx, prefix)
	if err != nil {
		return nil, fmt.Errorf("list archives: %w", err)
	}
	return objs, nil
}

// archiveOf returns the archive obj is, if it is an archive of job directly
// below prefix or in its pre-restore directory.
func archiveOf(obj target.ObjectInfo, prefix, job string) (Archive, bool) {
	rel, ok := strings.CutPrefix(obj.Key, prefix)
	if !ok {
		return Archive{}, false
	}
	kind := KindBackup
	if name, pre := strings.CutPrefix(rel, preRestoreDir); pre {
		kind, rel = KindPreRestore, name
	}
	if strings.Contains(rel, "/") {
		return Archive{}, false
	}
	parsedJob, at, ok := archive.ParseName(rel)
	if !ok || parsedJob != job {
		return Archive{}, false
	}
	return Archive{Key: obj.Key, Name: rel, Kind: kind, CreatedAt: at, SizeBytes: obj.Size}, true
}

// ManifestFor returns the manifest of the archive under archiveKey (a key
// below "<agent-id>/<job>/" of key): from the run that made it, else from
// the restore whose safety backup it is. ErrNoManifest when neither knows
// it.
func (l *Lister) ManifestFor(ctx context.Context, key runs.JobKey, archiveKey string) ([]byte, error) {
	rel, ok := strings.CutPrefix(archiveKey, key.AgentID.String()+"/"+key.Job+"/")
	if !ok || rel == "" {
		return nil, ErrNoManifest
	}
	if !strings.Contains(rel, "/") {
		m, err := l.runManifest(ctx, key, rel)
		if err != nil || m != nil {
			return m, err
		}
	}
	m, ok, err := l.Store.SafetyManifest(ctx, archiveKey)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNoManifest
	}
	return m, nil
}

// runManifest returns the manifest of archive name from the run history;
// nil if it has none.
func (l *Lister) runManifest(ctx context.Context, key runs.JobKey, name string) ([]byte, error) {
	history, err := l.Runs.ArchiveRuns(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("find the run of %s: %w", name, err)
	}
	raw, ok := history[name]
	if !ok {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("find the run of %s: %w", name, err)
	}
	_, res, err := l.Runs.Get(ctx, id)
	if errors.Is(err, runs.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the run of %s: %w", name, err)
	}
	if m := res.GetManifestJson(); len(m) > 0 {
		return m, nil
	}
	return nil, nil
}
