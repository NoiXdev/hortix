package policyrev

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
)

func base() *agentpb.EffectivePolicy {
	return &agentpb.EffectivePolicy{
		Recipients:      []string{"age1a"},
		Timezone:        "Europe/Berlin",
		DefaultPolicyId: "nightly",
		Assignments:     map[string]string{"shop": "hourly", "blog": "nightly", "wiki": "nightly"},
		Policies:        []*agentpb.PolicySpec{{Id: "nightly", Schedule: "0 3 * * *", TargetIds: []string{"s3"}}},
		Targets:         []*agentpb.TargetSpec{{Id: "s3", Type: "s3", S3: &agentpb.S3Spec{Bucket: "b"}}},
	}
}

func TestRevision(t *testing.T) {
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(base())
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	baseRev := hex.EncodeToString(sum[:])

	tests := []struct {
		name   string
		mutate func(p *agentpb.EffectivePolicy)
		same   bool
	}{
		{name: "unchanged", mutate: func(*agentpb.EffectivePolicy) {}, same: true},
		{name: "revision field is ignored", mutate: func(p *agentpb.EffectivePolicy) { p.Revision = "old" }, same: true},
		{name: "timezone", mutate: func(p *agentpb.EffectivePolicy) { p.Timezone = "UTC" }},
		{name: "schedule", mutate: func(p *agentpb.EffectivePolicy) { p.Policies[0].Schedule = "@hourly" }},
		{name: "assignment", mutate: func(p *agentpb.EffectivePolicy) { p.Assignments["shop"] = "nightly" }},
		{name: "target secret", mutate: func(p *agentpb.EffectivePolicy) { p.Targets[0].S3.SecretKey = "x" }},
		{name: "sftp target", mutate: func(p *agentpb.EffectivePolicy) {
			p.Targets[0] = &agentpb.TargetSpec{Id: "s3", Type: "sftp", Sftp: &agentpb.SFTPSpec{Host: "h", PrivateKey: "k"}}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := base()
			tt.mutate(p)
			before := p.GetRevision()
			got, err := Revision(p)
			if err != nil {
				t.Fatal(err)
			}
			if p.GetRevision() != before {
				t.Fatalf("Revision modified its input: %q", p.GetRevision())
			}
			if (got == baseRev) != tt.same {
				t.Fatalf("revision = %q, base %q, want same=%v", got, baseRev, tt.same)
			}
			// Map order must not matter: repeat and compare.
			for range 20 {
				if again, _ := Revision(p); again != got {
					t.Fatalf("revision not deterministic: %q vs %q", again, got)
				}
			}
		})
	}
}
