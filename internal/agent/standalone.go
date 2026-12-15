package agent

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/policyrev"
)

// StandalonePolicy builds the effective policy of an agent that runs without
// a hub, straight from the config file: every target (with its secrets),
// every policy, the default policy, encryption.recipients, agent.timezone and
// every credential with the jobs it serves. There are no assignments, so every job uses the default
// policy. Repeated fields are sorted by id like the hub's, and the revision is
// the hub's (policyrev). f must have passed config validation.
//
// The result holds secrets in plain text and must never be logged.
func StandalonePolicy(f config.File) (*agentpb.EffectivePolicy, error) {
	if len(f.Encryption.Recipients) == 0 {
		return nil, errors.New("standalone mode needs encryption.recipients")
	}
	ep := &agentpb.EffectivePolicy{
		Recipients: slices.Clone(f.Encryption.Recipients),
		Timezone:   f.Agent.Timezone,
	}
	for _, t := range f.Targets {
		ep.Targets = append(ep.Targets, standaloneTarget(t))
	}
	for _, p := range f.Policies {
		r := p.Retention
		ep.Policies = append(ep.Policies, &agentpb.PolicySpec{
			Id: p.ID, Name: config.EffectiveName(p.Name, p.ID), Schedule: p.Schedule, TargetIds: slices.Clone(p.Targets),
			KeepLast: count32(r.KeepLast), KeepDaily: count32(r.KeepDaily),
			KeepWeekly: count32(r.KeepWeekly), KeepMonthly: count32(r.KeepMonthly),
		})
		if p.Default {
			ep.DefaultPolicyId = p.ID
		}
	}
	for _, c := range f.Credentials {
		jobs := slices.Clone(c.Jobs)
		slices.Sort(jobs)
		ep.Credentials = append(ep.Credentials, &agentpb.CredentialSpec{Id: c.ID, User: c.User, Password: c.Password, Jobs: jobs})
	}
	slices.SortFunc(ep.Targets, func(a, b *agentpb.TargetSpec) int { return cmp.Compare(a.GetId(), b.GetId()) })
	slices.SortFunc(ep.Policies, func(a, b *agentpb.PolicySpec) int { return cmp.Compare(a.GetId(), b.GetId()) })
	slices.SortFunc(ep.Credentials, func(a, b *agentpb.CredentialSpec) int { return cmp.Compare(a.GetId(), b.GetId()) })

	rev, err := policyrev.Revision(ep)
	if err != nil {
		return nil, fmt.Errorf("compute policy revision: %w", err)
	}
	ep.Revision = rev
	return ep, nil
}

// standaloneTarget carries the block that matches the target's type; the
// agent refuses a spec without one when it builds the target.
func standaloneTarget(t config.Target) *agentpb.TargetSpec {
	spec := &agentpb.TargetSpec{Id: t.ID, Name: config.EffectiveName(t.Name, t.ID), Type: t.Type}
	switch {
	case t.Type == config.TypeS3 && t.S3 != nil:
		s := t.S3
		spec.S3 = &agentpb.S3Spec{
			Endpoint: s.Endpoint, Region: s.Region, Bucket: s.Bucket, Prefix: s.Prefix,
			AccessKey: s.AccessKey, SecretKey: s.SecretKey, PathStyle: s.PathStyle, Insecure: s.Insecure,
		}
	case t.Type == config.TypeSFTP && t.SFTP != nil:
		s := t.SFTP
		spec.Sftp = &agentpb.SFTPSpec{
			Host: s.Host, Port: count32(s.Port), User: s.User, Path: s.Path, PrivateKey: s.PrivateKey, HostKey: s.HostKey,
		}
	}
	return spec
}

// count32 converts a validated, non-negative retention count or port,
// saturating at the proto field's range.
func count32(n int) int32 {
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(n) //nolint:gosec // bounded above; config validation rejects negatives
}

// LogResult writes r to w as one single-line protojson object followed by a
// newline. Standalone agents report their runs this way instead of through
// the outbox. A RunResult carries no secrets.
func LogResult(w io.Writer, r *agentpb.RunResult) error {
	raw, err := protojson.Marshal(r)
	if err != nil {
		return fmt.Errorf("marshal run result: %w", err)
	}
	if _, err := w.Write(append(raw, '\n')); err != nil {
		return fmt.Errorf("write run result: %w", err)
	}
	return nil
}
