package runs

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
)

func TestLatestUploadSizesWindow(t *testing.T) {
	// Every run uploads to target a; only the run at index bAt (0 is the
	// newest) uploads to target b. Run i has size 1000+i.
	tests := []struct {
		name  string
		runs  int
		bAt   int
		wantB int64
	}{
		{"b in the newest run", 3, 0, 1000},
		{"b in the oldest run of the window", uploadScanRuns, uploadScanRuns - 1, 1000 + uploadScanRuns - 1},
		{"b just beyond the window is not read", uploadScanRuns + 1, uploadScanRuns, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, db, _ := newService(t)
			agent := addAgent(t, db)
			for i := 0; i < tt.runs; i++ {
				r := result(uuid.NewString(), "shop", agentpb.Status_STATUS_OK, t0.Add(-time.Duration(i)*time.Hour))
				r.SizeBytes = int64(1000 + i)
				r.Targets = []*agentpb.TargetOutcome{{TargetId: "a", Uploaded: true}}
				if i == tt.bAt {
					r.Targets = append(r.Targets, &agentpb.TargetOutcome{TargetId: "b", Uploaded: true})
				}
				mustResult(t, svc, agent, r)
			}
			// Failed runs never uploaded: they take no place in the window.
			for i := 0; i < 3; i++ {
				mustResult(t, svc, agent, result(uuid.NewString(), "shop", agentpb.Status_STATUS_FAILED, t0.Add(time.Duration(i+1)*time.Minute)))
			}
			got, err := svc.LatestUploadSizes(context.Background(), []JobKey{{AgentID: agent, Job: "shop"}}, []string{"a", "b"})
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]int64{"a": 1000, "b": tt.wantB}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("LatestUploadSizes = %v, want %v", got, want)
			}
		})
	}
}
