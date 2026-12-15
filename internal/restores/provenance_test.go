package restores

import (
	"context"
	"testing"

	"github.com/noixdev/hortix/internal/agentpb"
)

// Provenance tells whether the hub has a record of an archive from its own
// agent, and the digest that agent reported for it.
func TestListerProvenance(t *testing.T) {
	e := newListerEnv(t)
	backup := e.seed("t-a", "shop/"+archiveName("shop", 2), 20)
	e.storeRunOn(t, archiveName("shop", 2), agentpb.Status_STATUS_OK, `{"job":"shop"}`, "t-a")
	planted := e.seed("t-a", "shop/"+archiveName("shop", 4), 20)
	pre := e.seed("t-b", "shop/pre-restore/"+archiveName("shop", 3), 30)
	id := e.create(t)
	e.run(t, id)
	res := result(id, true, "")
	res.SafetyArchiveKey, res.SafetyArchiveSha256 = pre, "safety-digest"
	if _, err := e.st.Finish(context.Background(), e.agent, res); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, key, target string
		want              Provenance
	}{
		{"recorded backup", backup, "t-a", Provenance{Recorded: true, SHA256: "digest-" + archiveName("shop", 2)}},
		{"recorded name on a target the upload did not reach", backup, "t-b", Provenance{}},
		{"planted object", planted, "t-a", Provenance{}},
		{"recorded safety archive", pre, "t-b", Provenance{Recorded: true, SHA256: "safety-digest"}},
		{"another job's key", e.agent.String() + "/blog/" + archiveName("blog", 1), "t-a", Provenance{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := e.lister.Provenance(context.Background(), e.key, tt.key, tt.target)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("provenance = %+v, want %+v", got, tt.want)
			}
		})
	}
}
