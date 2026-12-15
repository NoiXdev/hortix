package config

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"filippo.io/age"
	"github.com/robfig/cron/v3"

	"github.com/noixdev/hortix/internal/labels"
)

const minDiscoveryInterval = 10 * time.Second

// Missed-run grace: the default and the shortest allowed.
const (
	DefaultMissedGrace = 30 * time.Minute
	MinMissedGrace     = 5 * time.Minute
)

// MinPasswordLength is the shortest user password, in characters (runes, not
// bytes). Validate enforces it for users[].password; the auth package holds
// every password it stores to the same floor.
const MinPasswordLength = 10

var (
	idPattern       = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	usernamePattern = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)
	hostKeyPattern  = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)
)

// UsernameRule describes the usernames ValidUsername accepts.
const UsernameRule = "1-64 characters of A-Z, a-z, 0-9, '.', '_', '@' or '-'"

// ValidUsername reports whether u is a valid username (see UsernameRule).
// Usernames are unique regardless of case. Validate enforces it for
// users[].username; the auth package holds every username it stores to the
// same rule.
func ValidUsername(u string) bool { return usernamePattern.MatchString(u) }

// Validate checks everything that can be checked on a resolved File. The rule
// that secrets must come from ${VAR} or <field>_file is enforced by Load on the
// raw YAML, before expansion, because it cannot be seen afterwards.
func Validate(f File) []error {
	v := &validator{}
	v.hub(f.Hub)
	v.agent(f.Agent)
	targets := v.targets(f.Targets)
	channels := v.channels(f.Notifications)
	v.policies(f.Policies, targets, channels)
	v.encryption(f.Encryption)
	v.users(f.Users)
	v.credentials(f.Credentials)
	return v.errs
}

type validator struct{ errs []error }

func (v *validator) errorf(path, format string, a ...any) {
	v.errs = append(v.errs, fmt.Errorf("%s: %s", path, fmt.Sprintf(format, a...)))
}

// id checks the id pattern and, when seen is not nil, uniqueness within one
// list. Per-item validators pass a nil seen.
func (v *validator) id(path, id string, seen map[string]bool) {
	switch {
	case !idPattern.MatchString(id):
		v.errorf(path, "must match %s", idPattern)
	case seen[id]:
		v.errorf(path, "duplicate id %q", id)
	}
	if seen != nil {
		seen[id] = true
	}
}

