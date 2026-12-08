package hubrpc

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/test/bufconn"

	"github.com/noixdev/hortix/internal/agentpb"
)

// TestHandshakeUsesInjectedClock checks that the TLS layer verifies client
// certificates at the injected time, not the wall clock.
func TestHandshakeUsesInjectedClock(t *testing.T) {
	tests := []struct {
		name   string
		offset time.Duration
		served bool
	}{
		{name: "certificate valid now", offset: 0, served: true},
		{name: "certificate expired at the injected time", offset: 100 * 24 * time.Hour, served: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			_, _, cert := e.enrolled(t, "web-1")

			rec := &recorder{}
			lis := bufconn.Listen(1 << 20)
			srv := NewServer(Deps{CA: e.ca, Enroll: e.enr, Stream: rec, ServerNames: []string{serverName},
				Now: func() time.Time { return time.Now().Add(tt.offset) }, Log: slog.New(slog.DiscardHandler)})
			go func() { _ = srv.Serve(lis) }()
			t.Cleanup(srv.Stop)

			cfg := &tls.Config{RootCAs: e.ca.Pool(), ServerName: serverName, Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
			conn, err := grpc.NewClient("passthrough:///hub",
				grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
				grpc.WithTransportCredentials(credentials.NewTLS(cfg)))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close() })

			err = streamErr(t, agentpb.NewAgentServiceClient(conn))
			if served := errors.Is(err, io.EOF); served != tt.served {
				t.Fatalf("stream err = %v, served = %v, want %v", err, served, tt.served)
			}
			if got := len(rec.served()) == 1; got != tt.served {
				t.Fatalf("handler ran = %v, want %v", got, tt.served)
			}
		})
	}
}
