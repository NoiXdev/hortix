package hubserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"

	"github.com/noixdev/hortix/internal/api"
	"github.com/noixdev/hortix/internal/hub"
	"github.com/noixdev/hortix/internal/hubrpc"
	"github.com/noixdev/hortix/internal/notify"
)

// Shutdown budget. HTTP and gRPC stop concurrently and share one budget,
// which by default fits within Docker's 10s stop timeout. Agent streams only
// end when their context ends, so a graceful gRPC stop never drains them on
// its own: gRPC gets a short grace and is then stopped hard (agents reconnect
// and re-send what is unacknowledged). A hard stop still waits for the stream
// handlers, and a handler may be alerting on a stored result, detached from
// its stream; drainMargin before the budget ends that work is cut (the
// hub's drain context), so the handlers return in time. An alert cut there
// is lost.
const (
	defaultShutdownBudget = 8 * time.Second
	grpcGrace             = 3 * time.Second
	drainMargin           = time.Second
)

// serve listens, serves until ctx ends and shuts down.
func (h *hubProc) serve(ctx context.Context) error {
	started := h.d.Now()
	f := h.cfg.Load()
	grpcLis, err := net.Listen("tcp", f.Hub.GRPCListen)
	if err != nil {
		return fmt.Errorf("listen for gRPC on %s: %w", f.Hub.GRPCListen, err)
	}
	httpLis, err := net.Listen("tcp", f.Hub.Listen)
	if err != nil {
		_ = grpcLis.Close()
		return fmt.Errorf("listen for HTTP on %s: %w", f.Hub.Listen, err)
	}
	grpcSrv := h.grpcServer(f.Hub.GRPCPublicAddr)
	httpSrv := &http.Server{Handler: h.apiHandler(f.Hub.PublicURL, f.Hub.GRPCPublicAddr, f.Path, started), ReadHeaderTimeout: 10 * time.Second}

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		if err := grpcSrv.Serve(grpcLis); err != nil {
			return fmt.Errorf("serve gRPC: %w", err)
		}
		return nil
	})
	g.Go(func() error {
		if err := httpSrv.Serve(httpLis); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve HTTP: %w", err)
		}
		return nil
	})
	g.Go(func() error {
		<-gctx.Done()
		h.shutdown(gctx, httpSrv, grpcSrv)
		return nil
	})
	g.Go(func() error {
		h.watchSignals(gctx)
		return nil
	})
	g.Go(func() error {
		return (&notify.Dispatcher{Service: h.notify}).Run(gctx)
	})
	g.Go(func() error {
		return h.monitor(started).Run(gctx)
	})
	h.log.InfoContext(ctx, "hub listening", "http", httpLis.Addr().String(), "grpc", grpcLis.Addr().String(), "version", h.d.Version)
	if h.d.Ready != nil {
		h.d.Ready(httpLis.Addr(), grpcLis.Addr())
	}
	if h.d.Local != nil {
		g.Go(func() error {
			err := h.d.Local(gctx, Local{GRPCAddr: grpcLis.Addr(), Sign: h.signLocal})
			if err != nil && gctx.Err() == nil {
				return fmt.Errorf("embedded agent: %w", err)
			}
			return nil
		})
	}
	return g.Wait()
}

func (h *hubProc) grpcServer(publicAddr string) *grpc.Server {
	stream := hubrpc.NewStreamHandler(hubrpc.StreamDeps{
		Registry: h.reg,
		Sink: &hub.Sink{
			Inventories: h.inv, Policies: h.pusher, Runs: h.runs, Restores: h.restores, Alerts: h.alerts, Drain: h.drain,
		},
		Now:     h.d.Now,
		Revoked: h.enroll.Revoked,
		Log:     h.log,
	})
	return hubrpc.NewServer(hubrpc.Deps{
		CA: h.ca, Enroll: h.enroll, Stream: stream,
		ServerNames: serverNames(publicAddr), Now: h.d.Now, Log: h.log, Enrolled: h.enrolled,
	})
}

func (h *hubProc) apiHandler(publicURL, grpcPublicAddr, configPath string, started time.Time) http.Handler {
	metricsH, healthH := h.metricsHandlers(started)
	return api.New(api.Deps{
		Auth: h.auth, Setup: h.setup, Enroll: h.enroll, Catalog: h.catalog, Runs: h.runs, Notify: h.notify,
		Registry: h.reg, Pusher: h.pusher, HubKey: h.keys, AgentKeys: h.keyLog, Reload: h.reload,
		Restores: restoreAPI{Orchestrator: h.restores, store: h.restoreStore, lister: h.archives},
		CAPin:    h.ca.Pin, PublicURL: publicURL, HubURL: grpcPublicAddr, ConfigPath: configPath, Version: h.d.Version, Now: h.d.Now, Log: h.log,
		Metrics: metricsH, Health: healthH,
	})
}

// shutdown stops both servers within the shared shutdown budget.
func (h *hubProc) shutdown(ctx context.Context, httpSrv *http.Server, grpcSrv *grpc.Server) {
	budget := h.d.ShutdownBudget
	if budget <= 0 {
		budget = defaultShutdownBudget
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
	defer cancel()
	defer h.cancelDrain()
	cut := budget - min(drainMargin, budget/4)
	grace := min(grpcGrace, cut)
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := httpSrv.Shutdown(sctx); err != nil {
			h.log.WarnContext(sctx, "HTTP shutdown", "error", err)
			_ = httpSrv.Close()
		}
	})
	wg.Go(func() { h.stopGRPC(sctx, grpcSrv, grace, cut) })
	wg.Wait()
	h.log.InfoContext(sctx, "hub stopped")
}

// stopGRPC stops grpcSrv gracefully for grace, then hard. At cut (from the
// start of the shutdown) it cuts the detached work handlers still wait on,
// and it returns when sctx ends at the latest, handlers or not.
func (h *hubProc) stopGRPC(sctx context.Context, grpcSrv *grpc.Server, grace, cut time.Duration) {
	stopped := make(chan struct{})
	go func() {
		grpcSrv.GracefulStop()
		close(stopped)
	}()
	if waitFor(stopped, grace) {
		return
	}
	grpcSrv.Stop()
	if waitFor(stopped, cut-grace) {
		return
	}
	h.log.WarnContext(sctx, "shutdown: cutting the alert work still in flight; its notifications may be lost")
	h.cancelDrain()
	select {
	case <-stopped:
	case <-sctx.Done():
		h.log.WarnContext(sctx, "shutdown: budget spent with agent stream handlers still running")
	}
}

// waitFor reports whether ch closes within d.
func waitFor(ch <-chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ch:
		return true
	case <-t.C:
		return false
	}
}
