package restores

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/delivery"
)

func TestPlanPushesRestorePlan(t *testing.T) {
	e := newOrchEnv(t)
	e.hubKey = newIdentity(t) // kept, but a known manifest needs no identity
	r, err := e.o.Plan(context.Background(), e.request(e.known, ""))
	if err != nil {
		t.Fatal(err)
	}
	if r.State != StatePlanning || r.CreatedBy != "admin" || string(r.ManifestJSON) != `{"job":"shop"}` || r.TargetAgentID != e.agent {
		t.Errorf("row = %+v, want planning with the known manifest", r)
	}
	p := e.lastPlan(t)
	src := p.GetSource()
	if p.GetRestoreId() != r.ID.String() || p.GetJob() != "shop" || src.GetArchiveKey() != e.known ||
		src.GetTarget().GetId() != "s3-main" || string(src.GetManifestJson()) != `{"job":"shop"}` ||
		src.GetTarget().GetS3().GetAccessKey() != "AK-"+e.agent.String() {
		t.Errorf("RestorePlan = %v", p)
	}
	if !p.GetSelection().GetAll() || !p.GetSelection().GetIncludeGlobals() {
		t.Errorf("selection = %v, want all with globals", p.GetSelection())
	}
	if len(p.GetFileKey()) != 0 {
		t.Error("RestorePlan carries a file key although the manifest is known")
	}
}

func TestPlanNeedsKeyWhenManifestUnknown(t *testing.T) {
	uploaded := newIdentity(t)
	stranger := newIdentity(t)
	hybrid, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		hubKept bool
		key     string
		sealHub bool // the archive is sealed to the hub key too
		pq      bool // the archive is sealed to the post-quantum key only
		wantErr error
	}{
		{"hub key not kept and no key", false, "", false, false, ErrKeyRequired},
		{"uploaded key", false, "\n  " + uploaded.String() + "\n", false, false, nil},
		{"uploaded key file with a comment", false, "# created: today\n" + uploaded.String() + "\n", false, false, nil},
		{"hub key kept", true, "", true, false, nil},
		{"uploaded key wins over the hub key", true, uploaded.String(), false, false, nil},
		{"post-quantum key file with CRLF line ends", false, "# created: today\r\n" + hybrid.String() + "\r\n", false, true, nil},
		{"unreadable key", true, "AGE-SECRET-KEY-1NOPE", true, false, ErrBadKey},
		{"key that does not open the archive", false, stranger.String(), false, false, ErrWrongKey},
		{"hub key the archive is not sealed to", true, "", false, false, ErrWrongKey},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newOrchEnv(t)
			e.recipients = []age.Recipient{uploaded.Recipient()}
			if tc.pq {
				e.recipients = []age.Recipient{hybrid.Recipient()}
			}
			if tc.hubKept {
				e.hubKey = newIdentity(t)
			}
			if !tc.sealHub {
				hub := e.hubKey
				e.hubKey = nil
				// The first read seals the archive, here without the hub key.
				rc, err := e.main.Get(context.Background(), e.unknown)
				if err != nil {
					t.Fatal(err)
				}
				_ = rc.Close()
				e.hubKey = hub
			}
			r, err := e.o.Plan(context.Background(), e.request(e.unknown, tc.key))
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Plan = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				if len(e.push.sent()) != 0 {
					t.Error("pushed a RestorePlan for a refused request")
				}
				if active, _ := e.st.Active(context.Background(), e.agent, "shop"); active {
					t.Error("a refused request left an active restore")
				}
				return
			}
			p := e.lastPlan(t)
			if !e.opensArchive(t, p.GetFileKey(), e.unknown) {
				t.Errorf("the pushed file key does not open the archive")
			}
			if len(p.GetSource().GetManifestJson()) != 0 || len(r.ManifestJSON) != 0 {
				t.Error("a manifest was sent or stored for an unknown archive")
			}
		})
	}
}

func TestPlanChecks(t *testing.T) {
	tests := []struct {
		name      string
		setup     func(t *testing.T, e *orchEnv, r *PlanRequest)
		wantErr   error
		wantField string
	}{
		{"target agent without the job", func(_ *testing.T, _ *orchEnv, r *PlanRequest) { r.TargetAgentID = uuid.New() }, nil, "target_agent"},
		{"revoked target agent", func(_ *testing.T, e *orchEnv, _ *PlanRequest) {
			e.cat.jobs[e.agent.String()+"/shop"] = catalog.Job{AgentID: e.agent, Name: "shop", Present: true, AgentRevoked: true}
		}, nil, "target_agent"},
		{"job gone from the target agent", func(_ *testing.T, e *orchEnv, _ *PlanRequest) {
			e.cat.jobs[e.agent.String()+"/shop"] = catalog.Job{AgentID: e.agent, Name: "shop"}
		}, nil, "target_agent"},
		{"archive of another job", func(_ *testing.T, e *orchEnv, r *PlanRequest) {
			r.ArchiveKey = e.agent.String() + "/blog/" + archiveName("blog", 2)
		}, nil, "archive_key"},
		{"unknown target", func(_ *testing.T, _ *orchEnv, r *PlanRequest) { r.TargetID = "nope" }, nil, "target_id"},
		{"agent offline", func(_ *testing.T, e *orchEnv, _ *PlanRequest) { e.online = false }, ErrAgentOffline, ""},
		{"restore already active", func(t *testing.T, e *orchEnv, _ *PlanRequest) { e.create(t) }, ErrBusy, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newOrchEnv(t)
			req := e.request(e.known, "")
			tc.setup(t, e, &req)
			_, err := e.o.Plan(context.Background(), req)
			if tc.wantField != "" {
				var inv *InvalidError
				if !errors.As(err, &inv) || inv.Field != tc.wantField {
					t.Fatalf("Plan = %v, want an InvalidError on %s", err, tc.wantField)
				}
			} else if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Plan = %v, want %v", err, tc.wantErr)
			}
			if len(e.push.sent()) != 0 {
				t.Error("pushed a RestorePlan for a refused request")
			}
		})
	}
}

