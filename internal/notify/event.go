// Package notify turns hub events into notifications. Emit writes one outbox
// row per channel the event is routed to; the Dispatcher sends due rows by
// e-mail or webhook and retries failures on a fixed schedule. Secrets are read
// only at send time and never stored with a row, logged or returned.
package notify

import (
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/config"
)

// Kind is an event kind; the strings are the ones a channel's events list.
type Kind string

// The event kinds. KindTest is only sent by SendTest, never emitted.
const (
	KindRunFailed       Kind = config.EventRunFailed
	KindRunMissed       Kind = config.EventRunMissed
	KindRunRecovered    Kind = config.EventRunRecovered
	KindAgentOffline    Kind = config.EventAgentOffline
	KindAgentOnline     Kind = config.EventAgentOnline
	KindRestoreFinished Kind = config.EventRestoreFinished
	KindRestoreFailed   Kind = config.EventRestoreFailed
	KindTest            Kind = config.EventTest
)

// agentKind reports whether k is about an agent rather than one of its jobs.
func (k Kind) agentKind() bool { return k == KindAgentOffline || k == KindAgentOnline }

// jobKind reports whether k is about a job.
func (k Kind) jobKind() bool {
	switch k {
	case KindRunFailed, KindRunMissed, KindRunRecovered, KindRestoreFinished, KindRestoreFailed:
		return true
	}
	return false
}

// Event is one thing to notify about. Job is empty for agent kinds; RunID,
// Status and Error describe the run of a run kind; ExpectedAt is the slot of
// a missed run and Since the start of an outage. It is stored in the outbox
// as JSON and rendered at send time in the channel's language.
type Event struct {
	Kind       Kind       `json:"kind"`
	At         time.Time  `json:"at"`
	AgentID    uuid.UUID  `json:"agent_id"`
	AgentName  string     `json:"agent_name"`
	Job        string     `json:"job,omitempty"`
	RunID      string     `json:"run_id,omitempty"`
	Status     string     `json:"status,omitempty"`
	Error      string     `json:"error,omitempty"`
	ExpectedAt *time.Time `json:"expected_at,omitempty"`
	Since      *time.Time `json:"since,omitempty"`
}
