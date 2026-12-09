package config

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// envKey describes one scalar key that can be overridden from the environment.
type envKey struct {
	path    string
	aliases []string
	set     func(f *File, v string) error
}

func (k envKey) name() string {
	return "HORTIX_" + strings.ToUpper(strings.ReplaceAll(k.path, ".", "_"))
}

func strKey(path string, field func(f *File) *string, aliases ...string) envKey {
	return envKey{path: path, aliases: aliases, set: func(f *File, v string) error {
		*field(f) = v
		return nil
	}}
}

func durKey(path string, field func(f *File) *time.Duration) envKey {
	return envKey{path: path, set: func(f *File, v string) error {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("must be a duration such as 60s")
		}
		*field(f) = d
		return nil
	}}
}

func boolPtrKey(path string, field func(f *File) **bool) envKey {
	return envKey{path: path, set: func(f *File, v string) error {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("must be a boolean")
		}
		*field(f) = &b
		return nil
	}}
}

// envKeys lists every scalar key outside the lists (targets, policies, users,
// credentials and encryption.recipients cannot be set through the environment).
func envKeys() []envKey {
	return []envKey{
		strKey("hub.listen", func(f *File) *string { return &f.Hub.Listen }),
		strKey("hub.grpc_listen", func(f *File) *string { return &f.Hub.GRPCListen }),
		strKey("hub.grpc_public_addr", func(f *File) *string { return &f.Hub.GRPCPublicAddr }),
		strKey("hub.public_url", func(f *File) *string { return &f.Hub.PublicURL }),
		strKey("hub.data_dir", func(f *File) *string { return &f.Hub.DataDir }, "HORTIX_DATA_DIR"),
		strKey("hub.secret_key", func(f *File) *string { return &f.Hub.SecretKey }, "HORTIX_SECRET_KEY"),
		strKey("hub.metrics_token", func(f *File) *string { return &f.Hub.MetricsToken }),
		durKey("hub.missed_grace", func(f *File) *time.Duration { return &f.Hub.MissedGrace }),
		strKey("agent.name", func(f *File) *string { return &f.Agent.Name }),
		strKey("agent.hub_url", func(f *File) *string { return &f.Agent.HubURL }, "HORTIX_HUB_URL"),
		strKey("agent.enroll_token", func(f *File) *string { return &f.Agent.EnrollToken }, "HORTIX_ENROLL_TOKEN"),
		strKey("agent.data_dir", func(f *File) *string { return &f.Agent.DataDir }, "HORTIX_DATA_DIR"),
		strKey("agent.timezone", func(f *File) *string { return &f.Agent.Timezone }),
		strKey("agent.helper_image", func(f *File) *string { return &f.Agent.HelperImage }, "HORTIX_HELPER_IMAGE"),
		durKey("agent.discovery_interval", func(f *File) *time.Duration { return &f.Agent.DiscoveryInterval }),
		boolPtrKey("encryption.keep_private_key", func(f *File) **bool { return &f.Encryption.KeepPrivateKey }),
	}
}

// applyEnv overrides f from the environment. An empty variable counts as
// unset. A path-derived name wins over an alias. Errors name the variable,
// never its value.
func applyEnv(f *File, getenv func(string) string) []error {
	var errs []error
	for _, k := range envKeys() {
		name := k.name()
		v := getenv(name)
		for _, a := range k.aliases {
			if v != "" {
				break
			}
			name, v = a, getenv(a)
		}
		if v == "" {
			continue
		}
		if err := k.set(f, v); err != nil {
			errs = append(errs, fmt.Errorf("%s: %s %w", k.path, name, err))
		}
	}
	return errs
}
