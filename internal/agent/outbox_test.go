package agent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
)

const (
	runA = "0b8f6c1e-3a52-4d7e-9a1f-1c2d3e4f5a61"
	runB = "1b8f6c1e-3a52-4d7e-9a1f-1c2d3e4f5a62"
	runC = "2b8f6c1e-3a52-4d7e-9a1f-1c2d3e4f5a63"
)

func result(id string, started time.Time) *agentpb.RunResult {
	return &agentpb.RunResult{RunId: id, Job: "shop", Status: agentpb.Status_STATUS_OK, StartedAt: timestamppb.New(started)}
}

func pendingIDs(t *testing.T, o *Outbox) []string {
	t.Helper()
	rs, err := o.Pending()
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	ids := []string{}
	for _, r := range rs {
		ids = append(ids, r.GetRunId())
	}
	return ids
}

func TestOutboxOrderAndAck(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		put       []*agentpb.RunResult
		ack       []string
		wantOrder []string
		wantAfter []string
	}{
		{
			name:      "oldest first regardless of put order",
			put:       []*agentpb.RunResult{result(runC, t0.Add(2*time.Hour)), result(runA, t0), result(runB, t0.Add(time.Hour))},
			ack:       []string{runB},
			wantOrder: []string{runA, runB, runC},
			wantAfter: []string{runA, runC},
		},
		{
			name:      "same start ordered by run id",
			put:       []*agentpb.RunResult{result(runB, t0), result(runA, t0)},
			ack:       []string{runA, runA, runC}, // repeated and unknown acks are no-ops
			wantOrder: []string{runA, runB},
			wantAfter: []string{runB},
		},
		{
			name:      "a second put of one run replaces it",
			put:       []*agentpb.RunResult{result(runA, t0), result(runA, t0)},
			ack:       []string{runA},
			wantOrder: []string{runA},
			wantAfter: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := &Outbox{Dir: t.TempDir()}
			if got := pendingIDs(t, o); len(got) != 0 {
				t.Fatalf("empty outbox pending = %v", got)
			}
			for _, r := range tt.put {
				if err := o.Put(r); err != nil {
					t.Fatalf("Put: %v", err)
				}
			}
			for _, r := range tt.put {
				fi, err := os.Stat(filepath.Join(o.Dir, "agent", "outbox", r.GetRunId()+".pb"))
				if err != nil {
					t.Fatal(err)
				}
				if fi.Mode().Perm() != 0o600 {
					t.Fatalf("mode = %v, want 0600", fi.Mode().Perm())
				}
			}
			if got := pendingIDs(t, o); !slices.Equal(got, tt.wantOrder) {
				t.Fatalf("pending = %v, want %v", got, tt.wantOrder)
			}
			for _, id := range tt.ack {
				if err := o.Ack(id); err != nil {
					t.Fatalf("Ack(%s): %v", id, err)
				}
			}
			if got := pendingIDs(t, o); !slices.Equal(got, tt.wantAfter) {
				t.Fatalf("pending after ack = %v, want %v", got, tt.wantAfter)
			}
		})
	}
}

func TestOutboxRejectsUnsafeRunID(t *testing.T) {
	tests := []string{"", "../../etc/passwd", "not-a-uuid", "{" + runA + "}", "urn:uuid:" + runA, "0B8F6C1E-3A52-4D7E-9A1F-1C2D3E4F5A61"}
	for _, id := range tests {
		t.Run(id, func(t *testing.T) {
			o := &Outbox{Dir: t.TempDir()}
			if err := o.Put(result(id, time.Now())); err == nil {
				t.Fatalf("Put(%q) succeeded", id)
			}
			if err := o.Ack(id); err == nil {
				t.Fatalf("Ack(%q) succeeded", id)
			}
			if _, err := os.Stat(filepath.Join(o.Dir, "agent", "outbox")); err == nil {
				entries, _ := os.ReadDir(filepath.Join(o.Dir, "agent", "outbox"))
				if len(entries) != 0 {
					t.Fatalf("outbox has files after rejected put: %v", entries)
				}
			}
		})
	}
}

func TestOutboxQuarantinesCorruptFile(t *testing.T) {
	tests := []struct {
		name    string
		content []byte
	}{
		{name: "garbage", content: []byte{0xff, 0xff, 0xff, 0xff}},
		{name: "truncated varint", content: []byte{0x0a, 0x80}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := &Outbox{Dir: t.TempDir()}
			if err := o.Put(result(runA, time.Now())); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(o.Dir, "agent", "outbox")
			bad := filepath.Join(dir, runB+".pb")
			if err := os.WriteFile(bad, tt.content, 0o600); err != nil {
				t.Fatal(err)
			}
			if got := pendingIDs(t, o); !slices.Equal(got, []string{runA}) {
				t.Fatalf("pending = %v, want only the good result", got)
			}
			if _, err := os.Stat(bad + ".corrupt"); err != nil {
				t.Fatalf("corrupt file not quarantined: %v", err)
			}
			if _, err := os.Stat(bad); !os.IsNotExist(err) {
				t.Fatalf("corrupt file still pending: %v", err)
			}
			if got := pendingIDs(t, o); !slices.Equal(got, []string{runA}) {
				t.Fatalf("second pending = %v", got)
			}
		})
	}
}