// TestPlanPushFails: a plan that never reached the agent ends plan_failed,
// "agent offline" without a stream and "the request could not be sent to
// the host" when the send failed; one whose delivery is unknown stays
// planning.
func TestPlanPushFails(t *testing.T) {
	tests := []struct {
		name      string
		pushErr   error
		wantErr   error
		wantState State
		wantText  string
	}{
		{"offline", delivery.ErrAgentOffline, ErrAgentOffline, StatePlanFailed, "agent offline"},
		{"timeout", delivery.ErrPushTimeout, nil, StatePlanning, ""},
		{"send failed", errSendFailed, errSendFailed, StatePlanFailed, "the request could not be sent to the host"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newOrchEnv(t)
			e.push.err = tc.pushErr
			_, err := e.o.Plan(context.Background(), e.request(e.known, ""))
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Plan = %v, want %v", err, tc.wantErr)
			}
			r := e.get(t, uuid.MustParse(e.lastPlan(t).GetRestoreId()))
			if r.State != tc.wantState {
				t.Errorf("state = %s, want %s", r.State, tc.wantState)
			}
			if r.Error != tc.wantText {
				t.Errorf("error = %q, want %q", r.Error, tc.wantText)
			}
		})
	}
}

// TestIdentityNeverStored: an uploaded key reaches the agent but no column
// of the restore's row and no log line.
func TestIdentityNeverStored(t *testing.T) {
	ctx := context.Background()
	e := newOrchEnv(t)
	uploaded := newIdentity(t)
	key := uploaded.String()
	e.recipients = []age.Recipient{uploaded.Recipient()}
	r, err := e.o.Plan(ctx, e.request(e.unknown, key))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.o.Planned(ctx, e.agent, planned(r.ID, "")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.o.Start(ctx, r.ID, key); err != nil {
		t.Fatal(err)
	}
	if _, err := e.o.Start(ctx, r.ID, key); !errors.Is(err, ErrNotReady) || strings.Contains(err.Error(), key) {
		t.Fatalf("second Start = %v, want ErrNotReady without the key", err)
	}
	if _, err := e.o.Plan(ctx, e.request(e.unknown, key+"x")); !errors.Is(err, ErrBadKey) || strings.Contains(err.Error(), "AGE-SECRET") {
		t.Fatalf("Plan with a bad key = %v, want ErrBadKey without the key", err)
	}
	if runs := e.runs(); len(runs) != 1 || !e.opensArchive(t, runs[0].GetFileKey(), e.unknown) || !e.opensArchive(t, e.lastPlan(t).GetFileKey(), e.unknown) {
		t.Fatal("the archive's file key did not reach the agent")
	}
	for _, m := range e.push.sent() {
		if strings.Contains(m.String(), key) {
			t.Fatalf("a pushed message carries the uploaded key: %v", m)
		}
	}

	rows, err := e.st.DB.Query(`SELECT * FROM restores`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	secret := strings.TrimPrefix(key, "AGE-SECRET-KEY-")
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for i, v := range vals {
			var s string
			switch v := v.(type) {
			case string:
				s = v
			case []byte:
				s = string(v)
			}
			if strings.Contains(strings.ToUpper(s), secret) {
				t.Errorf("column %s holds the key", cols[i])
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if e.logs.Len() == 0 {
		t.Fatal("nothing was logged; the log check proves nothing")
	}
	if strings.Contains(strings.ToUpper(e.logs.String()), secret) {
		t.Errorf("a log line holds the key:\n%s", e.logs)
	}
}

func TestHubKeyKept(t *testing.T) {
	e := newOrchEnv(t)
	if e.o.HubKeyKept(context.Background()) {
		t.Error("HubKeyKept = true without a kept key")
	}
	e.hubKey = newIdentity(t)
	if !e.o.HubKeyKept(context.Background()) {
		t.Error("HubKeyKept = false with a kept key")
	}
}

// TestPlanRequestRedactsKey: printing or logging a plan request never shows
// its key.
func TestPlanRequestRedactsKey(t *testing.T) {
	e := newOrchEnv(t)
	key := newIdentity(t).String()
	r := e.request(e.known, key)
	var logged bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logged, nil))
	log.Info("plan", "request", r, "pointer", &r)
	log.Info("plan", slog.Any("request", r))
	out := logged.String() + fmt.Sprintf("%v %+v %#v %v", r, r, r, &r)
	if strings.Contains(out, key) || strings.Contains(out, "AGE-SECRET") {
		t.Errorf("the key was printed:\n%s", out)
	}
	if !strings.Contains(out, "redacted") || !strings.Contains(out, r.ArchiveKey) {
		t.Errorf("the request was not printed with its key redacted:\n%s", out)
	}
	if noKey := e.request(e.known, ""); strings.Contains(fmt.Sprint(noKey), "redacted") {
		t.Errorf("a request without a key prints %v", noKey)
	}
}
