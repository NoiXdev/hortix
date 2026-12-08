package agent

import (
	"context"
	"database/sql"
	"log/slog"
	"net"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/ca"
	"github.com/noixdev/hortix/internal/enroll"
	"github.com/noixdev/hortix/internal/hubrpc"
	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

const (
	hubName = "hub.test"
	hubAddr = hubName + ":8443"
)

type idleStream struct{}

func (idleStream) Serve(context.Context, enroll.Agent, agentpb.AgentService_AgentStreamServer) error {
	return nil
}

// hub is a real hub gRPC server (store, CA, enrollment) on bufconn.
type hub struct {
	ca  *ca.CA
	enr *enroll.Service
	lis *bufconn.Listener
	db  *sql.DB
}

func newHub(t *testing.T) *hub { return newHubWith(t, idleStream{}) }

func newHubWith(t *testing.T, stream hubrpc.StreamHandler) *hub {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var key [32]byte
	key[0] = 9
	c := ca.New(st, secretbox.New(key), time.Now)
	if err := c.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	h := &hub{ca: c, enr: enroll.New(st.DB(), time.Now), lis: bufconn.Listen(1 << 20), db: st.DB()}
	srv := hubrpc.NewServer(hubrpc.Deps{CA: c, Enroll: h.enr, Stream: stream, ServerNames: []string{hubName}, Now: time.Now, Log: slog.New(slog.DiscardHandler)})
	go func() { _ = srv.Serve(h.lis) }()
	t.Cleanup(srv.Stop)
	return h
}

func (h *hub) dialer() grpc.DialOption {
	return grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return h.lis.Dial() })
}

// token returns an encoded single-use token carrying the given CA pin.
func (h *hub) token(t *testing.T, pin [32]byte) string {
	t.Helper()
	tok, err := h.enr.CreateToken(context.Background(), 1, time.Hour, "test")
	if err != nil {
		t.Fatal(err)
	}
	tok.CAPin = pin
	return enroll.Format(tok)
}

// enrolled enrolls a fresh agent into a temp dir.
func (h *hub) enrolled(t *testing.T, name string) (*Identity, string) {
	t.Helper()
	dir := t.TempDir()
	id, err := Enroll(context.Background(), hubAddr, h.token(t, h.ca.Pin()), name, "test", dir, h.dialer())
	if err != nil {
		t.Fatal(err)
	}
	return id, dir
}
