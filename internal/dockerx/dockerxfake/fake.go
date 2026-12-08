// Package dockerxfake is an in-memory dockerx.Engine for unit tests.
package dockerxfake

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/noixdev/hortix/internal/dockerx"
)

// ExecCall records the argv and env of one Exec.
type ExecCall struct {
	ID       string
	Cmd, Env []string
}

// Engine is a scriptable in-memory dockerx.Engine, safe for concurrent use.
//
// Configure it before use (the fields are not locked): Containers, EngineInfo,
// Err and the *Func hooks. Read Calls, Execs and Helpers once the code under
// test has finished, or use CallLog while it still runs.
type Engine struct {
	mu sync.Mutex

	// EngineInfo is returned by Info.
	EngineInfo dockerx.EngineInfo
	// Containers are the fake containers; Stop/Start mutate Running.
	Containers []dockerx.Container
	// Err injects an error per method name: "info", "list", "exec", "copy",
	// "stop", "start", "helper", "image".
	Err map[string]error

	// ExecFunc, CopyFromFunc and RunHelperFunc script the respective calls.
	// Their defaults succeed with exit code 0 / an empty tar stream.
	ExecFunc      func(id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error)
	CopyFromFunc  func(id, path string) (io.ReadCloser, error)
	RunHelperFunc func(h dockerx.HelperSpec) (dockerx.ExecResult, error)

	// Calls records every call as "<method> <container name>" ("copy" adds
	// the path, "helper" uses the VolumesFrom value, "image" the image
	// reference). Execs and Helpers hold the details.
	Calls   []string
	Execs   []ExecCall
	Helpers []dockerx.HelperSpec

	missingImages map[string]bool
}

var _ dockerx.Engine = (*Engine)(nil)

// New returns a fake with the given containers.
func New(cs ...dockerx.Container) *Engine {
	return &Engine{Containers: cs, Err: map[string]error{}}
}

// SetRunning flips a container's running state without recording a call.
func (e *Engine) SetRunning(name string, running bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if i := e.find(name); i >= 0 {
		e.Containers[i].Running = running
	}
}

// SetImageMissing makes ImageExists report ref as absent; every other image
// is present.
func (e *Engine) SetImageMissing(ref string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.missingImages == nil {
		e.missingImages = map[string]bool{}
	}
	e.missingImages[ref] = true
}

// CallLog returns a copy of Calls.
func (e *Engine) CallLog() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.Calls...)
}

// ExecLog returns a copy of Execs.
func (e *Engine) ExecLog() []ExecCall {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]ExecCall(nil), e.Execs...)
}

// HelperLog returns a copy of Helpers.
func (e *Engine) HelperLog() []dockerx.HelperSpec {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]dockerx.HelperSpec(nil), e.Helpers...)
}

// ContainerSnapshot returns a deep copy of Containers.
func (e *Engine) ContainerSnapshot() []dockerx.Container {
	e.mu.Lock()
	defer e.mu.Unlock()
	return snapshot(e.Containers)
}

func snapshot(cs []dockerx.Container) []dockerx.Container {
	out := make([]dockerx.Container, len(cs))
	for i, c := range cs {
		out[i] = c
		out[i].Env = append([]string(nil), c.Env...)
		out[i].Mounts = append([]dockerx.Mount(nil), c.Mounts...)
		if c.Labels != nil {
			out[i].Labels = make(map[string]string, len(c.Labels))
			for k, v := range c.Labels {
				out[i].Labels[k] = v
			}
		}
	}
	return out
}

// find returns the index of the container with this ID or name, or -1.
func (e *Engine) find(idOrName string) int {
	for i, c := range e.Containers {
		if c.ID == idOrName || c.Name == idOrName {
			return i
		}
	}
	return -1
}

// record logs the call and returns the container index and any injected error.
func (e *Engine) record(method, idOrName, extra string) (int, error) {
	i := e.find(idOrName)
	name := idOrName
	if i >= 0 {
		name = e.Containers[i].Name
	}
	call := method + " " + name
	if extra != "" {
		call += " " + extra
	}
	e.Calls = append(e.Calls, call)
	if err := e.Err[method]; err != nil {
		return i, err
	}
	return i, nil
}

// Info returns EngineInfo.
func (e *Engine) Info(context.Context) (dockerx.EngineInfo, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.Calls = append(e.Calls, "info")
	if err := e.Err["info"]; err != nil {
		return dockerx.EngineInfo{}, err
	}
	return e.EngineInfo, nil
}

// ListContainers returns a copy of Containers.
func (e *Engine) ListContainers(context.Context) ([]dockerx.Container, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.Calls = append(e.Calls, "list")
	if err := e.Err["list"]; err != nil {
		return nil, err
	}
	return snapshot(e.Containers), nil
}

// Exec records the call and fails with dockerx.ErrNotRunning on a stopped container.
func (e *Engine) Exec(_ context.Context, id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (dockerx.ExecResult, error) {
	e.mu.Lock()
	i, err := e.record("exec", id, "")
	if err == nil && i < 0 {
		err = fmt.Errorf("no such container %q", id)
	}
	if err == nil && !e.Containers[i].Running {
		err = dockerx.ErrNotRunning
	}
	if err == nil {
		e.Execs = append(e.Execs, ExecCall{ID: id, Cmd: append([]string(nil), cmd...), Env: append([]string(nil), env...)})
	}
	fn := e.ExecFunc
	e.mu.Unlock() // the hook may block or call back into the fake
	if err != nil {
		return dockerx.ExecResult{}, err
	}
	if fn == nil {
		return dockerx.ExecResult{}, nil
	}
	return fn(id, cmd, env, stdin, stdout)
}

// CopyFrom records the call and runs CopyFromFunc.
func (e *Engine) CopyFrom(_ context.Context, id, path string) (io.ReadCloser, error) {
	e.mu.Lock()
	_, err := e.record("copy", id, path)
	fn := e.CopyFromFunc
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if fn == nil {
		return io.NopCloser(strings.NewReader("")), nil
	}
	return fn(id, path)
}

// Stop records the call and marks the container stopped.
func (e *Engine) Stop(_ context.Context, id string, _ time.Duration) error {
	return e.setRunning("stop", id, false)
}

// Start records the call and marks the container running.
func (e *Engine) Start(_ context.Context, id string) error {
	return e.setRunning("start", id, true)
}

func (e *Engine) setRunning(method, id string, running bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	i, err := e.record(method, id, "")
	if err != nil {
		return err
	}
	if i < 0 {
		return fmt.Errorf("no such container %q", id)
	}
	e.Containers[i].Running = running
	return nil
}

// RunHelper records the call and runs RunHelperFunc.
func (e *Engine) RunHelper(_ context.Context, h dockerx.HelperSpec) (dockerx.ExecResult, error) {
	e.mu.Lock()
	e.Calls = append(e.Calls, "helper "+h.VolumesFrom)
	err := e.Err["helper"]
	if err == nil {
		e.Helpers = append(e.Helpers, h)
	}
	fn := e.RunHelperFunc
	e.mu.Unlock()
	if err != nil {
		return dockerx.ExecResult{}, err
	}
	if fn == nil {
		return dockerx.ExecResult{}, nil
	}
	return fn(h)
}

// ImageExists records the call; images are present unless SetImageMissing
// was called for them.
func (e *Engine) ImageExists(_ context.Context, ref string) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.Calls = append(e.Calls, "image "+ref)
	if err := e.Err["image"]; err != nil {
		return false, err
	}
	return !e.missingImages[ref], nil
}
