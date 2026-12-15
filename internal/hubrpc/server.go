// Package hubrpc is the hub's gRPC surface for agents: enrollment, renewal
// and the mTLS-authenticated AgentStream.
package hubrpc

import (
	"context"
	"crypto/tls"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/ca"
	"github.com/noixdev/hortix/internal/enroll"
)

// maxRecvMsgSize bounds one inbound message (inventories and run results
// carry manifests). A peer without a client certificate is held to the much
// smaller pre-auth budget (preauth.go).
const maxRecvMsgSize = 16 << 20

// maxConcurrentStreams bounds the streams of one connection; an agent uses
// one AgentStream and the odd unary call.
const maxConcurrentStreams = 16

// StreamHandler serves one authenticated agent stream.
type StreamHandler interface {
	Serve(ctx context.Context, a enroll.Agent, s agentpb.AgentService_AgentStreamServer) error
}

// Deps are the collaborators of the server.
type Deps struct {
	CA     *ca.CA
	Enroll *enroll.Service
	Stream StreamHandler
	// ServerNames are the DNS names and IPs the server certificate covers.
	ServerNames []string
	Now         func() time.Time
	// PreAuthTimeout closes a connection without a client certificate this
	// long after its handshake; zero means 30 seconds.
	PreAuthTimeout time.Duration
	// Log receives server-side traces of failures that clients only see as
	// generic statuses. Nil discards. Tokens, CSRs and keys are never logged.
	Log *slog.Logger
	// Enrolled, when set, runs after every successful enrolment, before the
	// response goes out. It must not block: the hub starts a policy push.
	Enrolled func(ctx context.Context, agentID uuid.UUID)
}

type service struct {
	d   Deps
	log *slog.Logger
}

// NewServer builds the gRPC server. The CA's Ensure must have run first:
// NewServer panics otherwise (the CA's Pool does), so a mis-wired hub never
// serves with an empty trust pool. The server certificate is fetched per
// handshake, so rotation needs no restart.
func NewServer(d Deps) *grpc.Server {
	s := &service{d: d, log: d.Log}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
		ClientAuth: tls.VerifyClientCertIfGiven,
		ClientCAs:  d.CA.Pool(),
		// Client chains are verified at the injected time, like the CA's own
		// checks; nil means the wall clock.
		Time: d.Now,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			c, err := d.CA.ServerCert(d.ServerNames)
			if err != nil {
				return nil, err
			}
			return &c, nil
		},
	}
	timeout := d.PreAuthTimeout
	if timeout <= 0 {
		timeout = defaultPreAuthTimeout
	}
	srv := grpc.NewServer(
		grpc.Creds(preAuthCreds{TransportCredentials: credentials.NewTLS(tlsCfg), timeout: timeout}),
		grpc.ConnectionTimeout(handshakeTimeout),
		grpc.MaxConcurrentStreams(maxConcurrentStreams),
		grpc.MaxRecvMsgSize(maxRecvMsgSize),
		grpc.UnaryInterceptor(s.authUnary),
		grpc.StreamInterceptor(s.authStream),
	)
	agentpb.RegisterAgentServiceServer(srv, s)
	return srv
}

// AgentStream hands the authenticated agent and stream to the handler.
func (s *service) AgentStream(stream agentpb.AgentService_AgentStreamServer) error {
	a, ok := AgentFrom(stream.Context())
	if !ok {
		return errUnauthenticated()
	}
	return s.d.Stream.Serve(stream.Context(), a, stream)
}
