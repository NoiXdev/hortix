package agent

import (
	"fmt"
	"os"
	"path/filepath"

	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/secretbox"
)

const (
	policyCacheFile = "policy.bin"
	policyCacheAAD  = "policy-cache"
)

// PolicyCache keeps the last effective policy on disk so the agent can
// schedule jobs while the hub is unreachable. The policy holds target
// secrets, so the file is sealed with AES-256-GCM under Key (see
// Identity.CacheKey). Dir is the data directory LoadIdentity uses.
type PolicyCache struct {
	Dir string
	Key [32]byte
}

func (c *PolicyCache) dir() string { return filepath.Join(c.Dir, identityDir) }

// Save seals and atomically writes the policy (0600).
func (c *PolicyCache) Save(p *agentpb.EffectivePolicy) error {
	plain, err := proto.Marshal(p)
	if err != nil {
		return fmt.Errorf("marshal policy: %w", err)
	}
	sealed, err := secretbox.New(c.Key).Seal(plain, []byte(policyCacheAAD))
	if err != nil {
		return fmt.Errorf("seal policy cache: %w", err)
	}
	if err := writeFileAtomic(c.dir(), policyCacheFile, sealed, 0o600); err != nil {
		return fmt.Errorf("write policy cache: %w", err)
	}
	return nil
}

// Load reads the cached policy. The error wraps os.ErrNotExist when there is
// no cache; a file that cannot be opened with Key is a distinct error that
// carries no plaintext.
func (c *PolicyCache) Load() (*agentpb.EffectivePolicy, error) {
	sealed, err := os.ReadFile(filepath.Join(c.dir(), policyCacheFile)) //nolint:gosec // the agent data directory is chosen by the operator
	if err != nil {
		return nil, fmt.Errorf("read policy cache: %w", err)
	}
	plain, err := secretbox.New(c.Key).Open(sealed, []byte(policyCacheAAD))
	if err != nil {
		return nil, fmt.Errorf("decrypt policy cache: %w", err)
	}
	p := &agentpb.EffectivePolicy{}
	if err := proto.Unmarshal(plain, p); err != nil {
		return nil, fmt.Errorf("decode policy cache: %w", err)
	}
	return p, nil
}

// ResolvePolicy returns the policy that applies to job: its explicit
// assignment, otherwise the default. An assignment to a policy that is not in
// p never falls back to the default. false means the job is not scheduled.
func ResolvePolicy(p *agentpb.EffectivePolicy, job string) (*agentpb.PolicySpec, bool) {
	id, assigned := p.GetAssignments()[job]
	if !assigned {
		id = p.GetDefaultPolicyId()
	}
	if id == "" {
		return nil, false
	}
	for _, spec := range p.GetPolicies() {
		if spec.GetId() == id {
			return spec, true
		}
	}
	return nil, false
}
