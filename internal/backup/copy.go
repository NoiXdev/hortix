package backup

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/exclude"
)

func (rn *run) copies(ctx context.Context, w *archive.Writer) error {
	for _, m := range rn.job.Members {
		if err := rn.copyMember(ctx, w, m); err != nil {
			return err
		}
	}
	return nil
}

// copyMember copies the volumes and paths of m, stopping it around the copy
// when requested. Only a container that is running right before the stop is
// stopped, and only a container this run stopped is started again.
//
// Stop and start run on fresh contexts that survive cancellation of ctx: a
// client call aborted mid-stop would leave the daemon to finish the stop
// after our start had already been a no-op. A cancellation during the stop
// aborts the run once the stop has returned; the container is started again.
func (rn *run) copyMember(ctx context.Context, w *archive.Writer, m discovery.Member) (err error) {
	if len(m.Volumes)+len(m.Paths) == 0 {
		return nil
	}
	if m.Spec.Stop {
		stopped := false
		defer func() {
			if !stopped {
				return
			}
			sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restartTimeout)
			defer cancel()
			if serr := rn.step(sctx, "start "+m.ServiceKey, func() (string, error) {
				return "", rn.eng.Start(sctx, m.Container.ID)
			}); serr != nil {
				err = errors.Join(err, serr)
			}
		}()
		if err := rn.step(ctx, "stop "+m.ServiceKey, func() (string, error) {
			running, err := rn.running(ctx, m.Container)
			if err != nil {
				return "", err
			}
			if !running {
				return "not running; not stopped", nil
			}
			stopped = true // set before Stop: a failed stop may still have stopped it
			sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rn.opts.StopTimeout+stopGrace)
			defer cancel()
			if err := rn.eng.Stop(sctx, m.Container.ID, rn.opts.StopTimeout); err != nil {
				return "", err
			}
			return "", ctx.Err()
		}); err != nil {
			return err
		}
	}
	base := archive.Entry{Service: m.ServiceKey, Image: m.Container.Image}
	for _, v := range m.Volumes {
		e := base
		e.Kind, e.Name, e.Path = archive.KindVolume, v.Label, archive.VolumePath(m.ServiceKey, v.Label)
		e.VolumeName, e.MountDestination = v.Mount.Name, v.Mount.Destination
		if err := rn.copyEntry(ctx, w, m, e, v.Mount.Destination, "volume "+v.Label); err != nil {
			return err
		}
	}
	for _, p := range m.Paths {
		e := base
		e.Kind, e.Name, e.Path = archive.KindPath, p, archive.PathPath(m.ServiceKey, p)
		if err := rn.copyEntry(ctx, w, m, e, p, "path "+p); err != nil {
			return err
		}
	}
	return nil
}

// running reports the current state of c; the discovery snapshot may be stale.
func (rn *run) running(ctx context.Context, c dockerx.Container) (bool, error) {
	cs, err := rn.eng.ListContainers(ctx)
	if err != nil {
		return false, fmt.Errorf("check state of %s: %w", c.Name, err)
	}
	for _, x := range cs {
		if x.ID == c.ID {
			return x.Running, nil
		}
	}
	return false, fmt.Errorf("container %s no longer exists", c.Name)
}

func (rn *run) copyEntry(ctx context.Context, w *archive.Writer, m discovery.Member, e archive.Entry, src, what string) error {
	return rn.step(ctx, "copy "+m.ServiceKey+" "+what, func() (string, error) {
		rc, err := rn.eng.CopyFrom(ctx, m.Container.ID, src)
		if err != nil {
			return "", fmt.Errorf("copy %s from %s: %w", src, m.Container.Name, err)
		}
		defer func() { _ = rc.Close() }()
		got, err := w.AddTree(e, rc, entryExcludes(m, src))
		if err != nil {
			return "", err
		}
		rn.entries = append(rn.entries, got)
		return humanBytes(uint64(got.Size)), nil //nolint:gosec // sizes are not negative
	})
}

// entryExcludes returns the hortix.exclude patterns of m plus one literal
// pattern per mount of m nested below src: such a mount is backed up by its
// own entry (or reported by discovery), never as part of src.
func entryExcludes(m discovery.Member, src string) []string {
	out := slices.Clone(m.Spec.Exclude)
	root := strings.TrimSuffix(path.Clean(src), "/") + "/"
	for _, n := range m.NestedMounts(src) {
		out = append(out, exclude.Literal(strings.TrimPrefix(n, root)))
	}
	return out
}
