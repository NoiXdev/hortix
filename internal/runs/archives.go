package runs

import (
	"context"
	"fmt"

	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
)

// ArchiveRuns maps the archive names of the job's runs whose stored result
// carries the archive's manifest to the run ids: runs with status ok or
// partial (only they uploaded an archive) and a non-empty manifest_json.
// Should two runs name the same archive, the newer one wins.
func (s *Service) ArchiveRuns(ctx context.Context, key JobKey) (map[string]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, archive_name, result_pb FROM runs
		WHERE agent_id = ? AND job = ? AND status IN ('ok', 'partial') AND archive_name <> '' AND result_pb IS NOT NULL
		ORDER BY started_at DESC, id`, key.AgentID.String(), key.Job)
	if err != nil {
		return nil, fmt.Errorf("list archive runs of %s/%s: %w", key.AgentID, key.Job, err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var id, name string
		var raw []byte
		if err := rows.Scan(&id, &name, &raw); err != nil {
			return nil, fmt.Errorf("scan archive run of %s/%s: %w", key.AgentID, key.Job, err)
		}
		if _, seen := out[name]; seen {
			continue
		}
		res := &agentpb.RunResult{}
		if err := proto.Unmarshal(raw, res); err != nil {
			return nil, fmt.Errorf("decode run result %s: %w", id, err)
		}
		if len(res.GetManifestJson()) > 0 {
			out[name] = id
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list archive runs of %s/%s: %w", key.AgentID, key.Job, err)
	}
	return out, nil
}

// ArchiveManifest returns the manifest of archive name of the job from the
// newest ok or partial run that names it and carries one; nil when no run
// does.
func (s *Service) ArchiveManifest(ctx context.Context, key JobKey, name string) ([]byte, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, result_pb FROM runs
		WHERE agent_id = ? AND job = ? AND archive_name = ? AND status IN ('ok', 'partial') AND result_pb IS NOT NULL
		ORDER BY started_at DESC, id`, key.AgentID.String(), key.Job, name)
	if err != nil {
		return nil, fmt.Errorf("find the run of %s: %w", name, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, fmt.Errorf("scan the run of %s: %w", name, err)
		}
		res := &agentpb.RunResult{}
		if err := proto.Unmarshal(raw, res); err != nil {
			return nil, fmt.Errorf("decode run result %s: %w", id, err)
		}
		if m := res.GetManifestJson(); len(m) > 0 {
			return m, nil
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find the run of %s: %w", name, err)
	}
	return nil, nil
}
