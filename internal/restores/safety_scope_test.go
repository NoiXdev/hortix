package restores

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/runs"
)

// A restore's result keeps a safety archive only below the restoring
// agent's own "<agent>/<job>/pre-restore/"; anything else would let one
// agent attach a manifest to another agent's archive (finding 10).
func TestFinishKeepsOnlyOwnSafetyArchive(t *testing.T) {
	other := uuid.New()
	tests := []struct {
		name string
		key  func(e *storeEnv) string
		keep bool
	}{
		{"own pre-restore archive", func(e *storeEnv) string { return e.safetyKey() }, true},
		{"another agent's archive", func(*storeEnv) string {
			return other.String() + "/shop/pre-restore/shop-20261210T030500Z.tar.zst.age"
		}, false},
		{"another job's archive", func(e *storeEnv) string {
			return e.agent.String() + "/blog/pre-restore/blog-20261210T030500Z.tar.zst.age"
		}, false},
		{"a backup, not a safety archive", func(e *storeEnv) string {
			return e.agent.String() + "/shop/shop-20261210T030500Z.tar.zst.age"
		}, false},
		{"nested below pre-restore", func(e *storeEnv) string {
			return e.agent.String() + "/shop/pre-restore/x/shop-20261210T030500Z.tar.zst.age"
		}, false},
		{"climbing out", func(e *storeEnv) string {
			return e.agent.String() + "/shop/pre-restore/../../" + other.String() + "/shop/pre-restore/shop-20261210T030500Z.tar.zst.age"
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newStoreEnv(t)
			id := e.create(t)
			e.run(t, id)
			res := result(id, true, "")
			res.SafetyArchiveKey, res.SafetyArchiveSha256 = tt.key(e), "digest"
			f, err := e.st.Finish(context.Background(), e.agent, res)
			if err != nil || !f.New {
				t.Fatalf("Finish = %+v, %v", f, err)
			}
			r := e.get(t, id)
			if tt.keep {
				if r.SafetyArchiveKey != tt.key(e) || string(r.SafetyManifestJSON) != `{"safety":true}` {
					t.Errorf("own safety archive dropped: %+v", r)
				}
				return
			}
			if r.SafetyArchiveKey != "" || len(r.SafetyManifestJSON) != 0 {
				t.Errorf("foreign safety archive kept: key %q manifest %q", r.SafetyArchiveKey, r.SafetyManifestJSON)
			}
			var digest string
			if err := e.st.DB.QueryRow(`SELECT safety_archive_sha256 FROM restores WHERE id = ?`, id.String()).Scan(&digest); err != nil || digest != "" {
				t.Errorf("foreign safety digest kept: %q, %v", digest, err)
			}
		})
	}
}

// A row that names another agent's archive (stored before the check) does
// not lend that archive its manifest.
func TestManifestForIgnoresForeignSafetyRows(t *testing.T) {
	e := newListerEnv(t)
	key := e.agent.String() + "/shop/pre-restore/shop-20261210T030500Z.tar.zst.age"
	attacker := uuid.New()
	id := e.createFor(t, attacker, "web")
	if _, err := e.st.DB.Exec(`UPDATE restores SET state = 'finished', safety_archive_key = ?, safety_manifest_json = ?, finished_at = 9e15 WHERE id = ?`,
		key, []byte(`{"forged":true}`), id.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.lister.ManifestFor(context.Background(), runs.JobKey{AgentID: e.agent, Job: "shop"}, key); err != ErrNoManifest {
		t.Fatalf("ManifestFor = %v, want ErrNoManifest: the forged row is not the agent's", err)
	}
}
