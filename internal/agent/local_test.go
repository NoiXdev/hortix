package agent

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/ca"
)

// localSigner is the all-in-one hub's in-process enrollment against h.
func (h *hub) localSigner() LocalSigner {
	return func(ctx context.Context, csrPEM []byte, name string) (uuid.UUID, []byte, []byte, error) {
		id, err := h.enr.RegisterLocal(ctx, name)
		if err != nil {
			return uuid.Nil, nil, nil, err
		}
		certPEM, cert, err := h.ca.SignAgentCSR(csrPEM, id, name)
		if err != nil {
			return uuid.Nil, nil, nil, err
		}
		if err := h.enr.RegisterCert(ctx, id, ca.SerialHex(cert), cert.NotAfter); err != nil {
			return uuid.Nil, nil, nil, err
		}
		return id, certPEM, h.ca.CAPEM(), nil
	}
}

func TestEnrollLocal(t *testing.T) {
	h := newHub(t)
	tests := []struct {
		name     string
		agent    string
		sign     func(LocalSigner) LocalSigner
		enrolled bool // an identity exists before the call
		wantErr  string
	}{
		{name: "fresh", agent: "local"},
		{name: "already enrolled", agent: "local", enrolled: true, wantErr: "agent already enrolled"},
		{name: "sign fails", agent: "local", wantErr: "sign agent certificate: boom",
			sign: func(LocalSigner) LocalSigner {
				return func(context.Context, []byte, string) (uuid.UUID, []byte, []byte, error) {
					return uuid.Nil, nil, nil, errors.New("boom")
				}
			}},
		{name: "certificate for another key", agent: "local", wantErr: "does not match the agent key",
			sign: func(valid LocalSigner) LocalSigner {
				return func(ctx context.Context, _ []byte, name string) (uuid.UUID, []byte, []byte, error) {
					key, err := generateKey()
					if err != nil {
						return uuid.Nil, nil, nil, err
					}
					other, err := makeCSR(key, name)
					if err != nil {
						return uuid.Nil, nil, nil, err
					}
					return valid(ctx, other, name)
				}
			}},
		{name: "invalid name", agent: "bad\nname", wantErr: "check agent name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			sign := h.localSigner()
			if tt.sign != nil {
				sign = tt.sign(sign)
			}
			if tt.enrolled {
				if _, err := EnrollLocal(ctx, tt.agent, dir, h.localSigner()); err != nil {
					t.Fatal(err)
				}
			}
			id, err := EnrollLocal(ctx, tt.agent, dir, sign)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				if !tt.enrolled {
					if _, err := os.Stat(filepath.Join(dir, identityDir, metaFile)); !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("identity written after a failed enrollment: %v", err)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := LoadIdentity(dir)
			if err != nil {
				t.Fatal(err)
			}
			if loaded.AgentID() != id.AgentID() || loaded.Name() != tt.agent {
				t.Errorf("loaded %s/%q, want %s/%q", loaded.AgentID(), loaded.Name(), id.AgentID(), tt.agent)
			}
			a, err := h.enr.ListAgents(ctx)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, x := range a {
				found = found || x.ID == id.AgentID()
			}
			if !found {
				t.Errorf("agent %s is not registered on the hub", id.AgentID())
			}
			// The identity authenticates against the hub like an enrolled one.
			conn, err := Dial(ctx, hubAddr, loaded, h.dialer())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			if err := Renew(ctx, conn, loaded); err != nil {
				t.Fatalf("Renew with the local identity: %v", err)
			}
		})
	}
}
