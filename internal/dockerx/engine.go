// Package dockerx is the narrow Docker engine adapter every Hortix domain
// package talks to. Tests use dockerxfake.Engine instead of a real daemon.
package dockerx

import (
	"context"
	"errors"
	"io"
	"time"
)

// Mount is one mount of a container. Type is "volume" or "bind".
type Mount struct {
	Type, Name, Source, Destination string
}

// Container is a fully inspected container.
type Container struct {
	ID, Name, Image string
	Labels          map[string]string
	Env             []string
	Running         bool
	Mounts          []Mount

	ComposeProject, ComposeService string
	ComposeNumber                  int
}

// EngineInfo is the daemon information Hortix needs.
type EngineInfo struct {
	SwarmActive bool
}

// ExecResult is the outcome of a command run in or beside a container.
// Stderr holds at most the last 4 KiB.
type ExecResult struct {
	ExitCode int
	Stderr   string
}

// HelperSpec describes a throw-away helper container that mounts the volumes
// of VolumesFrom, has no network and is removed after it exits. The image's
// entrypoint is cleared, so Cmd is the complete argv (for example
// ["/usr/local/bin/hortix", "helper", ...]). Stdin must be finite or unblock
// its Read when the connection is closed: RunHelper waits for the source
// reader before returning.
type HelperSpec struct {
	Image, VolumesFrom string
	Cmd                []string
	Stdin              io.Reader
}

// Engine is the Docker operations Hortix uses.
type Engine interface {
	Info(ctx context.Context) (EngineInfo, error)
	// ListContainers returns containers in all states, fully inspected.
	ListContainers(ctx context.Context) ([]Container, error)
	// Exec runs cmd with extra env in a running container; ErrNotRunning if it is not.
	// A non-nil stdin must be finite or unblock its Read when the connection
	// is closed: Exec waits for the source reader before returning.
	Exec(ctx context.Context, id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (ExecResult, error)
	// CopyFrom returns a tar stream of path; it works on stopped containers.
	CopyFrom(ctx context.Context, id, path string) (io.ReadCloser, error)
	// Stop stops a container; stopping a stopped container is not an error.
	Stop(ctx context.Context, id string, timeout time.Duration) error
	// Start starts a container; starting a running container is not an error.
	Start(ctx context.Context, id string) error
	// RunHelper runs a helper container to completion and removes it. The
	// image must already exist locally.
	RunHelper(ctx context.Context, h HelperSpec) (ExecResult, error)
	// ImageExists reports whether image ref is present locally; a missing
	// image is (false, nil).
	ImageExists(ctx context.Context, ref string) (bool, error)
}

// ErrNotRunning is returned by Exec when the container is not running.
var ErrNotRunning = errors.New("container is not running")

// stderrTail is how much of a command's stderr is kept.
const stderrTail = 4 << 10
