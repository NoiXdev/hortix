package config

import (
	"fmt"
	"strings"
	"testing"
)

func TestValidateItems(t *testing.T) {
	known := map[string]bool{"main": true}
	target := func(mut func(*Target)) func() []error {
		return func() []error {
			tg := Target{ID: "main", Type: "s3", S3: &S3{Bucket: "b", AccessKey: "a", SecretKey: "s"}}
			mut(&tg)
			return ValidateTarget(tg)
		}
	}
	policy := func(mut func(*Policy)) func() []error {
		return func() []error {
			p := Policy{ID: "nightly", Schedule: "0 3 * * *", Targets: []string{"main"}}
			mut(&p)
			return ValidatePolicy(p, known, nil)
		}
	}
	credential := func(mut func(*Credential)) func() []error {
		return func() []error {
			c := Credential{ID: "db", User: "u", Password: "p"}
			mut(&c)
			return ValidateCredential(c)
		}
	}
	tests := []struct {
		name string
		run  func() []error
		want string // exact text of the only error; "" means valid
	}{
		{"target valid", target(func(*Target) {}), ""},
		{"target uuid id", target(func(t *Target) { t.ID = "0b6f6c1e-8a43-4f0e-9d5a-1c2b3d4e5f60" }), ""},
		{"target bad id", target(func(t *Target) { t.ID = "Bad ID" }), "id: must match " + idPattern.String()},
		{"target rsync", target(func(t *Target) { t.Type = "rsync" }), `type: unknown type "rsync" (use sftp)`},
		{"target unknown type", target(func(t *Target) { t.Type = "gcs" }), `type: unknown type "gcs"`},
		{"target s3 missing", target(func(t *Target) { t.S3 = nil }), "s3: required for type s3"},
		{"target bucket missing", target(func(t *Target) { t.S3.Bucket = "" }), "s3.bucket: required"},
		{"target access key missing", target(func(t *Target) { t.S3.AccessKey = "" }), "s3.access_key: required"},
		{"policy valid", policy(func(*Policy) {}), ""},
		{"policy bad id", policy(func(p *Policy) { p.ID = "-x" }), "id: must match " + idPattern.String()},
		{"policy bad schedule tz", policy(func(p *Policy) { p.Schedule = "TZ=UTC 0 3 * * *" }), "schedule: timezone prefixes are not supported; set agent.timezone"},
		{"policy unknown target", policy(func(p *Policy) { p.Targets = []string{"main", "ghost"} }), `targets[1]: unknown target "ghost"`},
		{"policy negative retention", policy(func(p *Policy) { p.Retention.KeepWeekly = -2 }), "retention.keep_weekly: must not be negative"},
		{"credential valid", credential(func(*Credential) {}), ""},
		{"credential bad id", credential(func(c *Credential) { c.ID = "X" }), "id: must match " + idPattern.String()},
		{"credential user missing", credential(func(c *Credential) { c.User = "" }), "user: required"},
		{"credential password missing", credential(func(c *Credential) { c.Password = "" }), "password: required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := tt.run()
			got := fmt.Sprint(errs)
			if tt.want == "" {
				if len(errs) != 0 {
					t.Fatalf("errors = %v, want none", errs)
				}
				return
			}
			if len(errs) != 1 || errs[0].Error() != tt.want {
				t.Fatalf("errors = %s, want exactly [%s]", got, tt.want)
			}
			if strings.Contains(got, "[.") || strings.Contains(got, " .") {
				t.Fatalf("errors = %s, want paths without a leading dot", got)
			}
		})
	}
}
