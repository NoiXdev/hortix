package cli

import (
	"github.com/noixdev/hortix/internal/config"
)

// loadFileConfig loads the configuration for commands that run against the
// hub or agent settings: HORTIX_CONFIG (explicit: a missing file is an error)
// or config.DefaultPath (a missing file is fine).
func loadFileConfig(d Deps) (config.File, error) {
	return config.LoadEnv(d.Getenv, readConfigFile)
}
