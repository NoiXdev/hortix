package catalog

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
)

func (f *fixture) setAgentKey(t *testing.T, targetID string, agentID uuid.UUID, k AgentKey) {
	t.Helper()
	if err := f.cat.SetTargetAgentKey(context.Background(), targetID, agentID, k); err != nil {
		t.Fatalf("set agent key: %v", err)
	}
}

// An agent with its own key for a target gets that key in place of the
// target's shared one; every other agent, and the hub itself, keeps the
// shared key.
func TestEffectiveUsesAgentKey(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	s3 := f.createTarget(t, "s3")
	sf, err := f.cat.CreateTarget(ctx, sftpTarget("sftp"))
	if err != nil {
		t.Fatal(err)
	}
	f.createPolicy(t, "default", s3.ID, sf.ID)
	if _, err := f.db.Exec(`UPDATE policies SET is_default = 1`); err != nil {
		t.Fatal(err)
	}
	web, db := f.addAgent(t, "web"), f.addAgent(t, "db")
	f.setAgentKey(t, s3.ID, web, AgentKey{AccessKey: "AK-web", SecretKey: "SK-web"})
	f.setAgentKey(t, sf.ID, web, AgentKey{User: "web-user", PrivateKey: "PK-web"})
	f.setAgentKey(t, sf.ID, db, AgentKey{PrivateKey: "PK-db"}) // empty user keeps the target's

	tests := []struct {
		name    string
		agent   uuid.UUID
		wantS3  [2]string // access, secret
		wantSFT [2]string // user, private key
	}{
		{"own keys", web, [2]string{"AK-web", "SK-web"}, [2]string{"web-user", "PK-web"}},
		{"shared s3, own sftp key", db, [2]string{"AK-s3", "SK-s3"}, [2]string{"u123", "PK-db"}},
		{"no own keys", f.addAgent(t, "new"), [2]string{"AK-s3", "SK-s3"}, [2]string{"u123", "PK-sftp"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ep, err := f.cat.Effective(ctx, tt.agent, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			byID := map[string]*agentpb.TargetSpec{}
			for _, ts := range ep.GetTargets() {
				byID[ts.GetId()] = ts
			}
			gotS3 := byID[s3.ID].GetS3()
			if got := [2]string{gotS3.GetAccessKey(), gotS3.GetSecretKey()}; got != tt.wantS3 {
				t.Errorf("s3 keys = %v, want %v", got, tt.wantS3)
			}
			gotSFTP := byID[sf.ID].GetSftp()
			if got := [2]string{gotSFTP.GetUser(), gotSFTP.GetPrivateKey()}; got != tt.wantSFT {
				t.Errorf("sftp = %v, want %v", got, tt.wantSFT)
			}
			for id, ts := range byID {
				spec, err := f.cat.AgentTargetSpec(ctx, id, tt.agent)
				if err != nil {
					t.Fatal(err)
				}
				if !proto.Equal(spec, ts) {
					t.Errorf("AgentTargetSpec(%s) = %v, want %v", id, spec, ts)
				}
			}
		})
	}
	hub, err := f.cat.TargetSpec(ctx, s3.ID)
	if err != nil {
		t.Fatal(err)
	}
	if hub.GetS3().GetAccessKey() != "AK-s3" {
		t.Errorf("hub spec access key = %q, want the shared AK-s3", hub.GetS3().GetAccessKey())
	}
}

func TestSetTargetAgentKeyErrors(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	s3 := f.createTarget(t, "s3")
	sf, err := f.cat.CreateTarget(ctx, sftpTarget("sftp"))
	if err != nil {
		t.Fatal(err)
	}
	web, gone := f.addAgent(t, "web"), f.addAgent(t, "gone")
	f.revoke(t, gone)

	tests := []struct {
		name   string
		target string
		agent  uuid.UUID
		key    AgentKey
		want   error
	}{
		{"unknown target", "nope", web, AgentKey{AccessKey: "a", SecretKey: "s"}, ErrNotFound},
		{"unknown agent", s3.ID, uuid.New(), AgentKey{AccessKey: "a", SecretKey: "s"}, ErrNotFound},
		{"revoked agent", s3.ID, gone, AgentKey{AccessKey: "a", SecretKey: "s"}, ErrNotFound},
		{"s3 without secret", s3.ID, web, AgentKey{AccessKey: "a"}, ErrInvalid},
		{"s3 without access key", s3.ID, web, AgentKey{SecretKey: "s"}, ErrInvalid},
		{"s3 with sftp fields", s3.ID, web, AgentKey{AccessKey: "a", SecretKey: "s", PrivateKey: "p"}, ErrInvalid},
		{"sftp without private key", sf.ID, web, AgentKey{User: "u"}, ErrInvalid},
		{"sftp with s3 fields", sf.ID, web, AgentKey{PrivateKey: "p", AccessKey: "a"}, ErrInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := f.cat.SetTargetAgentKey(ctx, tt.target, tt.agent, tt.key); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestTargetAgentKeysListReplaceDelete(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	s3 := f.createTarget(t, "s3")
	web, db := f.addAgent(t, "web"), f.addAgent(t, "db")
	f.setAgentKey(t, s3.ID, web, AgentKey{AccessKey: "AK-1", SecretKey: "SK-1"})
	f.clk.advance(1e9)
	f.setAgentKey(t, s3.ID, db, AgentKey{AccessKey: "AK-db", SecretKey: "SK-db"})
	f.setAgentKey(t, s3.ID, web, AgentKey{AccessKey: "AK-2", SecretKey: "SK-2"}) // replaces

	got, err := f.cat.TargetAgentKeys(ctx, s3.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []AgentKeyInfo{
		{AgentID: db, Agent: "db", UpdatedAt: f.clk.now()},
		{AgentID: web, Agent: "web", UpdatedAt: f.clk.now()},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %+v, want %+v", got, want)
	}
	spec, err := f.cat.AgentTargetSpec(ctx, s3.ID, web)
	if err != nil {
		t.Fatal(err)
	}
	if spec.GetS3().GetAccessKey() != "AK-2" {
		t.Fatalf("access key = %q, want the replaced AK-2", spec.GetS3().GetAccessKey())
	}

	if err := f.cat.DeleteTargetAgentKey(ctx, s3.ID, web); err != nil {
		t.Fatal(err)
	}
	if err := f.cat.DeleteTargetAgentKey(ctx, s3.ID, web); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete err = %v, want ErrNotFound", err)
	}
	if spec, err = f.cat.AgentTargetSpec(ctx, s3.ID, web); err != nil || spec.GetS3().GetAccessKey() != "AK-s3" {
		t.Fatalf("after delete: %v, %v; want the shared key", spec, err)
	}
	if _, err := f.cat.AgentTargetSpec(ctx, "nope", web); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown target err = %v, want ErrNotFound", err)
	}

	// Deleting the target drops its agent keys.
	if err := f.cat.DeleteTarget(ctx, s3.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := f.db.QueryRow(`SELECT count(*) FROM target_agent_keys`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("agent keys after target delete = %d, want 0", n)
	}
}
