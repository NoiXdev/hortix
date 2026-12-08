package agent

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
)

const cacheSecret = "SUPER-SECRET-KEY-VALUE"

func samplePolicy() *agentpb.EffectivePolicy {
	return &agentpb.EffectivePolicy{
		Revision:        "rev1",
		Recipients:      []string{"age1abc"},
		DefaultPolicyId: "p-default",
		Assignments:     map[string]string{"shop": "p-shop"},
		Policies: []*agentpb.PolicySpec{
			{Id: "p-default", Name: "default", Schedule: "0 3 * * *", TargetIds: []string{"t1"}},
			{Id: "p-shop", Name: "shop", Schedule: "@hourly", KeepLast: 3},
		},
		Targets: []*agentpb.TargetSpec{{Id: "t1", Name: "main", Type: "s3",
			S3: &agentpb.S3Spec{Endpoint: "minio:9000", Bucket: "b", AccessKey: "AKIA-PLAIN", SecretKey: cacheSecret}}},
		Credentials: []*agentpb.CredentialSpec{{Id: "db", User: "u", Password: "DB-PASSWORD-PLAIN"}},
	}
}

func TestPolicyCacheRoundTrip(t *testing.T) {
	c := &PolicyCache{Dir: t.TempDir(), Key: [32]byte{1}}
	if _, err := c.Load(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load without file = %v, want os.ErrNotExist", err)
	}
	want := samplePolicy()
	if err := c.Save(want); err != nil {
		t.Fatal(err)
	}
	got, err := c.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(got, want) {
		t.Fatalf("loaded policy differs: %v", got)
	}
	fi, err := os.Stat(filepath.Join(c.Dir, "agent", "policy.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", fi.Mode().Perm())
	}
	// A second save replaces the first.
	want.Revision = "rev2"
	if err := c.Save(want); err != nil {
		t.Fatal(err)
	}
	if got, err = c.Load(); err != nil || got.GetRevision() != "rev2" {
		t.Fatalf("after resave: %v, %v", got.GetRevision(), err)
	}
}

func TestPolicyCacheEncrypted(t *testing.T) {
	c := &PolicyCache{Dir: t.TempDir(), Key: [32]byte{2}}
	if err := c.Save(samplePolicy()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(c.Dir, "agent", "policy.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 {
		t.Fatal("cache file is empty")
	}
	for _, s := range []string{cacheSecret, "AKIA-PLAIN", "DB-PASSWORD-PLAIN", "minio:9000", "age1abc"} {
		if bytes.Contains(raw, []byte(s)) {
			t.Fatalf("cache file contains plaintext %q", s)
		}
	}
}

func TestPolicyCacheWrongKey(t *testing.T) {
	dir := t.TempDir()
	if err := (&PolicyCache{Dir: dir, Key: [32]byte{3}}).Save(samplePolicy()); err != nil {
		t.Fatal(err)
	}
	_, err := (&PolicyCache{Dir: dir, Key: [32]byte{4}}).Load()
	if err == nil {
		t.Fatal("Load with the wrong key succeeded")
	}
	if errors.Is(err, os.ErrNotExist) {
		t.Fatal("a decryption failure must not look like a missing cache")
	}
	if bytes.Contains([]byte(err.Error()), []byte(cacheSecret)) {
		t.Fatal("error leaks plaintext")
	}
}

func TestResolvePolicy(t *testing.T) {
	pol := func(id string) *agentpb.PolicySpec { return &agentpb.PolicySpec{Id: id} }
	tests := []struct {
		name   string
		p      *agentpb.EffectivePolicy
		job    string
		wantID string
		wantOK bool
	}{
		{"assigned", &agentpb.EffectivePolicy{
			Policies: []*agentpb.PolicySpec{pol("a"), pol("d")}, DefaultPolicyId: "d",
			Assignments: map[string]string{"shop": "a"}}, "shop", "a", true},
		{"default", &agentpb.EffectivePolicy{
			Policies: []*agentpb.PolicySpec{pol("a"), pol("d")}, DefaultPolicyId: "d",
			Assignments: map[string]string{"shop": "a"}}, "blog", "d", true},
		{"none: no default", &agentpb.EffectivePolicy{
			Policies: []*agentpb.PolicySpec{pol("a")}, Assignments: map[string]string{"shop": "a"}}, "blog", "", false},
		{"none: default missing from policies", &agentpb.EffectivePolicy{
			Policies: []*agentpb.PolicySpec{pol("a")}, DefaultPolicyId: "gone"}, "blog", "", false},
		{"assigned to missing policy never falls back to default", &agentpb.EffectivePolicy{
			Policies: []*agentpb.PolicySpec{pol("d")}, DefaultPolicyId: "d",
			Assignments: map[string]string{"shop": "gone"}}, "shop", "", false},
		{"nil policy", nil, "shop", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ResolvePolicy(tt.p, tt.job)
			if ok != tt.wantOK || got.GetId() != tt.wantID {
				t.Fatalf("ResolvePolicy = (%q, %v), want (%q, %v)", got.GetId(), ok, tt.wantID, tt.wantOK)
			}
		})
	}
}
