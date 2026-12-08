package dockerx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
)

const (
	labelComposeProject = "com.docker.compose.project"
	labelComposeService = "com.docker.compose.service"
	labelComposeNumber  = "com.docker.compose.container-number"

	// cleanupTimeout bounds the removal of a helper container after its
	// run, which must happen even when the caller's context is cancelled.
	cleanupTimeout = 30 * time.Second
)

type moby struct {
	cli *client.Client
}

// NewMoby connects to the Docker daemon at host; "" uses DOCKER_HOST or the
// default socket. The API version is negotiated with the daemon.
func NewMoby(host string) (Engine, error) {
	opts := []client.Opt{client.FromEnv}
	if host != "" {
		opts = append(opts, client.WithHost(host))
	}
	cli, err := client.New(opts...)
	if err != nil {
		return nil, fmt.Errorf("create docker client: %w", err)
	}
	return &moby{cli: cli}, nil
}

func (m *moby) Info(ctx context.Context) (EngineInfo, error) {
	res, err := m.cli.Info(ctx, client.InfoOptions{})
	if err != nil {
		return EngineInfo{}, fmt.Errorf("docker info: %w", err)
	}
	return EngineInfo{SwarmActive: res.Info.Swarm.LocalNodeState == swarm.LocalNodeStateActive}, nil
}

func (m *moby) ListContainers(ctx context.Context) ([]Container, error) {
	list, err := m.cli.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	out := make([]Container, 0, len(list.Items))
	for _, s := range list.Items {
		insp, err := m.cli.ContainerInspect(ctx, s.ID, client.ContainerInspectOptions{})
		if err != nil {
			if cerrdefs.IsNotFound(err) { // removed between list and inspect
				continue
			}
			return nil, fmt.Errorf("inspect container %s: %w", s.ID, err)
		}
		out = append(out, toContainer(insp.Container))
	}
	return out, nil
}

func toContainer(c container.InspectResponse) Container {
	out := Container{
		ID:      c.ID,
		Name:    strings.TrimPrefix(c.Name, "/"),
		Running: c.State != nil && c.State.Running,
	}
	if c.Config != nil {
		out.Image = c.Config.Image
		out.Labels = c.Config.Labels
		out.Env = c.Config.Env
	}
	for _, mp := range c.Mounts {
		out.Mounts = append(out.Mounts, Mount{
			Type: string(mp.Type), Name: mp.Name, Source: mp.Source, Destination: mp.Destination,
		})
	}
	out.ComposeProject = out.Labels[labelComposeProject]
	out.ComposeService = out.Labels[labelComposeService]
	out.ComposeNumber, _ = strconv.Atoi(out.Labels[labelComposeNumber])
	return out
}

func (m *moby) running(ctx context.Context, id string) (bool, error) {
	insp, err := m.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return false, fmt.Errorf("inspect container %s: %w", id, err)
	}
	return insp.Container.State != nil && insp.Container.State.Running, nil
}

func (m *moby) Exec(ctx context.Context, id string, cmd, env []string, stdin io.Reader, stdout io.Writer) (ExecResult, error) {
	up, err := m.running(ctx, id)
	if err != nil {
		return ExecResult{}, err
	}
	if !up {
		return ExecResult{}, ErrNotRunning
	}
	created, err := m.cli.ExecCreate(ctx, id, client.ExecCreateOptions{
		AttachStdin: stdin != nil, AttachStdout: true, AttachStderr: true, Env: env, Cmd: cmd,
	})
	if err != nil {
		return ExecResult{}, fmt.Errorf("create exec in %s: %w", id, err)
	}
	att, err := m.cli.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return ExecResult{}, fmt.Errorf("attach exec in %s: %w", id, err)
	}
	defer att.Close()

	// Closing the hijacked connection unblocks the copies below on cancel.
	stop := context.AfterFunc(ctx, att.Close)
	defer stop()

	var pump *stdinPump
	if stdin != nil {
		pump = startStdinPump(att.Conn, att.CloseWrite, att.Close, stdin)
	}
	if stdout == nil {
		stdout = io.Discard
	}
	tail := &tailBuffer{max: stderrTail}
	_, copyErr := stdcopy.StdCopy(stdout, tail, att.Reader)
	att.Close() // fail pending stdin writes, then join the pump
	if err := pump.wait(); err != nil {
		return ExecResult{}, fmt.Errorf("read stdin for exec in %s: %w", id, err)
	}
	if copyErr != nil {
		if ctx.Err() != nil {
			return ExecResult{}, ctx.Err()
		}
		return ExecResult{}, fmt.Errorf("read exec output from %s: %w", id, copyErr)
	}
	insp, err := m.cli.ExecInspect(ctx, created.ID, client.ExecInspectOptions{})
	if err != nil {
		return ExecResult{}, fmt.Errorf("inspect exec in %s: %w", id, err)
	}
	return ExecResult{ExitCode: insp.ExitCode, Stderr: tail.String()}, nil
}

func (m *moby) CopyFrom(ctx context.Context, id, path string) (io.ReadCloser, error) {
	res, err := m.cli.CopyFromContainer(ctx, id, client.CopyFromContainerOptions{SourcePath: path})
	if err != nil {
		return nil, fmt.Errorf("copy %s from %s: %w", path, id, err)
	}
	return res.Content, nil
}

