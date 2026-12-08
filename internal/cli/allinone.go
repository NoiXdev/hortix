package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"strconv"

	"github.com/noixdev/hortix/internal/agent"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/hubserver"
)

// localAgentName is the embedded agent's name unless agent.name is set.
const localAgentName = "local"

// allInOneCommand is `hortix all-in-one`: the hub plus an embedded agent in
// one process, for a single host.
func allInOneCommand(d Deps) Command {
	return Command{
		Summary: "run the hub with an embedded agent for this host",
		Run: func(ctx context.Context, args []string, _, errOut io.Writer) error {
			if len(args) != 0 {
				return usagef("usage: hortix all-in-one")
			}
			f, err := loadProcessConfig(d)
			if err != nil {
				return err
			}
			return runAllInOne(ctx, d, f, newLogger(errOut), nil)
		},
	}
}

// runAllInOne runs the hub and, once it listens, the embedded agent. The
// agent lives in the hub's data dir (its files under <dir>/agent/), enrolls
// in-process on first start and then takes the same path as a remote agent:
// it dials the hub's own gRPC listener on loopback. ready is a test hook.
func runAllInOne(ctx context.Context, d Deps, f config.File, log *slog.Logger, ready func(httpAddr, grpcAddr net.Addr)) error {
	sighup, stop := notifyReload()
	defer stop()
	hd := hubDeps(d, log, sighup)
	hd.Ready = ready
	hd.Local = func(ctx context.Context, l hubserver.Local) error {
		return runLocalAgent(ctx, d, f, l, log, nil) // SIGHUP reloads the hub
	}
	return hubserver.Run(ctx, f, hd)
}

// runLocalAgent runs the embedded agent; signals are its SIGHUPs (nil when
// the hub handles them).
func runLocalAgent(ctx context.Context, d Deps, f config.File, l hubserver.Local, log *slog.Logger, signals <-chan os.Signal) error {
	dir := f.Hub.DataDir
	id, err := agent.LoadIdentity(dir)
	if errors.Is(err, fs.ErrNotExist) {
		name, nerr := agentName(d, f, localAgentName)
		if nerr != nil {
			return nerr
		}
		id, err = agent.EnrollLocal(ctx, name, dir, l.Sign)
		if err == nil {
			log.InfoContext(ctx, "embedded agent enrolled", "agent_id", id.AgentID().String(), "name", name)
		}
	}
	if err != nil {
		return fmt.Errorf("embedded agent identity: %w", err)
	}
	tcp, ok := l.GRPCAddr.(*net.TCPAddr)
	if !ok {
		return fmt.Errorf("hub gRPC listener %s is not TCP", l.GRPCAddr)
	}
	// The server certificate always covers 127.0.0.1.
	hubAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(tcp.Port))
	return runConnected(ctx, d, f, connection{id: id, hubAddr: hubAddr, dataDir: dir}, log, signals)
}
