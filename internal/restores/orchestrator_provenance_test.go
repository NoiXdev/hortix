package restores

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// A restore reads only an archive the job's own agent reported, unless an
// admin explicitly allows an unverified one; the agent gets the reported
// digest and the source agent to check the archive against.
func TestPlanRefusesUnrecordedArchive(t *testing.T) {
	e := newOrchEnv(t)
	e.hubKey = newIdentity(t)

	_, err := e.o.Plan(context.Background(), e.request(e.planted, ""))
	var inv *InvalidError
	if !errors.As(err, &inv) || inv.Field != "archive_key" {
		t.Fatalf("plan of a planted archive: err = %v, want InvalidError(archive_key)", err)
	}
	if n := len(e.push.sent()); n != 0 {
		t.Fatalf("pushed %d messages for a refused plan", n)
	}

	req := e.request(e.planted, "")
	req.AllowUnverified = true
	if _, err := e.o.Plan(context.Background(), req); err != nil {
		t.Fatalf("plan with AllowUnverified: %v", err)
	}
	if !strings.Contains(e.logs.String(), "restore of an unverified archive allowed") {
		t.Errorf("no warning logged for the unverified archive:\n%s", e.logs)
	}
	src := e.lastPlan(t).GetSource()
	if src.GetArchiveSha256() != "" || src.GetSourceAgentId() != e.agent.String() {
		t.Errorf("unverified source = %v, want no digest and the source agent", src)
	}
}

func TestPlanAndStartCarryProvenance(t *testing.T) {
	e := newOrchEnv(t)
	e.started(t)
	want := "digest-" + archiveName("shop", 2)
	src := e.lastPlan(t).GetSource()
	if src.GetArchiveSha256() != want || src.GetSourceAgentId() != e.agent.String() {
		t.Errorf("plan source = %v, want digest %s and source agent %s", src, want, e.agent)
	}
	runs := e.runs()
	if len(runs) != 1 {
		t.Fatalf("pushed %d RestoreRun, want 1", len(runs))
	}
	if s := runs[0].GetSource(); s.GetArchiveSha256() != want || s.GetSourceAgentId() != e.agent.String() {
		t.Errorf("run source = %v, want digest %s and source agent %s", s, want, e.agent)
	}
}
