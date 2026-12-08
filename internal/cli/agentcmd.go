package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/noixdev/hortix/internal/agent"
	"github.com/noixdev/hortix/internal/buildinfo"
	"github.com/noixdev/hortix/internal/config"
)

// defaultHubPort is the gRPC port an agent dials when agent.hub_url names
// none.
const defaultHubPort = "8443"

// agentCommand is `hortix agent`. With agent.hub_url it connects to the hub
// (enrolling first with agent.enroll_token if needed); without it, it runs
// standalone on the policies of the config file. SIGHUP never stops it: a
// standalone agent reloads its policy from the file, a connected one logs
// and ignores it.
func agentCommand(d Deps) Command {
	return Command{
		Summary: "run the agent (with a hub, or standalone without agent.hub_url)",
		Run: func(ctx context.Context, args []string, out, errOut io.Writer) error {
			if len(args) != 0 {
				return usagef("usage: hortix agent")
			}
			f, err := loadProcessConfig(d)
			if err != nil {
				return err
			}
			log := newLogger(errOut)
			sighup, stop := notifyReload()
			defer stop()
			if f.Agent.HubURL == "" {
				return runStandalone(ctx, d, f, out, log, sighup)
			}
			hubAddr, err := hubAddress(f.Agent.HubURL)
			if err != nil {
				return err
			}
			id, err := agentIdentity(ctx, d, f, hubAddr)
			if err != nil {
				return err
			}
			return runConnected(ctx, d, f, connection{id: id, hubAddr: hubAddr, dataDir: f.Agent.DataDir}, log, sighup)
		},
	}
}

// agentIdentity loads the agent's identity or, when it is not enrolled yet,
// enrolls with agent.enroll_token. A damaged identity is an error: the agent
// never re-enrolls over it.
func agentIdentity(ctx context.Context, d Deps, f config.File, hubAddr string) (*agent.Identity, error) {
	id, err := agent.LoadIdentity(f.Agent.DataDir)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("load agent identity: %w", err)
	}
	if f.Agent.EnrollToken == "" {
		return nil, errors.New("agent is not enrolled: set HORTIX_ENROLL_TOKEN (agent.enroll_token)")
	}
	name, err := agentName(d, f, "")
	if err != nil {
		return nil, err
	}
	id, err = agent.Enroll(ctx, hubAddr, f.Agent.EnrollToken, name, buildinfo.Version, f.Agent.DataDir)
	if err != nil {
		return nil, fmt.Errorf("enroll with hub %s: %w", hubAddr, err)
	}
	return id, nil
}

// agentName is agent.name, else fallback, else the hostname.
func agentName(d Deps, f config.File, fallback string) (string, error) {
	switch {
	case f.Agent.Name != "":
		return f.Agent.Name, nil
	case fallback != "":
		return fallback, nil
	}
	host, err := d.Hostname()
	if err != nil {
		return "", fmt.Errorf("determine agent name (set agent.name): %w", err)
	}
	return host, nil
}

// hubAddress normalizes agent.hub_url to host:port. It accepts host:port,
// a bare host (port 8443) and https:// or grpcs:// URLs without a path.
func hubAddress(raw string) (string, error) {
	bad := func(why string) (string, error) {
		return "", fmt.Errorf("invalid agent.hub_url (HORTIX_HUB_URL) %q: %s", raw, why)
	}
	s := strings.TrimSpace(raw)
	var host, port string
	if scheme, rest, ok := strings.Cut(s, "://"); ok {
		if scheme != "https" && scheme != "grpcs" {
			return bad("the scheme must be https or grpcs")
		}
		u, err := url.Parse(scheme + "://" + rest)
		if err != nil {
			return bad("not a URL")
		}
		if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
			return bad("only scheme, host and port are allowed")
		}
		host, port = u.Hostname(), u.Port()
		if port == "" && strings.HasSuffix(u.Host, ":") {
			return bad("empty port")
		}
	} else if h, p, err := net.SplitHostPort(s); err == nil {
		host, port = h, p
		if port == "" {
			return bad("empty port")
		}
	} else {
		if strings.Contains(s, ":") {
			return bad("write an IPv6 address as [addr]:port")
		}
		host = s
	}
	if host == "" || strings.ContainsAny(host, " /\\@") {
		return bad("missing or invalid host")
	}
	if port == "" {
		port = defaultHubPort
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return bad("the port must be 1-65535")
	}
	return net.JoinHostPort(host, port), nil
}
