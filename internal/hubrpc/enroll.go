package hubrpc

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/ca"
	"github.com/noixdev/hortix/internal/enroll"
)

// Enroll trades a one-time token and a CSR for the agent's first certificate.
// The name and CSR are validated before the token is claimed so a bad
// request never uses one up. The token is never echoed back.
func (s *service) Enroll(ctx context.Context, req *agentpb.EnrollRequest) (*agentpb.EnrollResponse, error) {
	const m = agentpb.AgentService_Enroll_FullMethodName
	if err := ca.CheckAgentName(req.GetName()); err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid agent name")
	}
	if err := ca.CheckCSR(req.GetCsrPem()); err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid certificate request")
	}
	tok, err := enroll.Parse(req.GetToken())
	if err != nil {
		return nil, errTokenRejected()
	}
	id, err := s.d.Enroll.Claim(ctx, tok, req.GetName())
	if err != nil {
		if errors.Is(err, enroll.ErrTokenInvalid) {
			return nil, errTokenRejected()
		}
		return nil, s.internal(ctx, m, "enrollment failed", fmt.Errorf("claim token: %w", err), "name", req.GetName())
	}
	certPEM, cert, err := s.d.CA.SignAgentCSR(req.GetCsrPem(), id, req.GetName())
	if err != nil {
		return nil, s.internal(ctx, m, "enrollment failed", fmt.Errorf("sign agent certificate: %w", err), "agent_id", id.String())
	}
	if err := s.d.Enroll.RegisterCert(ctx, id, ca.SerialHex(cert), cert.NotAfter); err != nil {
		return nil, s.internal(ctx, m, "enrollment failed", fmt.Errorf("register certificate: %w", err), "agent_id", id.String(), "serial", ca.SerialHex(cert))
	}
	if s.d.Enrolled != nil {
		s.d.Enrolled(ctx, id)
	}
	return &agentpb.EnrollResponse{CertPem: certPEM, CaPem: s.d.CA.CAPEM(), AgentId: id.String()}, nil
}

func errTokenRejected() error {
	return status.Error(codes.PermissionDenied, "enrollment token rejected")
}

// Renew issues a fresh certificate for the authenticated agent and swaps the
// registered serial in one step.
func (s *service) Renew(ctx context.Context, req *agentpb.RenewRequest) (*agentpb.EnrollResponse, error) {
	const m = agentpb.AgentService_Renew_FullMethodName
	agent, ok := AgentFrom(ctx)
	oldSerial, _ := serialFrom(ctx)
	if !ok {
		return nil, errUnauthenticated()
	}
	if err := ca.CheckCSR(req.GetCsrPem()); err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid certificate request")
	}
	certPEM, cert, err := s.d.CA.SignAgentCSR(req.GetCsrPem(), agent.ID, agent.Name)
	if err != nil {
		return nil, s.internal(ctx, m, "renewal failed", fmt.Errorf("sign agent certificate: %w", err), "agent_id", agent.ID.String(), "serial", oldSerial)
	}
	if err := s.d.Enroll.Renew(ctx, agent.ID, oldSerial, ca.SerialHex(cert), cert.NotAfter); err != nil {
		if errors.Is(err, enroll.ErrUnknownAgent) {
			return nil, errUnauthenticated()
		}
		return nil, s.internal(ctx, m, "renewal failed", fmt.Errorf("swap certificate: %w", err), "agent_id", agent.ID.String(), "serial", oldSerial)
	}
	return &agentpb.EnrollResponse{CertPem: certPEM, CaPem: s.d.CA.CAPEM(), AgentId: agent.ID.String()}, nil
}
