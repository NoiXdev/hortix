package restore

import (
	"context"
	"errors"
	"fmt"
	"os"
	pathpkg "path"
	"reflect"
	"slices"
	"strings"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/dbcreds"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dump"
	"github.com/noixdev/hortix/internal/exclude"
)

// prepared is everything preflight resolved before anything is changed.
type prepared struct {
	dumpers map[string]dump.Dumper // by member ServiceKey
	toStop  []discovery.Member     // Stop containers that are running now
}

// preflight verifies the archive, checks that it matches the manifest the
// plan was built from, that the helper image is present and that database
// restores can complete, and resolves everything the writes need.
func (r *Restorer) preflight(ctx context.Context, p Plan, job discovery.Job, archivePath string, ids []age.Identity, m archive.Manifest) (prepared, error) {
	if err := verifyArchive(archivePath, ids, m); err != nil {
		return prepared{}, err
	}
	if err := r.checkHelperImage(ctx, p); err != nil {
		return prepared{}, err
	}
	if err := checkExcludes(p); err != nil {
		return prepared{}, err
	}
	current, err := r.eng.ListContainers(ctx)
	if err != nil {
		return prepared{}, fmt.Errorf("list containers: %w", err)
	}
	running := map[string]bool{}
	mounts := map[string][]dockerx.Mount{}
	for _, c := range current {
		running[c.ID] = c.Running
		mounts[c.ID] = c.Mounts
	}

	// containers recreated since the plan was built have new IDs: refuse
	// before anything is changed
	check := func(mem discovery.Member) error {
		if _, ok := running[mem.Container.ID]; !ok {
			return fmt.Errorf("container %s changed since the plan was built; plan again", containerName(mem))
		}
		return nil
	}
	for _, s := range p.Steps {
		if err := check(s.Member); err != nil {
			return prepared{}, err
		}
	}
	for _, name := range p.Stop {
		for _, mem := range job.Members {
			if containerName(mem) == name {
				if err := check(mem); err != nil {
					return prepared{}, err
				}
			}
		}
	}

	for _, s := range p.Steps {
		if err := checkDestination(s, mounts[s.Member.Container.ID]); err != nil {
			return prepared{}, err
		}
	}

	pre := prepared{dumpers: map[string]dump.Dumper{}}
	for _, s := range p.Steps {
		if !isDBKind(s.Entry.Kind) {
			continue
		}
		mem := s.Member
		if _, done := pre.dumpers[mem.ServiceKey]; done {
			continue
		}
		if !running[mem.Container.ID] {
			return prepared{}, fmt.Errorf("database container %s is not running", containerName(mem))
		}
		cred, err := dbcreds.Resolve(ctx, r.eng, mem.Container, mem.Spec.Job, *mem.Spec.DB, r.lookup)
		if err != nil {
			return prepared{}, fmt.Errorf("resolve credentials for %s: %w", containerName(mem), err)
		}
		d, err := dump.New(mem.Spec.DB.Kind, r.eng, mem.Container.ID, cred)
		if err != nil {
			return prepared{}, fmt.Errorf("prepare database restore for %s: %w", containerName(mem), err)
		}
		pre.dumpers[mem.ServiceKey] = d
	}
	if err := precheckDatabases(ctx, p, pre.dumpers); err != nil {
		return prepared{}, err
	}
	for _, name := range p.Stop {
		var found bool
		for _, mem := range job.Members {
			if containerName(mem) == name {
				found = true
				if running[mem.Container.ID] {
					pre.toStop = append(pre.toStop, mem)
				}
			}
		}
		if !found {
			return prepared{}, fmt.Errorf("container %s is not part of job %s", name, job.Name)
		}
	}
	return pre, nil
}

// checkDestination verifies that the directory a volume or path step writes
// to still exists in the container: a volume needs a mount at its
// destination, a path needs a mount at it or above it. The helper would only
// notice after containers are stopped.
func checkDestination(s Step, mounts []dockerx.Mount) error {
	var dest string
	switch s.Entry.Kind {
	case archive.KindVolume:
		dest = s.Entry.MountDestination
	case archive.KindPath:
		dest = s.Entry.Name
	default:
		return nil
	}
	dest = pathpkg.Clean(dest)
	covered := slices.ContainsFunc(mounts, func(m dockerx.Mount) bool {
		d := pathpkg.Clean(m.Destination)
		if s.Entry.Kind == archive.KindVolume {
			return d == dest
		}
		return d == dest || d == "/" || strings.HasPrefix(dest, d+"/")
	})
	if !covered {
		return fmt.Errorf("destination %s no longer exists in %s", dest, containerName(s.Member))
	}
	return nil
}

// checkHelperImage makes sure the helper image is present before a plan
// that writes volumes or paths changes anything.
func (r *Restorer) checkHelperImage(ctx context.Context, p Plan) error {
	if !slices.ContainsFunc(p.Steps, func(s Step) bool { return !isDBKind(s.Entry.Kind) }) {
		return nil
	}
	ok, err := r.eng.ImageExists(ctx, r.helperImage)
	if err != nil {
		return fmt.Errorf("check helper image: %w", err)
	}
	if !ok {
		return fmt.Errorf("helper image %s not found locally; pull it or set HORTIX_HELPER_IMAGE", r.helperImage)
	}
	return nil
}

// checkExcludes validates the hortix.exclude patterns the helper gets as
// --keep; the helper would only reject them after containers are stopped.
func checkExcludes(p Plan) error {
	for _, s := range p.Steps {
		if isDBKind(s.Entry.Kind) {
			continue
		}
		if err := exclude.Validate(s.Member.Spec.Exclude); err != nil {
			return fmt.Errorf("hortix.exclude of %s: %w", containerName(s.Member), err)
		}
	}
	return nil
}

// precheckDatabases asks every database member that gets a dump restored
// whether the restore can complete (see dump.Dumper.RestorePrecheck), so a
// database is never dropped by a restore that cannot recreate it.
func precheckDatabases(ctx context.Context, p Plan, dumpers map[string]dump.Dumper) error {
	dbs := map[string][]string{} // database names by member ServiceKey
	var order []Step
	for _, s := range p.Steps {
		if s.Entry.Kind != archive.KindDB {
			continue
		}
		if _, seen := dbs[s.Member.ServiceKey]; !seen {
			order = append(order, s)
		}
		dbs[s.Member.ServiceKey] = append(dbs[s.Member.ServiceKey], s.Entry.Name)
	}
	for _, s := range order {
		err := dumpers[s.Member.ServiceKey].RestorePrecheck(ctx)
		switch {
		case errors.Is(err, dump.ErrCannotCreateDatabase):
			return fmt.Errorf("%w; the restore would drop %s and fail", err, strings.Join(dbs[s.Member.ServiceKey], ", "))
		case err != nil:
			return fmt.Errorf("check database restore for %s: %w", containerName(s.Member), err)
		}
	}
	return nil
}

func verifyArchive(path string, ids []age.Identity, m archive.Manifest) error {
	f, err := os.Open(path) //nolint:gosec // path chosen by the operator
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer func() { _ = f.Close() }()
	got, err := archive.Verify(f, ids)
	if err != nil {
		return fmt.Errorf("verify archive: %w", err)
	}
	if !sameManifest(got, m) {
		return errors.New("archive does not match the planned manifest")
	}
	return nil
}

func sameManifest(a, b archive.Manifest) bool {
	return a.Format == b.Format && a.AgentID == b.AgentID && a.Job == b.Job &&
		a.CreatedAt.Equal(b.CreatedAt) && reflect.DeepEqual(a.Entries, b.Entries)
}
