// Package discovery groups labeled containers into backup jobs.
package discovery

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/labels"
)

// ErrSwarmUnsupported is returned when the daemon runs in Swarm mode.
var ErrSwarmUnsupported = errors.New("Docker Swarm is not supported in this version") //nolint:staticcheck // user-facing message, proper noun first

// ResolvedVolume is a declared volume name matched to a container mount.
type ResolvedVolume struct {
	Label string
	Mount dockerx.Mount
}

// Member is one container taking part in a job.
type Member struct {
	Container  dockerx.Container
	ServiceKey string
	Spec       labels.Spec
	Volumes    []ResolvedVolume
	Paths      []string
}

// Problem is an issue found while discovering; Container is the container name.
type Problem struct {
	Container, Label, Message string
}

// Job is a named group of members. Members are sorted by ServiceKey.
type Job struct {
	Name     string
	Members  []Member
	Problems []Problem
}

// Discover lists labeled containers and groups them into jobs sorted by name.
func Discover(ctx context.Context, eng dockerx.Engine) ([]Job, error) {
	jobs, _, err := DiscoverAll(ctx, eng)
	return jobs, err
}

// DiscoverAll is Discover plus the problems of containers whose labels do not
// yield a usable job (for example an invalid job name).
func DiscoverAll(ctx context.Context, eng dockerx.Engine) (jobs []Job, orphans []Problem, err error) {
	info, err := eng.Info(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("read engine info: %w", err)
	}
	if info.SwarmActive {
		return nil, nil, ErrSwarmUnsupported
	}
	containers, err := eng.ListContainers(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("list containers: %w", err)
	}
	sort.SliceStable(containers, func(i, j int) bool { return containers[i].Name < containers[j].Name })

	byJob := map[string]*Job{}
	for _, c := range containers {
		spec, probs := labels.Parse(c.Labels)
		if spec == nil {
			for _, p := range probs {
				orphans = append(orphans, Problem{Container: c.Name, Label: p.Label, Message: p.Message})
			}
			continue
		}
		j := byJob[spec.Job]
		if j == nil {
			j = &Job{Name: spec.Job}
			byJob[spec.Job] = j
		}
		for _, p := range probs {
			j.Problems = append(j.Problems, Problem{Container: c.Name, Label: p.Label, Message: p.Message})
		}
		j.Members = append(j.Members, Member{Container: c, ServiceKey: serviceKey(c), Spec: *spec})
	}

	for _, j := range byJob {
		finishJob(j)
		jobs = append(jobs, *j)
	}
	sort.Slice(jobs, func(i, k int) bool { return jobs[i].Name < jobs[k].Name })
	return jobs, orphans, nil
}

func serviceKey(c dockerx.Container) string {
	if c.ComposeService != "" {
		return c.ComposeService
	}
	return c.Name
}

// finishJob drops extra replicas, qualifies duplicate keys and resolves mounts.
func finishJob(j *Job) {
	dedupeReplicas(j)
	qualifyDuplicates(j)
	for i := range j.Members {
		resolveMounts(&j.Members[i], &j.Problems)
	}
	sort.SliceStable(j.Members, func(a, b int) bool { return j.Members[a].ServiceKey < j.Members[b].ServiceKey })
}

type serviceID struct{ project, service string }

func dedupeReplicas(j *Job) {
	counts := map[serviceID]int{}
	for _, m := range j.Members {
		if m.Container.ComposeService != "" {
			counts[serviceID{m.Container.ComposeProject, m.Container.ComposeService}]++
		}
	}
	// keep the lowest replica number of each service
	keep := map[serviceID]int{}
	for i, m := range j.Members {
		if m.Container.ComposeService == "" {
			continue
		}
		id := serviceID{m.Container.ComposeProject, m.Container.ComposeService}
		if k, ok := keep[id]; !ok || m.Container.ComposeNumber < j.Members[k].Container.ComposeNumber {
			keep[id] = i
		}
	}
	var members []Member
	for i, m := range j.Members {
		if m.Container.ComposeService != "" {
			id := serviceID{m.Container.ComposeProject, m.Container.ComposeService}
			if keep[id] != i {
				continue
			}
			if n := counts[id]; n > 1 {
				j.Problems = append(j.Problems, Problem{
					Container: m.Container.Name,
					Message:   fmt.Sprintf("service has %d replicas; only replica 1 is backed up", n),
				})
			}
		}
		members = append(members, m)
	}
	j.Members = members
}

func qualifyDuplicates(j *Job) {
	counts := map[string]int{}
	for _, m := range j.Members {
		counts[m.ServiceKey]++
	}
	for i := range j.Members {
		m := &j.Members[i]
		if counts[m.ServiceKey] < 2 {
			continue
		}
		if p := m.Container.ComposeProject; p != "" {
			m.ServiceKey = p + "." + m.ServiceKey
		}
		j.Problems = append(j.Problems, Problem{
			Container: m.Container.Name,
			Message:   "duplicate service name in job; using project-qualified names",
		})
	}
}

func resolveMounts(m *Member, problems *[]Problem) {
	c := m.Container
	for _, want := range m.Spec.Volumes {
		mount, ok := matchVolume(c, want)
		if !ok {
			*problems = append(*problems, Problem{
				Container: c.Name, Label: "hortix.volumes",
				Message: fmt.Sprintf("volume %q is not mounted in this container", want),
			})
			continue
		}
		m.Volumes = append(m.Volumes, ResolvedVolume{Label: want, Mount: mount})
	}
	for _, p := range m.Spec.Paths {
		if !onMount(c.Mounts, p) {
			*problems = append(*problems, Problem{
				Container: c.Name, Label: "hortix.paths",
				Message: "path is not on a volume or bind mount",
			})
			continue
		}
		m.Paths = append(m.Paths, path.Clean(p))
	}
	*problems = append(*problems, nestedMountProblems(*m)...)
}

// matchVolume prefers an exact volume name over the compose-prefixed one.
func matchVolume(c dockerx.Container, name string) (dockerx.Mount, bool) {
	var prefixed *dockerx.Mount
	for i, mt := range c.Mounts {
		if mt.Name == "" {
			continue
		}
		if mt.Name == name {
			return mt, true
		}
		if c.ComposeProject != "" && mt.Name == c.ComposeProject+"_"+name && prefixed == nil {
			prefixed = &c.Mounts[i]
		}
	}
	if prefixed != nil {
		return *prefixed, true
	}
	return dockerx.Mount{}, false
}

func onMount(mounts []dockerx.Mount, p string) bool {
	p = path.Clean(p)
	for _, mt := range mounts {
		dest := path.Clean(mt.Destination)
		if p == dest || strings.HasPrefix(p, strings.TrimSuffix(dest, "/")+"/") {
			return true
		}
	}
	return false
}
