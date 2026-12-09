package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"reflect"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	defaultListen     = ":8080"
	defaultGRPCListen = ":8443"
	defaultDataDir    = "/var/lib/hortix"
	defaultTimezone   = "UTC"
)

// minRedact is the shortest substituted value that is scrubbed from decoder
// errors; shorter ones would mangle unrelated text such as line numbers.
const minRedact = 4

// DefaultPath is where the configuration is read from when HORTIX_CONFIG is
// not set; a missing file there is not an error.
const DefaultPath = "/etc/hortix/hortix.yml"

// LoadEnv loads the file HORTIX_CONFIG names (a missing file is an error) or,
// without it, DefaultPath (a missing file yields the empty configuration).
func LoadEnv(getenv func(string) string, readFile func(string) ([]byte, error)) (File, error) {
	if path := getenv("HORTIX_CONFIG"); path != "" {
		return Load(path, true, getenv, readFile)
	}
	return Load(DefaultPath, false, getenv, readFile)
}

// Load reads the configuration at path. A missing file is an error when
// explicit is set (HORTIX_CONFIG was given) and otherwise yields an empty
// configuration, which the environment and the defaults can still fill. The
// error of an invalid configuration wraps every problem found (errors.Join),
// and never contains a secret value.
func Load(path string, explicit bool, getenv func(string) string, readFile func(string) ([]byte, error)) (File, error) {
	var f File
	var errs []error

	data, err := readFile(path)
	switch {
	case err == nil:
		l := &loader{getenv: getenv, readFile: readFile}
		f, errs = l.parse(data)
		f.Path = path
	case !explicit && errors.Is(err, fs.ErrNotExist):
	default:
		return File{}, fmt.Errorf("read config: %w", err)
	}

	errs = append(errs, applyEnv(&f, getenv)...)
	applyDefaults(&f)
	if len(errs) == 0 {
		errs = Validate(f)
	}
	if len(errs) > 0 {
		return File{}, errors.Join(errs...)
	}
	return f, nil
}

func applyDefaults(f *File) {
	setDefault(&f.Hub.Listen, defaultListen)
	setDefault(&f.Hub.GRPCListen, defaultGRPCListen)
	setDefault(&f.Hub.DataDir, defaultDataDir)
	if f.Hub.MissedGrace == 0 {
		f.Hub.MissedGrace = DefaultMissedGrace
	}
	setDefault(&f.Agent.DataDir, defaultDataDir)
	setDefault(&f.Agent.Timezone, defaultTimezone)
	if f.Agent.DiscoveryInterval == 0 {
		f.Agent.DiscoveryInterval = 60e9
	}
	if f.Encryption.KeepPrivateKey == nil {
		keep := true
		f.Encryption.KeepPrivateKey = &keep
	}
	for i := range f.Notifications {
		ApplyChannelDefaults(&f.Notifications[i])
	}
}

// ApplyChannelDefaults sets an empty language to en and, on an e-mail
// channel, an empty security to starttls.
func ApplyChannelDefaults(c *Channel) {
	setDefault(&c.Language, LanguageEN)
	if c.Type == ChannelEmail && c.Email != nil {
		setDefault(&c.Email.Security, SecurityStartTLS)
	}
}

func setDefault(s *string, def string) {
	if *s == "" {
		*s = def
	}
}

