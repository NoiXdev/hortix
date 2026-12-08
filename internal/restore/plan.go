// Package restore plans and executes restores from a Hortix archive: which
// archive entries go to which container, and how they are written back with
// a safety backup, container stop/start and a restore helper container.
package restore

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/discovery"
)

// Selection says which archive entries to restore. Exactly one of All and
// Paths must be set. Database globals (roles) are only restored with
// IncludeGlobals.
type Selection struct {
	All            bool
	Paths          []string // archive Entry.Path values
	IncludeGlobals bool
}

// Step restores one archive entry into one member.
type Step struct {
	Entry  archive.Entry
	Member discovery.Member
}

// Plan is what a restore will do. Stop holds container names.
type Plan struct {
	Steps    []Step
	Unmapped []archive.Entry
	Stop     []string
}

// BuildPlan maps the selected entries of m to the members of job.
func BuildPlan(m archive.Manifest, job discovery.Job, sel Selection) (Plan, error) {
	selected, err := selectEntries(m, sel)
	if err != nil {
		return Plan{}, err
	}
	var p Plan
	for _, e := range selected {
		if mem, ok := mapEntry(e, job); ok {
			if isDBKind(e.Kind) && e.DBKind != "" && e.DBKind != string(mem.Spec.DB.Kind) {
				return Plan{}, fmt.Errorf("archive entry %q is a %s dump but %s runs %s", e.Path, e.DBKind, containerName(mem), mem.Spec.DB.Kind)
			}
			p.Steps = append(p.Steps, Step{Entry: e, Member: mem})
		} else {
			p.Unmapped = append(p.Unmapped, e)
		}
	}
	if len(p.Steps) == 0 {
		return Plan{}, errors.New("nothing to restore" + unmappedSuffix(p.Unmapped))
	}
	if p.Stop, err = stopSet(p.Steps, job); err != nil {
		return Plan{}, err
	}
	return p, nil
}

func unmappedSuffix(un []archive.Entry) string {
	if len(un) == 0 {
		return ""
	}
	paths := make([]string, len(un))
	for i, e := range un {
		paths[i] = e.Path
	}
	return " (no matching container for " + strings.Join(paths, ", ") + ")"
}

func selectEntries(m archive.Manifest, sel Selection) ([]archive.Entry, error) {
	switch {
	case sel.All && len(sel.Paths) > 0:
		return nil, errors.New("select either all entries or specific paths, not both")
	case !sel.All && len(sel.Paths) == 0:
		return nil, errors.New("nothing selected")
	}
	var out []archive.Entry
	if sel.All {
		for _, e := range m.Entries {
			if e.Kind != archive.KindDBGlobals || sel.IncludeGlobals {
				out = append(out, e)
			}
		}
		return out, nil
	}
	want := map[string]bool{}
	for _, p := range sel.Paths {
		i := slices.IndexFunc(m.Entries, func(e archive.Entry) bool { return e.Path == p })
		if i < 0 {
			return nil, fmt.Errorf("archive has no entry %q", p)
		}
		if m.Entries[i].Kind == archive.KindDBGlobals && !sel.IncludeGlobals {
			return nil, fmt.Errorf("archive entry %q holds database globals; set IncludeGlobals", p)
		}
		want[p] = true
	}
	for _, e := range m.Entries { // keep archive order
		if want[e.Path] {
			out = append(out, e)
		}
	}
	return out, nil
}

func mapEntry(e archive.Entry, job discovery.Job) (discovery.Member, bool) {
	for _, mem := range job.Members {
		if mem.ServiceKey != e.Service {
			continue
		}
		switch e.Kind {
		case archive.KindDB, archive.KindDBGlobals:
			if mem.Spec.DB != nil {
				return mem, true
			}
		case archive.KindVolume:
			for _, v := range mem.Volumes {
				if v.Mount.Destination == e.MountDestination {
					return mem, true
				}
			}
		case archive.KindPath:
			if slices.Contains(mem.Paths, e.Name) {
				return mem, true
			}
		}
	}
	return discovery.Member{}, false
}

func isDBKind(k archive.EntryKind) bool { return k == archive.KindDB || k == archive.KindDBGlobals }

func containerName(m discovery.Member) string { return strings.TrimPrefix(m.Container.Name, "/") }

// stopSet returns the containers to stop: every non-database member of the
// job, plus database members that get files restored.
func stopSet(steps []Step, job discovery.Job) ([]string, error) {
	files, dbs := map[string]bool{}, map[string]bool{}
	for _, s := range steps {
		if isDBKind(s.Entry.Kind) {
			dbs[s.Member.ServiceKey] = true
		} else {
			files[s.Member.ServiceKey] = true
		}
	}
	var stop []string
	for _, mem := range job.Members {
		key := mem.ServiceKey
		if files[key] && dbs[key] {
			return nil, fmt.Errorf("cannot restore files and databases of %s in one run", containerName(mem))
		}
		if mem.Spec.DB == nil || files[key] {
			stop = append(stop, containerName(mem))
		}
	}
	slices.Sort(stop)
	return slices.Compact(stop), nil
}

// Describe returns the human-readable lines of the confirmation prompt.
func Describe(p Plan) []string {
	var out []string
	for _, n := range p.Stop {
		out = append(out, fmt.Sprintf("will stop %s during the restore", n))
	}
	for _, s := range p.Steps {
		name := containerName(s.Member)
		switch s.Entry.Kind {
		case archive.KindDB:
			out = append(out, fmt.Sprintf("will DROP and recreate database %s in %s (open connections to it are terminated first)", s.Entry.Name, name))
		case archive.KindDBGlobals:
			out = append(out, fmt.Sprintf("will replay roles into %s; existing roles are kept, but passwords of existing roles, including the superuser, may be overwritten", name))
		default:
			out = append(out, fmt.Sprintf("will replace contents of %s in %s", destDir(s.Entry), name))
			if ex := s.Member.Spec.Exclude; len(ex) > 0 {
				out = append(out, fmt.Sprintf("will keep paths matching %s in %s (excluded from backups)", strings.Join(ex, ", "), destDir(s.Entry)))
			}
		}
	}
	for _, e := range p.Unmapped {
		out = append(out, fmt.Sprintf("will skip %s: no matching container", e.Path))
	}
	return out
}

// destDir is the directory in the container that a volume or path entry is
// restored into.
func destDir(e archive.Entry) string {
	if e.Kind == archive.KindVolume {
		return e.MountDestination
	}
	return e.Name
}
