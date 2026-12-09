package runs

import (
	"context"
	"fmt"

	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
)

// uploadScanRuns bounds how many of a job's newest ok or partial runs
// LatestUploadSizes reads. The overview polls it, so the cost must not grow
// with the run history: a job that does not upload to every target would
// otherwise have all its runs read and decoded on every call.
const uploadScanRuns = 50

// LatestUploadSizes returns, for each of targetIDs, the sum over jobs of the
// size_bytes of each job's newest run whose outcome for that target has
// uploaded=true: the size of the latest backups the target holds for those
// jobs. Every target id has an entry, 0 when no job uploaded to it.
//
// Only runs with status ok or partial can have uploaded (the agent marks a
// run failed when no upload succeeded). A job's runs are read newest first
// through the runs_agent_job_started index, until every target has its
// upload, and at most uploadScanRuns of them: a target the job last uploaded
// to before that window (one its policy no longer sends to, or that failed
// that many runs in a row) counts 0 for the job.
func (s *Service) LatestUploadSizes(ctx context.Context, jobs []JobKey, targetIDs []string) (map[string]int64, error) {
	out := make(map[string]int64, len(targetIDs))
	for _, id := range targetIDs {
		out[id] = 0
	}
	if len(targetIDs) == 0 {
		return out, nil
	}
	for _, j := range jobs {
		if err := s.addLatestUploads(ctx, j, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// addLatestUploads adds to sums, for every target id it holds, the size of
// job's newest run that uploaded to the target.
func (s *Service) addLatestUploads(ctx context.Context, job JobKey, sums map[string]int64) error {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, size_bytes, result_pb FROM runs
		WHERE agent_id = ? AND job = ? AND status IN ('ok', 'partial') AND result_pb IS NOT NULL
		ORDER BY started_at DESC, id LIMIT ?`, job.AgentID.String(), job.Job, uploadScanRuns)
	if err != nil {
		return fmt.Errorf("list uploads of %s/%s: %w", job.AgentID, job.Job, err)
	}
	defer func() { _ = rows.Close() }()
	found := map[string]bool{}
	for len(found) < len(sums) && rows.Next() {
		var (
			id   string
			size int64
			raw  []byte
		)
		if err := rows.Scan(&id, &size, &raw); err != nil {
			return fmt.Errorf("scan upload of %s/%s: %w", job.AgentID, job.Job, err)
		}
		res := &agentpb.RunResult{}
		if err := proto.Unmarshal(raw, res); err != nil {
			return fmt.Errorf("decode run result %s: %w", id, err)
		}
		for _, t := range res.GetTargets() {
			tid := t.GetTargetId()
			if _, wanted := sums[tid]; wanted && t.GetUploaded() && !found[tid] {
				found[tid] = true
				sums[tid] += size
			}
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("list uploads of %s/%s: %w", job.AgentID, job.Job, err)
	}
	return nil
}
