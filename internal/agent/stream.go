package agent

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
)

const (
	defaultHeartbeat = 30 * time.Second
	minHeartbeat     = 5 * time.Second
	initialBackoff   = time.Second
	maxBackoff       = 60 * time.Second
	// resetAfter is how long a session must have lasted for the backoff to
	// start over.
	resetAfter = 60 * time.Second
)

// Handler reacts to the hub stream.
type Handler interface {
	// OnConnect runs at the start of every session; send is safe for
	// concurrent use. An error ends the session.
	OnConnect(send func(*agentpb.AgentMessage) error) error
	// OnMessage handles one hub message. An error ends the session.
	OnMessage(m *agentpb.HubMessage) error
}

// StreamOptions tune RunStream. Zero values use the defaults.
type StreamOptions struct {
	// Heartbeat is the heartbeat interval: 30s by default, at least 5s.
	Heartbeat time.Duration
	Version   string
	Now       func() time.Time
	// Sleep waits d or returns ctx's error.
	Sleep func(ctx context.Context, d time.Duration) error
	// Jitter returns a value in [0,1); the default is math/rand/v2.
	Jitter func() float64
	// Log receives why each session ended; nil discards.
	Log *slog.Logger
}

func (o StreamOptions) withDefaults() StreamOptions {
	if o.Heartbeat == 0 {
		o.Heartbeat = defaultHeartbeat
	}
	o.Heartbeat = max(o.Heartbeat, minHeartbeat)
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Sleep == nil {
		o.Sleep = sleep
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Jitter == nil {
		o.Jitter = rand.Float64
	}
	return o
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// RunStream keeps a stream to the hub up until ctx is done and then returns
// ctx.Err(). Each session dials, opens AgentStream, calls h.OnConnect, sends a
// heartbeat every opts.Heartbeat and feeds hub messages to h.OnMessage. After
// a failed or ended session it waits base-jitter*base/2 (base is 1s, doubling
// to 60s, back to 1s after a session longer than 60s) and reconnects.
func RunStream(ctx context.Context, dial func(context.Context) (*grpc.ClientConn, error), h Handler, opts StreamOptions) error {
	opts = opts.withDefaults()
	base := initialBackoff
	for {
		start := opts.Now()
		err := session(ctx, dial, h, opts)
		if ctxErr := ctx.Err(); ctxErr != nil {
			opts.Log.LogAttrs(ctx, slog.LevelDebug, "stream session ended", slog.Any("error", err))
			return ctxErr
		}
		opts.Log.LogAttrs(ctx, slog.LevelWarn, "stream session ended", slog.Any("error", err))
		if opts.Now().Sub(start) > resetAfter {
			base = initialBackoff
		}
		if err := opts.Sleep(ctx, base-time.Duration(opts.Jitter()*0.5*float64(base))); err != nil {
			return err
		}
		base = min(base*2, maxBackoff)
	}
}

// session runs one connection to its end and always closes the connection.
func session(ctx context.Context, dial func(context.Context) (*grpc.ClientConn, error), h Handler, opts StreamOptions) error {
	conn, err := dial(ctx)
	if err != nil {
		return fmt.Errorf("dial hub: %w", err)
	}
	defer func() { _ = conn.Close() }()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := agentpb.NewAgentServiceClient(conn).AgentStream(ctx)
	if err != nil {
		return fmt.Errorf("open stream: %w", err)
	}
	var sendMu sync.Mutex
	send := func(m *agentpb.AgentMessage) error {
		sendMu.Lock()
		defer sendMu.Unlock()
		return stream.Send(m)
	}
	if err := h.OnConnect(send); err != nil {
		return fmt.Errorf("handle connect: %w", err)
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		heartbeat(ctx, send, opts)
		cancel() // a failed heartbeat ends the session via Recv
	}()
	defer wg.Wait()
	defer cancel()

	for {
		m, err := stream.Recv()
		if err != nil {
			return fmt.Errorf("receive from hub: %w", err)
		}
		if err := h.OnMessage(m); err != nil {
			return fmt.Errorf("handle hub message: %w", err)
		}
	}
}

// heartbeat sends one heartbeat immediately and then one per interval, until
// ctx is done or a send fails.
func heartbeat(ctx context.Context, send func(*agentpb.AgentMessage) error, opts StreamOptions) {
	t := time.NewTicker(opts.Heartbeat)
	defer t.Stop()
	for {
		hb := &agentpb.Heartbeat{Version: opts.Version, SentAt: timestamppb.New(opts.Now())}
		if err := send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_Heartbeat{Heartbeat: hb}}); err != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
