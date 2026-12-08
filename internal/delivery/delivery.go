// Package delivery holds the sentinel errors of a hub-to-agent push. It
// imports nothing from hortix so both hubrpc (which returns them) and hub
// (which classifies them) can depend on it without an import cycle.
package delivery

import "errors"

// ErrAgentOffline means the agent has no live stream.
var ErrAgentOffline = errors.New("agent offline")

// ErrPushTimeout means a push timed out: delivery is unknown.
var ErrPushTimeout = errors.New("push timed out, delivery unknown")
