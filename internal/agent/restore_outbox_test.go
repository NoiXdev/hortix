package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
)

func restoreResult(id string, started time.Time) *agentpb.RestoreResult {
	return &agentpb.RestoreResult{
		RestoreId: id, Ok: true, SafetyArchiveKey: "a/app/pre-restore/x.tar.zst.age",
		SafetyManifestJson: []byte(`{"job":"app"}`), StartedAt: timestamppb.New(started),
		FinishedAt: timestamppb.New(started.Add(time.Minute)),
	}
}

func restorePendingIDs(t *testing.T, o *RestoreOutbox) []string {
	t.Helper()
	rs, err := o.Pending()
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	ids := []string{}
	for _, r := range rs {
		ids = append(ids, r.GetRestoreId())
	}
	return ids
}

func TestRestoreOutbox(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	o := &RestoreOutbox{Dir: t.TempDir()}
	if _, ok, err := o.Get(runA); ok || err != nil {
		t.Fatalf("Get on empty outbox = %v, %v", ok, err)
	}
	if got := restorePendingIDs(t, o); len(got) != 0 {
		t.Fatalf("empty outbox pending = %v", got)
	}
	a, b := restoreResult(runA, t0.Add(time.Hour)), restoreResult(runB, t0)
	for _, r := range []*agentpb.RestoreResult{a, b} {
		if err := o.Put(r); err != nil {
			t.Fatalf("Put: %v", err)
		}
	}
	fi, err := os.Stat(filepath.Join(o.Dir, "agent", "restore-outbox", runA+".pb"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}
	got, ok, err := o.Get(runA)
	if err != nil || !ok || !proto.Equal(got, a) {
		t.Fatalf("Get = %v, %v, %v; want %v", got, ok, err, a)
	}
	if ids := restorePendingIDs(t, o); len(ids) != 2 || ids[0] != runB || ids[1] != runA {
		t.Fatalf("pending = %v, want oldest first [%s %s]", ids, runB, runA)
	}

	for _, id := range []string{runA, runA, runC} { // repeated and unknown acks are no-ops
		if err := o.Ack(id); err != nil {
			t.Fatalf("Ack(%s): %v", id, err)
		}
	}
	if _, ok, err := o.Get(runA); ok || err != nil {
		t.Errorf("Get after Ack = %v, %v", ok, err)
	}
	if ids := restorePendingIDs(t, o); len(ids) != 1 || ids[0] != runB {
		t.Errorf("pending after ack = %v, want [%s]", ids, runB)
	}
}

func TestRestoreOutboxRejectsUnsafeID(t *testing.T) {
	for _, id := range []string{"", "../../etc/passwd", "r-1", "0B8F6C1E-3A52-4D7E-9A1F-1C2D3E4F5A61"} {
		t.Run(id, func(t *testing.T) {
			o := &RestoreOutbox{Dir: t.TempDir()}
			if err := o.Put(restoreResult(id, time.Now())); err == nil {
				t.Errorf("Put(%q) succeeded", id)
			}
			if _, _, err := o.Get(id); err == nil {
				t.Errorf("Get(%q) succeeded", id)
			}
			if err := o.Ack(id); err == nil {
				t.Errorf("Ack(%q) succeeded", id)
			}
		})
	}
}

func TestRestoreOutboxQuarantinesCorruptFile(t *testing.T) {
	o := &RestoreOutbox{Dir: t.TempDir()}
	if err := o.Put(restoreResult(runA, time.Now())); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(o.Dir, "agent", "restore-outbox", runB+".pb")
	if err := os.WriteFile(bad, []byte{0xff, 0xff, 0xff}, 0o600); err != nil {
		t.Fatal(err)
	}
	if ids := restorePendingIDs(t, o); len(ids) != 1 || ids[0] != runA {
		t.Fatalf("pending = %v, want only the good result", ids)
	}
	if _, err := os.Stat(bad + ".corrupt"); err != nil {
		t.Fatalf("corrupt file not quarantined: %v", err)
	}
}

func TestRestoreOutboxGetQuarantinesCorruptFile(t *testing.T) {
	o := &RestoreOutbox{Dir: t.TempDir()}
	dir := filepath.Join(o.Dir, "agent", "restore-outbox")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, runB+".pb")
	if err := os.WriteFile(bad, []byte{0xff, 0xff, 0xff}, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := o.Get(runB); err == nil || ok {
		t.Fatalf("Get = %v, %v; want an error", ok, err)
	}
	if _, err := os.Stat(bad + ".corrupt"); err != nil {
		t.Fatalf("corrupt file not quarantined: %v", err)
	}
	if _, ok, err := o.Get(runB); ok || err != nil {
		t.Errorf("second Get = %v, %v; want none", ok, err)
	}
}
