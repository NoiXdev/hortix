package discovery

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// NestedMounts returns the mount destinations of m's container that lie
// strictly below dir, sorted. A backup of dir leaves them out: they are
// backed up by their own entry, or not at all. tmpfs mounts are ignored: they
// hold nothing worth backing up.
func (m Member) NestedMounts(dir string) []string {
	var out []string
	for _, mt := range m.Container.Mounts {
		if mt.Type != "tmpfs" && below(mt.Destination, dir) {
			out = append(out, path.Clean(mt.Destination))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// below reports whether p lies strictly below dir.
func below(p, dir string) bool {
	p, dir = path.Clean(p), path.Clean(dir)
	return p != dir && strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// nestedMountProblems reports every mount that is left out of a declared
// volume or path because it lies below it, and is not declared itself.
func nestedMountProblems(m Member) []Problem {
	declared := map[string]bool{}
	var dirs []string
	for _, v := range m.Volumes {
		d := path.Clean(v.Mount.Destination)
		declared[d] = true
		dirs = append(dirs, d)
	}
	for _, p := range m.Paths {
		declared[p] = true
		dirs = append(dirs, p)
	}
	var out []Problem
	seen := map[string]bool{}
	for _, mt := range m.Container.Mounts {
		dest := path.Clean(mt.Destination)
		if mt.Type == "tmpfs" || declared[dest] || seen[dest] {
			continue
		}
		parent := ""
		for _, d := range dirs {
			if below(dest, d) && len(d) > len(parent) {
				parent = d // the closest declared entry
			}
		}
		if parent == "" {
			continue
		}
		seen[dest] = true
		out = append(out, Problem{
			Container: m.Container.Name,
			Message:   fmt.Sprintf("mount %s is inside %s and is not backed up; declare it to back it up", dest, parent),
		})
	}
	slices.SortFunc(out, func(a, b Problem) int { return strings.Compare(a.Message, b.Message) })
	return out
}
