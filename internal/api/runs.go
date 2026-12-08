package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/runs"
)

// runView is one run.
type runView struct {
	ID          string      `json:"id" format:"uuid"`
	AgentID     string      `json:"agent_id" format:"uuid"`
	Job         string      `json:"job"`
	Trigger     string      `json:"trigger" enum:"schedule,manual"`
	Status      string      `json:"status" enum:"running,ok,partial,failed,skipped_busy"`
	StartedAt   time.Time   `json:"started_at"`
	FinishedAt  *time.Time  `json:"finished_at" nullable:"true"`
	ArchiveName string      `json:"archive_name"`
	SizeBytes   int64       `json:"size_bytes"`
	ReceivedAt  time.Time   `json:"received_at"`
	Result      *resultView `json:"result,omitempty" doc:"The full result; only in the response for one run, and absent while it is running"`
}

type resultView struct {
	Steps    []stepView      `json:"steps"`
	Targets  []targetOutcome `json:"targets"`
	Warnings []string        `json:"warnings"`
	Problems []problemView   `json:"problems"`
	Manifest json.RawMessage `json:"manifest,omitempty" doc:"The archive manifest, when an archive was written"`
	Error    string          `json:"error"`
}

type stepView struct {
	Name       string `json:"name"`
	OK         bool   `json:"ok"`
	Message    string `json:"message"`
	DurationMS int64  `json:"duration_ms"`
}

type targetOutcome struct {
	TargetID     string `json:"target_id"`
	Uploaded     bool   `json:"uploaded"`
	DeletedCount int32  `json:"deleted_count"`
	Error        string `json:"error"`
}

type listRunsInput struct {
	Agent  string `query:"agent" doc:"Only runs of this agent id"`
	Job    string `query:"job" doc:"Only runs of this job"`
	Limit  int    `query:"limit" minimum:"1" maximum:"500" default:"50"`
	Cursor string `query:"cursor" doc:"The next_cursor of the previous page"`
}

type listRunsOutput struct {
	Body struct {
		Runs       []runView `json:"runs"`
		NextCursor string    `json:"next_cursor" doc:"Pass as cursor for the next page; empty on the last page"`
	}
}

type runIDInput struct {
	ID string `path:"id"`
}

type runOutput struct {
	Body runView
}

func (s *server) runRoutes() {
	route(s, viewer, huma.Operation{
		OperationID: "list-runs", Method: http.MethodGet, Path: "/runs",
		Summary: "Runs, newest first",
	}, s.listRuns)
	route(s, viewer, huma.Operation{
		OperationID: "get-run", Method: http.MethodGet, Path: "/runs/{id}",
		Summary: "One run with its full result",
	}, s.getRun)
}

func (s *server) listRuns(ctx context.Context, in *listRunsInput) (*listRunsOutput, error) {
	f := runs.Filter{Job: in.Job, Limit: in.Limit}
	if in.Agent != "" {
		id, err := uuid.Parse(in.Agent)
		if err != nil {
			return nil, huma.Error422UnprocessableEntity("agent must be an agent id")
		}
		f.AgentID = &id
	}
	if in.Cursor != "" {
		before, beforeID, err := decodeCursor(in.Cursor)
		if err != nil {
			return nil, huma.Error422UnprocessableEntity("malformed cursor")
		}
		f.Before, f.BeforeID = before, beforeID
	}
	page, err := s.d.Runs.List(ctx, f)
	if err != nil {
		return nil, err
	}
	out := &listRunsOutput{}
	out.Body.Runs = make([]runView, 0, len(page))
	for _, r := range page {
		out.Body.Runs = append(out.Body.Runs, newRunView(r))
	}
	if len(page) == in.Limit {
		// A full page: there is a next one only if a row follows.
		last := page[len(page)-1]
		f.Before, f.BeforeID, f.Limit = last.StartedAt, last.ID, 1
		more, err := s.d.Runs.List(ctx, f)
		if err != nil {
			return nil, err
		}
		if len(more) > 0 {
			out.Body.NextCursor = encodeCursor(last)
		}
	}
	return out, nil
}

func (s *server) getRun(ctx context.Context, in *runIDInput) (*runOutput, error) {
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, huma.Error404NotFound("run not found")
	}
	r, res, err := s.d.Runs.Get(ctx, id)
	if errors.Is(err, runs.ErrNotFound) {
		return nil, huma.Error404NotFound("run not found")
	}
	if err != nil {
		return nil, err
	}
	out := &runOutput{Body: newRunView(r)}
	if res != nil {
		out.Body.Result = s.newResultView(ctx, res)
	}
	return out, nil
}

func newRunView(r runs.Run) runView {
	return runView{
		ID: r.ID.String(), AgentID: r.AgentID.String(), Job: r.Job, Trigger: string(r.Trigger), Status: string(r.Status),
		StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, ArchiveName: r.ArchiveName, SizeBytes: r.SizeBytes, ReceivedAt: r.ReceivedAt,
	}
}

func (s *server) newResultView(ctx context.Context, res *agentpb.RunResult) *resultView {
	v := &resultView{
		Steps: []stepView{}, Targets: []targetOutcome{}, Warnings: nonNil(res.GetWarnings()),
		Problems: problemViews(res.GetProblems()), Error: res.GetError(),
	}
	for _, st := range res.GetSteps() {
		v.Steps = append(v.Steps, stepView{Name: st.GetName(), OK: st.GetOk(), Message: st.GetMessage(), DurationMS: st.GetDurationMs()})
	}
	for _, t := range res.GetTargets() {
		v.Targets = append(v.Targets, targetOutcome{TargetID: t.GetTargetId(), Uploaded: t.GetUploaded(), DeletedCount: t.GetDeletedCount(), Error: t.GetError()})
	}
	if m := res.GetManifestJson(); len(m) > 0 {
		if json.Valid(m) {
			v.Manifest = m
		} else {
			s.log.WarnContext(ctx, "run manifest is not JSON; omitted", "run", res.GetRunId())
		}
	}
	return v
}

// encodeCursor returns the cursor after r: base64url of
// "<started_at unix ms>:<run id>".
func encodeCursor(r runs.Run) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(r.StartedAt.UnixMilli(), 10) + ":" + r.ID.String()))
}

func decodeCursor(c string) (time.Time, uuid.UUID, error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	ms, id, ok := strings.Cut(string(raw), ":")
	if !ok {
		return time.Time{}, uuid.Nil, errors.New("no separator")
	}
	n, err := strconv.ParseInt(ms, 10, 64)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	runID, err := uuid.Parse(id)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	return time.UnixMilli(n).UTC(), runID, nil
}
