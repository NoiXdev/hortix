package cli

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync/atomic"

	"github.com/noixdev/hortix/internal/agent"
	"github.com/noixdev/hortix/internal/agentpb"
)

// onSignal calls handle for every signal until ctx ends. A nil channel
// delivers nothing.
func onSignal(ctx context.Context, signals <-chan os.Signal, handle func()) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-signals:
			handle()
		}
	}
}

// reloadStandalone is a standalone agent's SIGHUP: it loads the config file
// again and makes its policy current. On any error the current policy stays.
// Only the policy is reloaded; agent settings such as the data dir need a
// restart. The policy holds secrets, so only its ids are logged.
func reloadStandalone(ctx context.Context, d Deps, current *atomic.Pointer[agentpb.EffectivePolicy], log *slog.Logger) {
	p, err := standalonePolicyFromFile(d)
	if err != nil {
		log.ErrorContext(ctx, "reload config failed, keeping the current policy", "error", err)
		return
	}
	current.Store(p)
	log.InfoContext(ctx, "config reloaded: standalone policy replaced",
		"default_policy", p.GetDefaultPolicyId(), "policies", len(p.GetPolicies()))
}

func standalonePolicyFromFile(d Deps) (*agentpb.EffectivePolicy, error) {
	f, err := loadProcessConfig(d)
	if err != nil {
		return nil, err
	}
	if len(f.Policies) == 0 {
		return nil, errors.New("the config file has no policy")
	}
	return agent.StandalonePolicy(f)
}
