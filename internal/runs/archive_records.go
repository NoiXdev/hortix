package runs

import (
	"context"
	"fmt"
	"sort"

	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
)

// ArchiveRecord is what a job's own run reported about an archive it
// uploaded. Only the producing agent reports runs for its jobs, so a record
// ties an archive to that agent; an object on a target without one was not
// reported by it.
type ArchiveRecord struct {
	RunID string
	// SHA256 is the hex digest of the encrypted archive; "" for a run
	// reported before agents sent digests.
	SHA256 string
	// Targets are the ids of the targets the upload reached, sorted.
	Targets []string
}

// ArchiveRecords maps the archive names of the job's ok and partial runs to
// their records; should two runs name the same archive, the newer wins.
func (s *Service) ArchiveRecords(ctx context.Context, key JobKey) (map[string]ArchiveRecord, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, archive_name, result_pb FROM runs
		WHERE agent_id = ? AND job = ? AND status IN ('ok', 'partial') AND archive_name <> '' AND result_pb IS NOT NULL
		ORDER BY started_at DESC, id`, key.AgentID.String(), key.Job)
	if err != nil {
		return nil, fmt.Errorf("list archive records of %s/%s: %w", key.AgentID, key.Job, err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]ArchiveRecord{}
	for rows.Next() {
		var id, name string
		var raw []byte
		if err := rows.Scan(&id, &name, &raw); err != nil {
			return nil, fmt.Errorf("scan archive record of %s/%s: %w", key.AgentID, key.Job, err)
		}
		if _, seen := out[name]; seen {
			continue
		}
		res := &agentpb.RunResult{}
		if err := proto.Unmarshal(raw, res); err != nil {
			return nil, fmt.Errorf("decode run result %s: %w", id, err)
		}
		rec := ArchiveRecord{RunID: id, SHA256: res.GetArchiveSha256()}
		for _, t := range res.GetTargets() {
			if t.GetUploaded() {
				rec.Targets = append(rec.Targets, t.GetTargetId())
			}
		}
		sort.Strings(rec.Targets)
		out[name] = rec
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list archive records of %s/%s: %w", key.AgentID, key.Job, err)
	}
	return out, nil
}
