// Package labels parses hortix.* Docker container labels into a backup Spec.
package labels

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// DBKind is a supported database engine.
type DBKind string

// Supported database engines.
const (
	DBMySQL    DBKind = "mysql"
	DBPostgres DBKind = "postgres"
)

// DBSpec describes a database dump requested via labels.
type DBSpec struct {
	Kind                                   DBKind
	Databases                              []string
	User, UserEnv, PasswordEnv, Credential string
}

// Spec is the parsed backup definition of one container.
type Spec struct {
	Job                     string
	DB                      *DBSpec
	Volumes, Paths, Exclude []string
	Stop                    bool
	Pre, Post               string
}

// Problem is a non-fatal (or job-name fatal) issue with a single label.
type Problem struct {
	Label, Message string
}

const (
	labelJob          = "hortix.job"
	labelDB           = "hortix.db"
	labelDBDatabases  = "hortix.db.databases"
	labelDBUser       = "hortix.db.user"
	labelDBUserEnv    = "hortix.db.user-env"
	labelDBPassEnv    = "hortix.db.password-env" //nolint:gosec // label name, not a credential
	labelDBCredential = "hortix.db.credential"   //nolint:gosec // label name, not a credential
	labelDBPassword   = "hortix.db.password"     //nolint:gosec // label name (rejected: plain-text secrets)
	labelVolumes      = "hortix.volumes"
	labelPaths        = "hortix.paths"
	labelStop         = "hortix.stop"
	labelPre          = "hortix.pre"
	labelPost         = "hortix.post"
	labelExclude      = "hortix.exclude"

	labelPrefix = "hortix."
)

var jobNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// ValidJobName reports whether name is a valid hortix.job value. The hub
// uses it to refuse an inventory with a name no agent would report.
func ValidJobName(name string) bool { return jobNameRE.MatchString(name) }

// Parse builds a Spec from container labels. It returns (nil, nil) when
// hortix.job is absent. An invalid job name yields a nil spec with problems;
// every other problem keeps the spec. Problems are sorted by label name.
func Parse(l map[string]string) (*Spec, []Problem) {
	rawJob, ok := l[labelJob]
	if !ok {
		return nil, nil
	}
	var p problems
	spec := &Spec{Job: strings.TrimSpace(rawJob)}
	jobOK := jobNameRE.MatchString(spec.Job)
	if !jobOK {
		p.add(labelJob, "invalid job name")
	}

	spec.DB = parseDB(l, &p)
	spec.Volumes = splitList(l[labelVolumes])
	spec.Exclude = splitList(l[labelExclude])
	spec.Pre = strings.TrimSpace(l[labelPre])
	spec.Post = strings.TrimSpace(l[labelPost])

	for _, pth := range splitList(l[labelPaths]) {
		if !path.IsAbs(pth) {
			p.add(labelPaths, fmt.Sprintf("path %q must be absolute", pth))
			continue
		}
		spec.Paths = append(spec.Paths, pth)
	}

	if v, set := l[labelStop]; set {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true":
			spec.Stop = true
		case "false":
		default:
			p.add(labelStop, "must be true or false")
		}
	}

	for k := range l {
		if strings.HasPrefix(k, labelPrefix) && !knownLabels[k] {
			p.add(k, "unknown label")
		}
	}

	sort.SliceStable(p, func(i, j int) bool { return p[i].Label < p[j].Label })
	if !jobOK {
		return nil, p
	}
	return spec, p
}

var knownLabels = map[string]bool{
	labelJob: true, labelDB: true, labelDBDatabases: true, labelDBUser: true,
	labelDBUserEnv: true, labelDBPassEnv: true, labelDBCredential: true,
	labelDBPassword: true, labelVolumes: true, labelPaths: true, labelStop: true,
	labelPre: true, labelPost: true, labelExclude: true,
}

func parseDB(l map[string]string, p *problems) *DBSpec {
	if _, set := l[labelDBPassword]; set {
		p.add(labelDBPassword, "plain-text passwords are not supported; use hortix.db.password-env or hortix.db.credential")
	}
	subLabels := []string{labelDBDatabases, labelDBUser, labelDBUserEnv, labelDBPassEnv, labelDBCredential}

	raw, set := l[labelDB]
	if !set {
		for _, k := range subLabels {
			if _, has := l[k]; has {
				p.add(k, fmt.Sprintf("%s requires %s", k, labelDB))
			}
		}
		return nil
	}
	kind, ok := dbKind(raw)
	if !ok {
		p.add(labelDB, fmt.Sprintf("unsupported database type %q", strings.TrimSpace(raw)))
		return nil
	}
	return &DBSpec{
		Kind:        kind,
		Databases:   splitList(l[labelDBDatabases]),
		User:        strings.TrimSpace(l[labelDBUser]),
		UserEnv:     strings.TrimSpace(l[labelDBUserEnv]),
		PasswordEnv: strings.TrimSpace(l[labelDBPassEnv]),
		Credential:  strings.TrimSpace(l[labelDBCredential]),
	}
}

// dbKind maps a label value to an engine. "mariadb" is an alias for mysql
// (same dump tooling and protocol); "postgresql" is an alias for postgres.
func dbKind(v string) (DBKind, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "mysql", "mariadb":
		return DBMySQL, true
	case "postgres", "postgresql":
		return DBPostgres, true
	}
	return "", false
}

type problems []Problem

func (p *problems) add(label, msg string) { *p = append(*p, Problem{Label: label, Message: msg}) }

// splitList splits a comma list, trimming items and dropping empty ones.
func splitList(s string) []string {
	var out []string
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}