// field joins an item prefix and a field name; an empty prefix yields the
// bare field name.
func field(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

func (v *validator) required(path, value string) {
	if value == "" {
		v.errorf(path, "required")
	}
}

// hub checks the hub settings; a zero missed_grace is the default.
func (v *validator) hub(h Hub) {
	if h.MissedGrace != 0 && h.MissedGrace < MinMissedGrace {
		v.errorf("hub.missed_grace", "must be at least %s", MinMissedGrace)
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
	ids, names := map[string]bool{}, map[string]bool{}
	for i, t := range ts {
		p := fmt.Sprintf("targets[%d]", i)
		v.target(p, t, ids)
		v.uniqueName(p+".name", EffectiveName(t.Name, t.ID), names)
	}
	return ids
}

// EffectiveName is the name an item is stored under: its name, or its id
// when the name is empty.
func EffectiveName(name, id string) string {
	if name == "" {
		return id
	}
	return name
}

// uniqueName reports a name already used within one list.
func (v *validator) uniqueName(path, name string, seen map[string]bool) {
	if seen[name] {
		v.errorf(path, "duplicate name %q", name)
	}
	seen[name] = true
}

func (v *validator) target(p string, t Target, seen map[string]bool) {
	v.id(field(p, "id"), t.ID, seen)
	switch t.Type {
	case TypeS3:
		v.s3(field(p, "s3"), t.S3)
	case TypeSFTP:
		v.sftp(field(p, "sftp"), t.SFTP)
	case "rsync":
		v.errorf(field(p, "type"), "unknown type %q (use sftp)", t.Type)
	default:
		v.errorf(field(p, "type"), "unknown type %q", t.Type)
	}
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

func (v *validator) sftp(p string, s *SFTP) {
	if s == nil {
		v.errorf(p, "required for type sftp")
		return
	}
	v.required(p+".host", s.Host)
	if s.Port < 0 || s.Port > 65535 {
		v.errorf(p+".port", "must be between 1 and 65535 (0 means 22)")
	}
	v.required(p+".user", s.User)
	v.required(p+".path", s.Path)
	v.required(p+".private_key", s.PrivateKey)
	switch {
	case s.HostKey == "":
		v.errorf(p+".host_key", "required")
	case !hostKeyPattern.MatchString(s.HostKey):
		// The value is not echoed: a misplaced secret must not end up here.
		v.errorf(p+".host_key", "must be a SHA256 fingerprint (SHA256:<43 base64 characters>), as ssh-keygen -lf prints it")
	}
}

func (v *validator) policies(ps []Policy, targets, channels map[string]bool) {
	ids, names := map[string]bool{}, map[string]bool{}
	haveDefault := false
	for i, pol := range ps {
		p := fmt.Sprintf("policies[%d]", i)
		v.policy(p, pol, targets, channels, ids)
		v.uniqueName(p+".name", EffectiveName(pol.Name, pol.ID), names)
		if pol.Default {
			if haveDefault {
				v.errorf(p+".default", "only one policy may be the default")
			}
			haveDefault = true
		}
	}
}

func (v *validator) policy(p string, pol Policy, targets, channels, seen map[string]bool) {
	v.id(field(p, "id"), pol.ID, seen)
	v.schedule(field(p, "schedule"), pol.Schedule)
	for j, t := range pol.Targets {
		if !targets[t] {
			v.errorf(fmt.Sprintf("%s[%d]", field(p, "targets"), j), "unknown target %q", t)
		}
	}
	for j, c := range pol.Notifications {
		if !channels[c] {
			v.errorf(fmt.Sprintf("%s[%d]", field(p, "notifications"), j), "unknown notification channel %q", c)
		}
	}
	for name, n := range map[string]int{
		"keep_last": pol.Retention.KeepLast, "keep_daily": pol.Retention.KeepDaily,
		"keep_weekly": pol.Retention.KeepWeekly, "keep_monthly": pol.Retention.KeepMonthly,
	} {
		if n < 0 {
			v.errorf(field(p, "retention."+name), "must not be negative")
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
	names := map[string]bool{}
	for i, a := range e.Agents {
		p := fmt.Sprintf("encryption.agents[%d]", i)
		switch {
		case strings.TrimSpace(a.Name) == "":
			v.errorf(p+".name", "required")
		case names[a.Name]:
			v.errorf(p+".name", "duplicate name %q", a.Name)
		}
		names[a.Name] = true
		if len(a.Recipients) == 0 {
			v.errorf(p+".recipients", "at least one recipient required")
		}
		for j, r := range a.Recipients {
			if _, err := CanonicalAgentRecipient(r); err != nil {
				v.errs = append(v.errs, fmt.Errorf("%s.recipients[%d]: %w", p, j, err))
			}
		}
	}
}

// errPQAgentKey refuses a post-quantum key wherever the hub's key joins it:
// age encrypts to post-quantum and X25519 recipients only separately, and the
// hub's own key (in every host's list) is X25519, so every backup would fail.
var errPQAgentKey = errors.New("post-quantum keys cannot be combined with the hub's key; use an X25519 key (age1...)")

// ValidateHub checks what only a hub needs on top of Validate: the hub's own
// X25519 key joins encryption.recipients in every policy, so a post-quantum
// key there would fail every backup. A standalone agent has no hub key and
// keeps them. Entries Validate refuses are left to it.
func ValidateHub(f File) []error {
	var errs []error
	for i, r := range f.Encryption.Recipients {
		rs, err := age.ParseRecipients(strings.NewReader(r)) //nolint:staticcheck // X25519 recipients are the default kind
		if err != nil {
			continue
		}
		for _, rc := range rs {
			if _, ok := rc.(*age.X25519Recipient); !ok {
				errs = append(errs, fmt.Errorf("encryption.recipients[%d]: %w", i, errPQAgentKey))
				break
			}
		}
	}
	return errs
}

// CanonicalAgentRecipient returns the stored form of a per-host key
// (encryption.agents and the web interface): the string of the one X25519
// age recipient s holds once trimmed. s must be a single line, so no
// comment line or second key can hide in it. A malformed entry's error
// starts with "invalid age recipient"; a post-quantum key gets
// errPQAgentKey. Callers prefix the field.
func CanonicalAgentRecipient(s string) (string, error) {
	r, canon, err := parseOneRecipient(s)
	if err != nil {
		return "", err
	}
	if _, ok := r.(*age.X25519Recipient); !ok {
		return "", errPQAgentKey
	}
	return canon, nil
}

// parseOneRecipient parses s, trimmed and on one line, as exactly one age
// recipient and returns it with its string.
func parseOneRecipient(s string) (age.Recipient, string, error) {
	s = strings.TrimSpace(s)
	if strings.ContainsAny(s, "\r\n") {
		return nil, "", errors.New("invalid age recipient: must be a single line")
	}
	rs, err := age.ParseRecipients(strings.NewReader(s)) //nolint:staticcheck // X25519 recipients are the default kind
	if err != nil {
		return nil, "", fmt.Errorf("invalid age recipient: %w", err)
	}
	if len(rs) != 1 {
		return nil, "", fmt.Errorf("invalid age recipient: want one recipient, got %d", len(rs))
	}
	str, ok := rs[0].(fmt.Stringer)
	if !ok {
		return nil, "", errors.New("invalid age recipient: kind has no text form")
	}
	return rs[0], str.String(), nil
}

func (v *validator) users(us []User) {
	names := map[string]bool{}
	for i, u := range us {
		p := fmt.Sprintf("users[%d]", i)
		key := strings.ToLower(u.Username)
		switch {
		case u.Username == "":
			v.errorf(p+".username", "required")
		case !ValidUsername(u.Username):
			v.errorf(p+".username", "must be %s", UsernameRule)
		case names[key]:
			v.errorf(p+".username", "duplicate username %q (usernames ignore case)", u.Username)
		}
		names[key] = true
		if u.Role != "admin" && u.Role != "viewer" {
			v.errorf(p+".role", "must be admin or viewer")
		}
		v.required(p+".password", u.Password)
		if u.Password != "" && utf8.RuneCountInString(u.Password) < MinPasswordLength {
			v.errorf(p+".password", "must be at least %d characters", MinPasswordLength)
		}
	}
}

func (v *validator) credentials(cs []Credential) {
	ids := map[string]bool{}
	for i, c := range cs {
		v.credential(fmt.Sprintf("credentials[%d]", i), c, ids)
	}
}

func (v *validator) credential(p string, c Credential, seen map[string]bool) {
	v.id(field(p, "id"), c.ID, seen)
	v.required(field(p, "user"), c.User)
	v.required(field(p, "password"), c.Password)
	jobs := map[string]bool{}
	for i, j := range c.Jobs {
		path := fmt.Sprintf("%s[%d]", field(p, "jobs"), i)
		switch {
		case !labels.ValidJobName(j):
			v.errorf(path, "must be a job name (hortix.job)")
		case jobs[j]:
			v.errorf(path, "duplicate job %q", j)
		}
		jobs[j] = true
	}
}

// ValidateTarget checks one target on its own. Error paths are relative to the
// target (for example "s3.bucket"); duplicate ids are a file-level rule that
// only Validate checks.
func ValidateTarget(t Target) []error {
	v := &validator{}
	v.target("", t, nil)
	return v.errs
}

// ValidatePolicy checks one policy on its own against the known target and
// notification channel ids. Error paths are relative to the policy; duplicate
// ids and the single default are file-level rules that only Validate checks.
func ValidatePolicy(p Policy, knownTargets, knownChannels map[string]bool) []error {
	v := &validator{}
	v.policy("", p, knownTargets, knownChannels, nil)
	return v.errs
}

// ValidateCredential checks one credential on its own. Error paths are
// relative to the credential; duplicate ids are a file-level rule that only
// Validate checks.
func ValidateCredential(c Credential) []error {
	v := &validator{}
	v.credential("", c, nil)
	return v.errs
}
