package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/restores"
)

// archiveView is one archive on a storage target.
type archiveView struct {
	Key         string    `json:"key" doc:"The object key, relative to the target's prefix"`
	TargetID    string    `json:"target_id"`
	TargetName  string    `json:"target_name"`
	Name        string    `json:"name"`
	Kind        string    `json:"kind" enum:"backup,pre-restore" doc:"pre-restore is the safety backup a restore made before it wrote"`
	CreatedAt   time.Time `json:"created_at"`
	SizeBytes   int64     `json:"size_bytes"`
	RunID       *string   `json:"run_id" nullable:"true" doc:"The run that made the archive; null when the run history does not know it"`
	HasManifest bool      `json:"has_manifest" doc:"The hub knows the archive's contents; without them the target host reads them, which needs the key"`
	Verified    bool      `json:"verified" doc:"The job's own host reported this archive to the hub; an unverified one may have been put on the target by someone else, and a restore of it needs allow_unverified"`
}

// targetErrorView is a storage target whose archives could not be listed.
type targetErrorView struct {
	TargetID   string `json:"target_id"`
	TargetName string `json:"target_name"`
	Error      string `json:"error"`
}

func newArchiveView(a restores.Archive) archiveView {
	v := archiveView{
		Key: a.Key, TargetID: a.TargetID, TargetName: a.TargetName, Name: a.Name, Kind: a.Kind,
		CreatedAt: a.CreatedAt, SizeBytes: a.SizeBytes, HasManifest: a.HasManifest, Verified: a.Verified,
	}
	if a.RunID != "" {
		v.RunID = &a.RunID
	}
	return v
}

// selectionView is what a restore restores.
type selectionView struct {
	All            bool     `json:"all"`
	Paths          []string `json:"paths"`
	IncludeGlobals bool     `json:"include_globals"`
}

// planView is the target agent's plan of a restore.
type planView struct {
	_        struct{} `nullable:"true"`
	Lines    []string `json:"lines" doc:"What the restore restores, one line each"`
	Stop     []string `json:"stop" doc:"The containers it stops"`
	Unmapped []string `json:"unmapped" doc:"Archive entries the target host has no place for; they are skipped"`
}

// restoreStepView is one progress stage the agent reported.
type restoreStepView struct {
	Stage  string    `json:"stage" enum:"download,verify,safety_backup,stop,restore_entry,start"`
	Detail string    `json:"detail" doc:"The entry path for restore_entry"`
	At     time.Time `json:"at"`
}

// RestoreSummary is one restore as lists show it. It is exported only
// because restoreView embeds it: huma's $schema wrapper copies exported
// fields, so an unexported embedded struct would drop from the response.
type RestoreSummary struct {
	ID               string            `json:"id" format:"uuid"`
	State            string            `json:"state" enum:"planning,planned,plan_failed,running,finished,failed,interrupted"`
	SourceAgentID    string            `json:"source_agent_id" format:"uuid"`
	Job              string            `json:"job"`
	ArchiveKey       string            `json:"archive_key"`
	TargetID         string            `json:"target_id"`
	TargetAgentID    string            `json:"target_agent_id" format:"uuid"`
	Selection        selectionView     `json:"selection"`
	Plan             *planView         `json:"plan" doc:"Null until the target host planned the restore"`
	Steps            []restoreStepView `json:"steps"`
	Error            string            `json:"error"`
	SafetyArchiveKey string            `json:"safety_archive_key" doc:"The safety backup taken before the restore wrote, empty for none"`
	LeftStopped      bool              `json:"left_stopped" doc:"The restore failed and left containers stopped"`
	CreatedBy        string            `json:"created_by"`
	CreatedAt        time.Time         `json:"created_at"`
	StartedAt        *time.Time        `json:"started_at" nullable:"true"`
	FinishedAt       *time.Time        `json:"finished_at" nullable:"true"`
	HubKeyKept       bool              `json:"hub_key_kept" doc:"The hub keeps its private key, so starting needs no uploaded key"`
}

// restoreView is one restore with the archive's entries.
type restoreView struct {
	RestoreSummary
	Entries []entryView `json:"entries" doc:"The archive's entries from its manifest; empty while the hub does not know it"`
}

// entryView is one entry of an archive.
type entryView struct {
	Kind    string `json:"kind" enum:"db,db-globals,volume,path"`
	Service string `json:"service"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
}

func newRestoreSummary(r restores.Restore, hubKeyKept bool) RestoreSummary {
	v := RestoreSummary{
		ID: r.ID.String(), State: string(r.State), SourceAgentID: r.SourceAgentID.String(), Job: r.Job,
		ArchiveKey: r.ArchiveKey, TargetID: r.TargetID, TargetAgentID: r.TargetAgentID.String(),
		Selection: selectionView{All: r.Selection.All, Paths: nonNil(r.Selection.Paths), IncludeGlobals: r.Selection.IncludeGlobals},
		Steps:     make([]restoreStepView, 0, len(r.Steps)),
		Error:     r.Error, SafetyArchiveKey: r.SafetyArchiveKey, LeftStopped: r.LeftStopped,
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
		HubKeyKept: hubKeyKept,
	}
	if r.Plan != nil {
		v.Plan = &planView{Lines: nonNil(r.Plan.Lines), Stop: nonNil(r.Plan.Stop), Unmapped: nonNil(r.Plan.Unmapped)}
	}
	for _, st := range r.Steps {
		v.Steps = append(v.Steps, restoreStepView{Stage: st.Stage, Detail: st.Detail, At: st.At})
	}
	return v
}

// restoreView builds the view of r with the entries of its manifest. A
// manifest that does not decode is logged and shows no entries.
func (s *server) restoreView(ctx context.Context, r restores.Restore) restoreView {
	v := restoreView{RestoreSummary: newRestoreSummary(r, s.d.Restores.HubKeyKept(ctx)), Entries: []entryView{}}
	if len(r.ManifestJSON) == 0 {
		return v
	}
	var m archive.Manifest
	if err := json.Unmarshal(r.ManifestJSON, &m); err != nil {
		s.log.WarnContext(ctx, "decode restore manifest", "restore_id", r.ID.String(), "err", err)
		return v
	}
	for _, e := range m.Entries {
		v.Entries = append(v.Entries, entryView{Kind: string(e.Kind), Service: e.Service, Name: e.Name, Path: e.Path, Size: e.Size})
	}
	return v
}
