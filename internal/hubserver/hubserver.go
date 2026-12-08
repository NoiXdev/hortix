// Package hubserver runs the hub process: it wires the store, the CA, the
// catalog, users, runs and the agent registry into the gRPC server agents
// dial and the HTTP API, and reloads the config file on demand.
//
// It is not part of package hub because the tests of catalog, hubrpc and api
// import hub, and the process wiring imports those packages.
package hubserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

// Deps are the collaborators of Run. Zero values get defaults: the wall
// clock, a discarding logger, os.Getenv and os.ReadFile.
type Deps struct {
	// Now is the one clock of every hub service.
	Now     func() time.Time
	Log     *slog.Logger
	Version string
	// Getenv and ReadFile are what config.LoadEnv reads on a reload.
	Getenv   func(string) string
	ReadFile func(string) ([]byte, error)
	// Signals delivers SIGHUP, which reloads the config file; nil never
	// reloads by signal.
	Signals <-chan os.Signal
	// Ready, if set, is called with the bound addresses once both servers
	// listen (tests use it with port 0).
	Ready func(httpAddr, grpcAddr net.Addr)
	// ShutdownBudget bounds the whole graceful shutdown once ctx ends
	// (HTTP and gRPC together); zero means defaultShutdownBudget, which fits
	// in Docker's default 10s stop timeout.
	ShutdownBudget time.Duration
	// Local, if set, runs next to the servers once they listen (the
	// all-in-one embedded agent). It gets a context that ends with the hub;
	// an error it returns before then stops the hub.
	Local func(ctx context.Context, l Local) error
}

// Local is what an embedded agent needs from the hub it runs in.
type Local struct {
	// GRPCAddr is the bound address of the hub's gRPC listener.
	GRPCAddr net.Addr
	// Sign enrolls an agent in-process: it registers the agent named name,
	// signs csrPEM and returns the agent id, the certificate and the CA,
	// both PEM. It has the shape of agent.LocalSigner.
	Sign func(ctx context.Context, csrPEM []byte, name string) (agentID uuid.UUID, certPEM, caPEM []byte, err error)
}

// Run runs the hub until ctx ends, then shuts it down gracefully and returns
// nil. Startup: open the store, ensure the CA and the hub key, apply the
// config file (catalog and users), log the setup token while no user exists,
// then serve gRPC on hub.grpc_listen and HTTP on hub.listen.
func Run(ctx context.Context, f config.File, d Deps) error {
	d = withDefaults(d)
	st, box, err := OpenStore(ctx, f)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	h := newHub(f, d, st, box)
	if err := h.prepare(ctx); err != nil {
		return err
	}
	return h.serve(ctx)
}

func withDefaults(d Deps) Deps {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	if d.Getenv == nil {
		d.Getenv = os.Getenv
	}
	if d.ReadFile == nil {
		d.ReadFile = os.ReadFile
	}
	return d
}

// OpenStore checks and parses hub.secret_key and opens the hub database at
// <hub.data_dir>/hub.db, creating the directory. The caller closes the store.
// The key never appears in an error.
func OpenStore(ctx context.Context, f config.File) (*store.Store, *secretbox.Box, error) {
	if f.Hub.SecretKey == "" {
		return nil, nil, errors.New("hub.secret_key (HORTIX_SECRET_KEY) is required")
	}
	key, err := secretbox.ParseHexKey(f.Hub.SecretKey)
	if err != nil {
		return nil, nil, fmt.Errorf("parse hub.secret_key: %w", err)
	}
	if err := os.MkdirAll(f.Hub.DataDir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("create data dir: %w", err)
	}
	st, err := store.Open(ctx, filepath.Join(f.Hub.DataDir, "hub.db"))
	if err != nil {
		return nil, nil, fmt.Errorf("open hub store: %w", err)
	}
	return st, secretbox.New(key), nil
}

// serverNames are the names the gRPC server certificate covers: the host of
// hub.grpc_public_addr (a value without a port is a host) plus localhost and
// 127.0.0.1 for loopback dials.
func serverNames(publicAddr string) []string {
	var names []string
	host := publicAddr
	if h, _, err := net.SplitHostPort(publicAddr); err == nil {
		host = h
	}
	for _, n := range []string{host, "localhost", "127.0.0.1"} {
		if n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return names
}
