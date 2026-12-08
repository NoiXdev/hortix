package cli

import (
	"github.com/noixdev/hortix/internal/config"
)

const defaultConfigPath = "/etc/hortix/hortix.yml"

// loadFileConfig loads the configuration for commands that run against the hub or
// agent settings. The path is HORTIX_CONFIG (explicit: a missing file is an
// error) or the default path (a missing file is fine).
func loadFileConfig(d Deps) (config.File, error) {
	path, explicit := d.Getenv("HORTIX_CONFIG"), true
	if path == "" {
		path, explicit = defaultConfigPath, false
	}
	return config.Load(path, explicit, d.Getenv, readConfigFile)
}
