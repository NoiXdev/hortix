package cli

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/target"
)

// Deps are the collaborators the commands need; tests inject fakes.
type Deps struct {
	// Engine connects to Docker lazily, so commands that do not need it
	// (keygen, inspecting a local file) never touch the daemon.
	Engine func(ctx context.Context) (dockerx.Engine, error)
	// Targets builds the configured storage targets (none is not an error).
	Targets  func(cfg Config) ([]target.Target, error)
	Stdin    io.Reader
	Now      func() time.Time
	Getenv   func(string) string
	Hostname func() (string, error)
	// InContainer reports whether hortix itself runs in a container; nil
	// means it does not.
	InContainer func() bool
}

// DefaultDeps returns the production dependencies.
func DefaultDeps() Deps {
	return Deps{
		Engine: func(context.Context) (dockerx.Engine, error) {
			return dockerx.NewMoby(os.Getenv("DOCKER_HOST"))
		},
		Targets:     s3Targets,
		Stdin:       os.Stdin,
		Now:         time.Now,
		Getenv:      os.Getenv,
		Hostname:    os.Hostname,
		InContainer: inContainer,
	}
}

// inContainer detects Docker's marker file in the container root.
func inContainer() bool {
	_, err := os.Stat("/.dockerenv")
	return err == nil
}

func newRegistryWith(d Deps) *registry {
	r := newRegistry()
	r.register("version", versionCommand())
	r.register("helper", helperCommand(d.Stdin))
	r.register("keygen", keygenCommand(d))
	r.register("discover", discoverCommand(d))
	r.register("backup", backupCommand(d))
	r.register("archive", archiveCommand(d))
	r.register("restore", restoreCommand(d))
	r.register("config", configCommand(d))
	r.register("token", tokenCommand(d))
	r.register("user", userCommand(d))
	r.register("hub", hubCommand(d))
	r.register("agent", agentCommand(d))
	r.register("all-in-one", allInOneCommand(d))
	r.register("openapi", openapiCommand())
	return r
}
