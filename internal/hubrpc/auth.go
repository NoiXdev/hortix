package hubrpc

import (
	"context"
	"crypto/x509"
	"errors"
	"log/slog"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/ca"
	"github.com/noixdev/hortix/internal/enroll"
)

type identityKey struct{}

// identity is what the interceptor resolved for an authenticated call.
type identity struct {
	agent  enroll.Agent
	serial string // of the presented leaf
}

// AgentFrom returns the agent the auth interceptor authenticated.
func AgentFrom(ctx context.Context) (enroll.Agent, bool) {
	id, ok := ctx.Value(identityKey{}).(identity)
	return id.agent, ok
}

func serialFrom(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(identityKey{}).(identity)
	return id.serial, ok
}

func errUnauthenticated() error {
	return status.Error(codes.Unauthenticated, "authentication required")
}

func (s *service) authUnary(ctx context.Context, req any, info *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
	if info.FullMethod == agentpb.AgentService_Enroll_FullMethodName {
		return h(ctx, req)
	}
	ctx, err := s.authenticate(ctx, info.FullMethod)
	if err != nil {
		return nil, err
	}
	return h(ctx, req)
}

func (s *service) authStream(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, h grpc.StreamHandler) error {
	ctx, err := s.authenticate(ss.Context(), info.FullMethod)
	if err != nil {
		return err
	}
	return h(srv, &ctxStream{ServerStream: ss, ctx: ctx})
}

type ctxStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (c *ctxStream) Context() context.Context { return c.ctx }

// authenticate verifies the peer leaf against the CA, resolves its serial to
// a live agent and requires the certificate's agent id to match. Every
// rejection is the same generic Unauthenticated for the caller, so unknown
// and revoked serials cannot be told apart; the reason is logged server-side.
func (s *service) authenticate(ctx context.Context, method string) (context.Context, error) {
	reject := func(reason string, attrs ...any) (context.Context, error) {
		s.log.LogAttrs(ctx, slog.LevelInfo, "client rejected", append([]slog.Attr{
			slog.String("method", method), slog.String("reason", reason)}, toAttrs(attrs)...)...)
		return ctx, errUnauthenticated()
	}
	leaf := peerLeaf(ctx)
	if leaf == nil {
		return reject("no client certificate")
	}
	serial := ca.SerialHex(leaf)
	id, err := s.d.CA.VerifyClient(leaf)
	if err != nil {
		return reject("bad identity", "serial", serial, "error", err)
	}
	agent, err := s.d.Enroll.AgentBySerial(ctx, serial)
	if err != nil {
		if errors.Is(err, enroll.ErrUnknownAgent) {
			return reject("unknown or revoked certificate", "serial", serial, "agent_id", id.String())
		}
		return ctx, s.internal(ctx, method, "authentication failed", err, "serial", serial, "agent_id", id.String())
	}
	if agent.ID != id {
		return reject("agent id mismatch", "serial", serial, "agent_id", id.String())
	}
	// First use of a certificate supersedes the agent's older ones (see
	// enroll.Service.Renew).
	if err := s.d.Enroll.Confirm(ctx, agent.ID, serial); err != nil {
		return ctx, s.internal(ctx, method, "authentication failed", err, "serial", serial, "agent_id", id.String())
	}
	return context.WithValue(ctx, identityKey{}, identity{agent: agent, serial: serial}), nil
}

func toAttrs(kv []any) []slog.Attr {
	var out []slog.Attr
	for i := 0; i+1 < len(kv); i += 2 {
		out = append(out, slog.Any(kv[i].(string), kv[i+1]))
	}
	return out
}

// internal logs err server-side and returns the generic status for the
// client. A cancelled or timed-out context maps to its own gRPC code and is
// logged at Debug only.
func (s *service) internal(ctx context.Context, method, msg string, err error, kv ...any) error {
	attrs := append([]slog.Attr{slog.String("method", method), slog.Any("error", err)}, toAttrs(kv)...)
	switch {
	case errors.Is(err, context.Canceled):
		s.log.LogAttrs(ctx, slog.LevelDebug, msg, attrs...)
		return status.Error(codes.Canceled, "request cancelled")
	case errors.Is(err, context.DeadlineExceeded):
		s.log.LogAttrs(ctx, slog.LevelDebug, msg, attrs...)
		return status.Error(codes.DeadlineExceeded, "deadline exceeded")
	}
	s.log.LogAttrs(ctx, slog.LevelError, msg, attrs...)
	return status.Error(codes.Internal, msg)
}

func peerLeaf(ctx context.Context) *x509.Certificate {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return nil
	}
	info, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(info.State.PeerCertificates) == 0 {
		return nil
	}
	return info.State.PeerCertificates[0]
}
