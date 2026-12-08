// Package policyrev computes the revision of an effective policy. The hub and
// a standalone agent use it, so the same content always has the same revision.
package policyrev

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
)

// Revision returns the hex SHA-256 of the deterministic marshal of p with its
// Revision field empty. p is not modified.
func Revision(p *agentpb.EffectivePolicy) (string, error) {
	c, _ := proto.Clone(p).(*agentpb.EffectivePolicy)
	if c == nil {
		c = &agentpb.EffectivePolicy{}
	}
	c.Revision = ""
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(c)
	if err != nil {
		return "", fmt.Errorf("marshal effective policy: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
