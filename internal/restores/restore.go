// Package restores holds the hub's restore records and lists the archives
// a restore can start from, read straight from the storage targets. The
// hub never decrypts an archive: the agent that restores does.
package restores

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// State is the stored state of a restore.
type State string

// Restore states. A restore goes planning → planned → running → finished
// or failed; planning may end in plan_failed (also when the agent lost the
// connection meanwhile, or was revoked), and a running restore the agent
// lost (it restarted, or was revoked) ends interrupted. An interrupted
// restore whose result the agent reports after all still ends finished or
// failed: the agent's result is the truth. A restore still planning after
// planningExpiry reads as plan_failed.
const (
	StatePlanning    State = "planning"
	StatePlanned     State = "planned"
	StatePlanFailed  State = "plan_failed"
	StateRunning     State = "running"
	StateFinished    State = "finished"
	StateFailed      State = "failed"
	StateInterrupted State = "interrupted"
)

// Final reports whether no further transition leaves s.
func (s State) Final() bool {
	switch s {
	case StatePlanFailed, StateFinished, StateFailed, StateInterrupted:
		return true
	}
	return false
}

const (
	// planningExpiry is how long a restore may stay planning; after it the
	// restore reads as plan_failed with errNoAnswer.
	planningExpiry = 15 * time.Minute
	errNoAnswer    = "the host did not answer"
	// errInterrupted is the error of a restore its agent no longer had in
	// flight after it reconnected.
	errInterrupted = "the host restarted during the restore; containers may be stopped, check the host"
	// errPlanDisconnected is the error of a restore that was planning when
	// its agent lost the connection.
	errPlanDisconnected = "the host disconnected while preparing the restore; nothing was changed"
)

var (
	// ErrNotFound means there is no restore with the id, or it belongs to
	// another agent.
	ErrNotFound = errors.New("restore not found")
	// ErrState means the restore is not in the state the change needs.
	ErrState = errors.New("restore is not in the required state")
	// ErrNoManifest means neither the run history nor a restore knows the
	// archive's manifest.
	ErrNoManifest = errors.New("the archive's manifest is not known")
)

// Selection is what of the archive a restore restores: everything (All), or
// the entry paths in Paths. IncludeGlobals adds the database globals.
type Selection struct {
	All            bool     `json:"all"`
	Paths          []string `json:"paths"`
	IncludeGlobals bool     `json:"include_globals"`
}

// Plan is the agent's plan of a restore: the lines it will restore, the
// containers it stops, and the archive entries the target host has no
// place for.
type Plan struct {
	Lines    []string `json:"lines"`
	Stop     []string `json:"stop"`
	Unmapped []string `json:"unmapped"`
}

// Step is one progress stage the agent reported.
type Step struct {
	Stage, Detail string
	At            time.Time
}

// Restore is one stored restore. The archive is ArchiveKey (relative to the
// target's prefix) on target TargetID, from job Job of SourceAgentID;
// TargetAgentID restores it. Plan is nil until planned. StartedAt and
// FinishedAt are nil until the restore starts and ends. The age identity
// is never part of it.
type Restore struct {
	ID                 uuid.UUID
	SourceAgentID      uuid.UUID
	Job                string
	TargetID           string
	ArchiveKey         string
	TargetAgentID      uuid.UUID
	Selection          Selection
	State              State
	Plan               *Plan
	ManifestJSON       []byte
	Steps              []Step
	Error              string
	SafetyArchiveKey   string
	SafetyManifestJSON []byte
	LeftStopped        bool
	CreatedBy          string
	CreatedAt          time.Time
	UpdatedAt          time.Time
	StartedAt          *time.Time
	FinishedAt         *time.Time
}

// Finished is what Finish did. New is true only when the call moved the
// restore from running (or interrupted, then FromInterrupted is true too)
// to finished or failed; Restore is the stored row.
type Finished struct {
	New             bool
	FromInterrupted bool
	Restore         Restore
}

// ListFilter selects restores for List. Zero fields do not filter; AgentID
// is the target agent. Limit defaults to 20 and is capped at 100.
type ListFilter struct {
	AgentID *uuid.UUID
	Job     string
	Limit   int
}
