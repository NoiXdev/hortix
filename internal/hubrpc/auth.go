package hubrpc

import (
	"context"
	"crypto/x509"
	"errors"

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
	ctx, err := s.authenticate(ctx)
	if err != nil {
		return nil, err
	}
	return h(ctx, req)
}

func (s *service) authStream(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, h grpc.StreamHandler) error {
	ctx, err := s.authenticate(ss.Context())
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
// failure is the same generic Unauthenticated, so callers cannot tell an
// unknown serial from a revoked one.
func (s *service) authenticate(ctx context.Context) (context.Context, error) {
	leaf := peerLeaf(ctx)
	if leaf == nil {
		return ctx, errUnauthenticated()
	}
	id, err := s.d.CA.VerifyClient(leaf)
	if err != nil {
		return ctx, errUnauthenticated()
	}
	serial := ca.SerialHex(leaf)
	agent, err := s.d.Enroll.AgentBySerial(ctx, serial)
	if err != nil {
		if errors.Is(err, enroll.ErrUnknownAgent) {
			return ctx, errUnauthenticated()
		}
		return ctx, status.Error(codes.Internal, "authentication failed")
	}
	if agent.ID != id {
		return ctx, errUnauthenticated()
	}
	return context.WithValue(ctx, identityKey{}, identity{agent: agent, serial: serial}), nil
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
