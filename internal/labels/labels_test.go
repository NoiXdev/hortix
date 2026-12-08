package labels

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name         string
		labels       map[string]string
		wantNil      bool
		check        func(t *testing.T, s *Spec)
		wantProblems []Problem
	}{
		{
			name:    "no job label",
			labels:  map[string]string{"foo": "bar"},
			wantNil: true,
		},
		{
			name:   "volumes trimmed, empty items dropped",
			labels: map[string]string{"hortix.job": "shop", "hortix.volumes": "uploads, config,, "},
			check: func(t *testing.T, s *Spec) {
				if s.Job != "shop" {
					t.Errorf("Job = %q", s.Job)
				}
				if want := []string{"uploads", "config"}; !reflect.DeepEqual(s.Volumes, want) {
					t.Errorf("Volumes = %v, want %v", s.Volumes, want)
				}
			},
		},
		{
			name:         "invalid job name",
			labels:       map[string]string{"hortix.job": "Shop!"},
			wantNil:      true,
			wantProblems: []Problem{{"hortix.job", "invalid job name"}},
		},
		{
			name:         "empty job name",
			labels:       map[string]string{"hortix.job": " "},
			wantNil:      true,
			wantProblems: []Problem{{"hortix.job", "invalid job name"}},
		},
		{
			name:   "mariadb alias",
			labels: map[string]string{"hortix.job": "a", "hortix.db": "mariadb"},
			check: func(t *testing.T, s *Spec) {
				if s.DB == nil || s.DB.Kind != DBMySQL {
					t.Errorf("DB = %+v", s.DB)
				}
			},
		},
		{
			name:   "postgresql alias",
			labels: map[string]string{"hortix.job": "a", "hortix.db": "PostgreSQL"},
			check: func(t *testing.T, s *Spec) {
				if s.DB == nil || s.DB.Kind != DBPostgres {
					t.Errorf("DB = %+v", s.DB)
				}
			},
		},
		{
			name:         "unsupported db",
			labels:       map[string]string{"hortix.job": "a", "hortix.db": "mongo"},
			check:        func(t *testing.T, s *Spec) { assertNilDB(t, s) },
			wantProblems: []Problem{{"hortix.db", `unsupported database type "mongo"`}},
		},
		{
			name:         "databases without db",
			labels:       map[string]string{"hortix.job": "a", "hortix.db.databases": "a,b"},
			check:        func(t *testing.T, s *Spec) { assertNilDB(t, s) },
			wantProblems: []Problem{{"hortix.db.databases", "hortix.db.databases requires hortix.db"}},
		},
		{
			name: "full db spec",
			labels: map[string]string{
				"hortix.job": "a", "hortix.db": "postgres", "hortix.db.databases": "a, b",
				"hortix.db.user": "u", "hortix.db.user-env": "UE",
				"hortix.db.password-env": "PE", "hortix.db.credential": "cred",
			},
			check: func(t *testing.T, s *Spec) {
				want := &DBSpec{Kind: DBPostgres, Databases: []string{"a", "b"}, User: "u", UserEnv: "UE", PasswordEnv: "PE", Credential: "cred"}
				if !reflect.DeepEqual(s.DB, want) {
					t.Errorf("DB = %+v, want %+v", s.DB, want)
				}
			},
		},
		{
			name:         "stop invalid",
			labels:       map[string]string{"hortix.job": "a", "hortix.stop": "yes"},
			check:        func(t *testing.T, s *Spec) { assertStop(t, s, false) },
			wantProblems: []Problem{{"hortix.stop", "must be true or false"}},
		},
		{
			name:   "stop uppercase",
			labels: map[string]string{"hortix.job": "a", "hortix.stop": "TRUE"},
			check:  func(t *testing.T, s *Spec) { assertStop(t, s, true) },
		},
		{
			name:   "relative path dropped",
			labels: map[string]string{"hortix.job": "a", "hortix.paths": "relative/dir, /abs/dir"},
			check: func(t *testing.T, s *Spec) {
				if want := []string{"/abs/dir"}; !reflect.DeepEqual(s.Paths, want) {
					t.Errorf("Paths = %v, want %v", s.Paths, want)
				}
			},
			wantProblems: []Problem{{"hortix.paths", `path "relative/dir" must be absolute`}},
		},
		{
			name:   "exclude pre post",
			labels: map[string]string{"hortix.job": "a", "hortix.exclude": "*.log, cache", "hortix.pre": "  echo 'a, b'  ", "hortix.post": "true"},
			check: func(t *testing.T, s *Spec) {
				if want := []string{"*.log", "cache"}; !reflect.DeepEqual(s.Exclude, want) {
					t.Errorf("Exclude = %v", s.Exclude)
				}
				if s.Pre != "echo 'a, b'" || s.Post != "true" {
					t.Errorf("Pre/Post = %q/%q", s.Pre, s.Post)
				}
			},
		},
		{
			name:   "plain-text password",
			labels: map[string]string{"hortix.job": "a", "hortix.db": "mysql", "hortix.db.password": "secret"},
			check: func(t *testing.T, s *Spec) {
				if s.DB == nil || s.DB.PasswordEnv != "" || s.DB.Credential != "" {
					t.Errorf("DB = %+v", s.DB)
				}
			},
			wantProblems: []Problem{{"hortix.db.password", "plain-text passwords are not supported; use hortix.db.password-env or hortix.db.credential"}},
		},
		{
			name:         "unknown label, problems sorted, non-hortix ignored",
			labels:       map[string]string{"hortix.job": "a", "hortix.foo": "1", "hortix.bar": "2", "com.example": "x"},
			wantProblems: []Problem{{"hortix.bar", "unknown label"}, {"hortix.foo", "unknown label"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spec, problems := Parse(tc.labels)
			if tc.wantNil != (spec == nil) {
				t.Fatalf("spec nil = %v, want %v", spec == nil, tc.wantNil)
			}
			if !reflect.DeepEqual(problems, tc.wantProblems) {
				t.Errorf("problems = %v, want %v", problems, tc.wantProblems)
			}
			if tc.check != nil && spec != nil {
				tc.check(t, spec)
			}
		})
	}
}

func assertNilDB(t *testing.T, s *Spec) {
	t.Helper()
	if s.DB != nil {
		t.Errorf("DB = %+v, want nil", s.DB)
	}
}

func assertStop(t *testing.T, s *Spec, want bool) {
	t.Helper()
	if s.Stop != want {
		t.Errorf("Stop = %v, want %v", s.Stop, want)
	}
}
