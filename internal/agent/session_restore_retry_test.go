package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
)

// TestRestoreRunAfterAckIsNotRunAgain: a RestoreRun for a restore that
// ended and whose result the hub acknowledged is ignored.
func TestRestoreRunAfterAckIsNotRunAgain(t *testing.T) {
	e := newRestoreSessionEnv(t)
	e.connect(t)
	e.expectInFlight(t)
	e.release()
	e.deliver(t, e.runMsg(restoreA))
	e.expectRun(t, restoreA)
	e.deliver(t, &agentpb.HubMessage{Body: &agentpb.HubMessage_RestoreAck{RestoreAck: &agentpb.RestoreAck{RestoreId: restoreA}}})
	e.deliver(t, e.runMsg(restoreA))
	e.quiet(t)
	e.sess.Wait()
	if n := e.handled.Load(); n != 1 {
		t.Errorf("the handler ran %d times, want 1", n)
	}
	if !strings.Contains(e.log.String(), "level=WARN") {
		t.Errorf("the ignored request was not logged:\n%s", e.log.String())
	}
}

// TestRestoreRunWithUnreadableResult: a stored result that cannot be read
// is answered with a failed result, and the restore is not run again.
func TestRestoreRunWithUnreadableResult(t *testing.T) {
	e := newRestoreSessionEnv(t)
	dir := filepath.Join(e.outbox.Dir, "agent", "restore-outbox")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, restoreA+".pb"), []byte{0xff, 0xff}, 0o600); err != nil {
		t.Fatal(err)
	}
	const want = "the stored result could not be read; check the host"
	e.deliver(t, e.runMsg(restoreA)) // not connected: the answer is buffered
	e.sess.Wait()
	if _, err := os.Stat(filepath.Join(dir, restoreA+".pb.corrupt")); err != nil {
		t.Errorf("unreadable result not quarantined: %v", err)
	}
	e.connect(t)
	r := e.next(t).GetRestoreResult()
	if r.GetRestoreId() != restoreA || r.GetOk() || r.GetError() != want || r.GetFinishedAt() == nil {
		t.Fatalf("got %v, want the failed result", r)
	}
	e.expectInFlight(t)
	e.deliver(t, e.runMsg(restoreA)) // and it answers a retry
	if got := e.next(t).GetRestoreResult(); !proto.Equal(got, r) {
		t.Errorf("re-sent %v, want %v", got, r)
	}
	e.quiet(t)
	e.sess.Wait()
	if n := e.handled.Load(); n != 0 {
		t.Errorf("the handler ran %d times, want 0", n)
	}
	if stored, ok, err := e.outbox.Get(restoreA); err != nil || !ok || !proto.Equal(stored, r) {
		t.Errorf("outbox holds %v, %v, %v; want the failed result", stored, ok, err)
	}
}

// TestRestoreAckMarksFinishedFirst: the acknowledged restore is remembered
// as finished before its buffered result is removed, so a RestoreRun retry
// in between is never run; even a failed removal leaves it finished.
func TestRestoreAckMarksFinishedFirst(t *testing.T) {
	e := newRestoreSessionEnv(t)
	// A non-empty directory where the result file would be: removing it fails.
	blocker := filepath.Join(e.outbox.Dir, "agent", "restore-outbox", restoreA+".pb")
	if err := os.MkdirAll(filepath.Join(blocker, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	e.deliver(t, &agentpb.HubMessage{Body: &agentpb.HubMessage_RestoreAck{RestoreAck: &agentpb.RestoreAck{RestoreId: restoreA}}})
	if !e.sess.hasFinished(restoreA) {
		t.Error("acknowledged restore not remembered as finished")
	}
	if !strings.Contains(e.log.String(), "drop acknowledged restore result") {
		t.Errorf("failed removal not logged:\n%s", e.log.String())
	}
}