func (m *moby) Stop(ctx context.Context, id string, timeout time.Duration) error {
	up, err := m.running(ctx, id)
	if err != nil {
		return err
	}
	if !up {
		return nil
	}
	secs := int(timeout.Seconds())
	if _, err := m.cli.ContainerStop(ctx, id, client.ContainerStopOptions{Timeout: &secs}); err != nil && !cerrdefs.IsNotModified(err) {
		return fmt.Errorf("stop container %s: %w", id, err)
	}
	return nil
}

func (m *moby) Start(ctx context.Context, id string) error {
	if _, err := m.cli.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil && !cerrdefs.IsNotModified(err) {
		return fmt.Errorf("start container %s: %w", id, err)
	}
	return nil
}

func (m *moby) ImageExists(ctx context.Context, ref string) (bool, error) {
	if _, err := m.cli.ImageInspect(ctx, ref); err != nil {
		if cerrdefs.IsNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("inspect image %s: %w", ref, err)
	}
	return true, nil
}

func (m *moby) RunHelper(ctx context.Context, h HelperSpec) (ExecResult, error) {
	if _, err := m.cli.ImageInspect(ctx, h.Image); err != nil {
		if cerrdefs.IsNotFound(err) {
			return ExecResult{}, fmt.Errorf("helper image %s not found locally", h.Image)
		}
		return ExecResult{}, fmt.Errorf("inspect helper image %s: %w", h.Image, err)
	}
	withStdin := h.Stdin != nil
	created, err := m.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image: h.Image, Entrypoint: []string{}, Cmd: h.Cmd, AttachStdin: withStdin, OpenStdin: withStdin, StdinOnce: withStdin,
		},
		HostConfig: &container.HostConfig{
			VolumesFrom: []string{h.VolumesFrom}, NetworkMode: "none", AutoRemove: false,
			LogConfig: container.LogConfig{Type: "json-file"},
		},
	})
	if err != nil {
		return ExecResult{}, fmt.Errorf("create helper container: %w", err)
	}
	defer func() {
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		_, _ = m.cli.ContainerRemove(bg, created.ID, client.ContainerRemoveOptions{Force: true})
	}()

	var pump *stdinPump
	if withStdin {
		att, err := m.cli.ContainerAttach(ctx, created.ID, client.ContainerAttachOptions{Stream: true, Stdin: true})
		if err != nil {
			return ExecResult{}, fmt.Errorf("attach helper stdin: %w", err)
		}
		pump = startStdinPump(att.Conn, att.CloseWrite, att.Close, h.Stdin)
		// Close the connection first so a pump blocked in a write returns,
		// then join it.
		defer func() {
			att.Close()
			_ = pump.wait()
		}()
	}
	if _, err := m.cli.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		return ExecResult{}, fmt.Errorf("start helper container: %w", err)
	}

	wait := m.cli.ContainerWait(ctx, created.ID, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	var exit int
	select {
	case res := <-wait.Result:
		exit = int(res.StatusCode)
		if res.Error != nil && res.Error.Message != "" {
			return ExecResult{}, fmt.Errorf("helper container: %s", res.Error.Message)
		}
	case err := <-wait.Error:
		return ExecResult{}, fmt.Errorf("wait for helper container: %w", err)
	case <-ctx.Done():
		return ExecResult{}, ctx.Err()
	}

	if pump != nil {
		if err := pump.wait(); err != nil {
			return ExecResult{}, fmt.Errorf("read stdin for helper: %w", err)
		}
	}
	// A successful run is not failed because its logs cannot be read.
	return ExecResult{ExitCode: exit, Stderr: m.helperStderr(ctx, created.ID)}, nil
}

func (m *moby) helperStderr(ctx context.Context, id string) string {
	logs, err := m.cli.ContainerLogs(ctx, id, client.ContainerLogsOptions{ShowStderr: true})
	if err != nil {
		return ""
	}
	defer func() { _ = logs.Close() }()
	tail := &tailBuffer{max: stderrTail}
	if _, err := stdcopy.StdCopy(io.Discard, tail, logs); err != nil {
		return ""
	}
	return tail.String()
}

// stdinPump copies a caller's reader into a hijacked connection. A failing
// source is reported by wait and the connection is closed instead of being
// half-closed, so the process cannot mistake a truncated stream for EOF.
type stdinPump struct {
	done chan struct{}
	err  error
}

// errSource remembers the error of the wrapped reader, separating a failing
// source from write errors (the process exiting without reading all input).
type errSource struct {
	r   io.Reader
	err error
}

func (e *errSource) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		e.err = err
	}
	return n, err
}

func startStdinPump(dst io.Writer, closeWrite func() error, closeConn func(), src io.Reader) *stdinPump {
	p := &stdinPump{done: make(chan struct{})}
	go func() {
		defer close(p.done)
		es := &errSource{r: src}
		_, _ = io.Copy(dst, es)
		if es.err != nil {
			p.err = es.err
			closeConn()
			return
		}
		_ = closeWrite()
	}()
	return p
}

// wait joins the pump and returns the source's read error, if any. It is
// safe on a nil pump and may be called repeatedly.
func (p *stdinPump) wait() error {
	if p == nil {
		return nil
	}
	<-p.done
	return p.err
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	max int
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.buf) }