var (
	secretFields = map[string]bool{"secret_key": true, "access_key": true, "password": true, "enroll_token": true, "private_key": true,
		"signing_secret": true, "metrics_token": true}
	varRef  = regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*\}$`)
	varName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// loader resolves a parsed YAML tree in place: secret-rule check, ${VAR}
// expansion, <field>_file resolution.
type loader struct {
	getenv   func(string) string
	readFile func(string) ([]byte, error)
	errs     []error
	// substituted collects every value taken from the environment or a file,
	// so decoder errors can be scrubbed.
	substituted []string
}

func (l *loader) errorf(path, format string, a ...any) {
	l.errs = append(l.errs, fmt.Errorf("%s: %s", path, fmt.Sprintf(format, a...)))
}

func (l *loader) parse(data []byte) (File, []error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return File{}, []error{fmt.Errorf("parse config: %s", l.scrub(err.Error()))}
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return File{}, nil // empty document
	}
	l.walk(doc.Content[0], "")
	if len(l.errs) > 0 {
		return File{}, l.errs
	}

	if errs := checkSchema(doc.Content[0], reflect.TypeOf(File{}), ""); len(errs) > 0 {
		return File{}, errs
	}

	resolved, err := yaml.Marshal(doc.Content[0])
	if err != nil {
		return File{}, []error{errors.New("encode resolved config")}
	}
	// Backstop: checkSchema reports the user-facing errors. The decoder's own
	// text echoes values (truncated), so it is never surfaced.
	var f File
	dec := yaml.NewDecoder(bytes.NewReader(resolved))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return File{}, []error{errors.New("parse config: invalid value")}
	}
	return f, nil
}

func (l *loader) scrub(msg string) string {
	for _, v := range l.substituted {
		if len(v) >= minRedact {
			msg = strings.ReplaceAll(msg, v, "***")
		}
	}
	return msg
}

func joinPath(parent, key string) string {
	if parent == "" {
		return key
	}
	return parent + "." + key
}

func (l *loader) walk(n *yaml.Node, path string) {
	switch n.Kind {
	case yaml.MappingNode:
		l.mapping(n, path)
	case yaml.SequenceNode:
		for i, c := range n.Content {
			l.walk(c, fmt.Sprintf("%s[%d]", path, i))
		}
	case yaml.ScalarNode:
		l.expand(n, path)
	}
}

func (l *loader) mapping(n *yaml.Node, path string) {
	values := map[string]*yaml.Node{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		values[n.Content[i].Value] = n.Content[i+1]
	}

	// Secret rule on the raw values, before any expansion.
	for field := range secretFields {
		v, ok := values[field]
		if !ok || v.Kind != yaml.ScalarNode || v.Value == "" {
			continue
		}
		if !varRef.MatchString(v.Value) {
			l.errorf(joinPath(path, field), "secrets must come from ${VAR} or %s_file", field)
		} else if _, both := values[field+"_file"]; both {
			l.errorf(path, "set either %s or %s_file", field, field)
		}
	}

	for i := 0; i+1 < len(n.Content); i += 2 {
		l.walk(n.Content[i+1], joinPath(path, n.Content[i].Value))
	}

	// Resolve <field>_file into <field> and drop the _file key.
	kept := n.Content[:0:0]
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, val := n.Content[i], n.Content[i+1]
		field, isFile := strings.CutSuffix(key.Value, "_file")
		if !isFile || !secretFields[field] {
			kept = append(kept, key, val)
			continue
		}
		secret, ok := l.readSecretFile(val, joinPath(path, key.Value))
		if !ok {
			continue
		}
		if target, exists := values[field]; exists && target.Value == "" {
			target.Kind, target.Tag, target.Style, target.Value = yaml.ScalarNode, "!!str", 0, secret
			continue
		}
		kept = append(kept,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: field, Line: key.Line},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: secret, Line: key.Line})
	}
	n.Content = kept
}

func (l *loader) readSecretFile(val *yaml.Node, path string) (string, bool) {
	if val.Kind != yaml.ScalarNode || val.Value == "" {
		l.errorf(path, "must be a file path")
		return "", false
	}
	data, err := l.readFile(val.Value)
	if err != nil {
		l.errorf(path, "read secret file: %v", err)
		return "", false
	}
	s := string(data)
	s = strings.TrimSuffix(s, "\n")
	s = strings.TrimSuffix(s, "\r")
	if s == "" {
		l.errorf(path, "secret file %s is empty", val.Value)
		return "", false
	}
	l.substituted = append(l.substituted, s)
	return s, true
}

// expand substitutes ${VAR} (and $$) in one string scalar.
func (l *loader) expand(n *yaml.Node, path string) {
	if n.ShortTag() != "!!str" || !strings.Contains(n.Value, "$") {
		return
	}
	var b strings.Builder
	s := n.Value
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			b.WriteByte(s[i])
			continue
		}
		rest := s[i+1:]
		switch {
		case strings.HasPrefix(rest, "$"):
			b.WriteByte('$')
			i++
		case strings.HasPrefix(rest, "{"):
			end := strings.IndexByte(rest, '}')
			name := ""
			if end > 0 {
				name = rest[1:end]
			}
			if end < 0 || !varName.MatchString(name) {
				l.errorf(path, "invalid variable reference; use ${NAME} or $$ for a literal $")
				return
			}
			v := l.getenv(name)
			if v == "" {
				l.errorf(path, "environment variable %s is not set", name)
				return
			}
			l.substituted = append(l.substituted, v)
			b.WriteString(v)
			i += end + 1
		default:
			l.errorf(path, "invalid variable reference; use ${NAME} or $$ for a literal $")
			return
		}
	}
	// Let the decoder resolve the type again (an expanded 30s must stay a
	// duration, an expanded "true" a bool).
	n.Value, n.Tag, n.Style = b.String(), "", 0
}
