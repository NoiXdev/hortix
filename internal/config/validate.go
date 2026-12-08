package config

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/robfig/cron/v3"
)

const minDiscoveryInterval = 10 * time.Second

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// Validate checks everything that can be checked on a resolved File. The rule
// that secrets must come from ${VAR} or <field>_file is enforced by Load on the
// raw YAML, before expansion, because it cannot be seen afterwards.
func Validate(f File) []error {
	v := &validator{}
	v.agent(f.Agent)
	targets := v.targets(f.Targets)
	v.policies(f.Policies, targets)
	v.encryption(f.Encryption)
	v.users(f.Users)
	v.credentials(f.Credentials)
	return v.errs
}

type validator struct{ errs []error }

func (v *validator) errorf(path, format string, a ...any) {
	v.errs = append(v.errs, fmt.Errorf("%s: %s", path, fmt.Sprintf(format, a...)))
}

func (v *validator) id(path, id string, seen map[string]bool) {
	switch {
	case !idPattern.MatchString(id):
		v.errorf(path, "must match %s", idPattern)
	case seen[id]:
		v.errorf(path, "duplicate id %q", id)
	}
	seen[id] = true
}

func (v *validator) required(path, value string) {
	if value == "" {
		v.errorf(path, "required")
	}
}

func (v *validator) agent(a Agent) {
	if a.Timezone != "" {
		if _, err := time.LoadLocation(a.Timezone); err != nil {
			v.errorf("agent.timezone", "unknown time zone %q", a.Timezone)
		}
	}
	if a.DiscoveryInterval != 0 && a.DiscoveryInterval < minDiscoveryInterval {
		v.errorf("agent.discovery_interval", "must be at least %s", minDiscoveryInterval)
	}
}

func (v *validator) targets(ts []Target) map[string]bool {
	ids := map[string]bool{}
	for i, t := range ts {
		p := fmt.Sprintf("targets[%d]", i)
		v.id(p+".id", t.ID, ids)
		switch t.Type {
		case "s3":
			v.s3(p+".s3", t.S3)
		case "rsync":
			v.errorf(p+".type", "type rsync is not supported yet")
		default:
			v.errorf(p+".type", "unknown type %q", t.Type)
		}
	}
	return ids
}

func (v *validator) s3(p string, s *S3) {
	if s == nil {
		v.errorf(p, "required for type s3")
		return
	}
	v.required(p+".bucket", s.Bucket)
	v.required(p+".access_key", s.AccessKey)
	v.required(p+".secret_key", s.SecretKey)
}

func (v *validator) policies(ps []Policy, targets map[string]bool) {
	ids := map[string]bool{}
	haveDefault := false
	for i, pol := range ps {
		p := fmt.Sprintf("policies[%d]", i)
		v.id(p+".id", pol.ID, ids)
		v.schedule(p+".schedule", pol.Schedule)
		for j, t := range pol.Targets {
			if !targets[t] {
				v.errorf(fmt.Sprintf("%s.targets[%d]", p, j), "unknown target %q", t)
			}
		}
		if pol.Default {
			if haveDefault {
				v.errorf(p+".default", "only one policy may be the default")
			}
			haveDefault = true
		}
		for name, n := range map[string]int{
			"keep_last": pol.Retention.KeepLast, "keep_daily": pol.Retention.KeepDaily,
			"keep_weekly": pol.Retention.KeepWeekly, "keep_monthly": pol.Retention.KeepMonthly,
		} {
			if n < 0 {
				v.errorf(p+".retention."+name, "must not be negative")
			}
		}
	}
}

func (v *validator) schedule(path, s string) {
	if strings.HasPrefix(s, "CRON_TZ=") || strings.HasPrefix(s, "TZ=") {
		v.errorf(path, "timezone prefixes are not supported; set agent.timezone")
		return
	}
	if _, err := cron.ParseStandard(s); err != nil {
		v.errorf(path, "invalid cron schedule: %v", err)
	}
}

func (v *validator) encryption(e Encryption) {
	for i, r := range e.Recipients {
		if _, err := age.ParseRecipients(strings.NewReader(r)); err != nil { //nolint:staticcheck // X25519 recipients are the default kind
			v.errorf(fmt.Sprintf("encryption.recipients[%d]", i), "invalid age recipient: %v", err)
		}
	}
}

func (v *validator) users(us []User) {
	names := map[string]bool{}
	for i, u := range us {
		p := fmt.Sprintf("users[%d]", i)
		switch {
		case u.Username == "":
			v.errorf(p+".username", "required")
		case names[u.Username]:
			v.errorf(p+".username", "duplicate username %q", u.Username)
		}
		names[u.Username] = true
		if u.Role != "admin" && u.Role != "viewer" {
			v.errorf(p+".role", "must be admin or viewer")
		}
		v.required(p+".password", u.Password)
	}
}

func (v *validator) credentials(cs []Credential) {
	ids := map[string]bool{}
	for i, c := range cs {
		p := fmt.Sprintf("credentials[%d]", i)
		v.id(p+".id", c.ID, ids)
		v.required(p+".user", c.User)
		v.required(p+".password", c.Password)
	}
}
