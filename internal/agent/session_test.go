package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/discovery"
)

func TestSessionFlushesOutboxOnConnect(t *testing.T) {
	tests := []struct {
		name string
		// offsets are the start times of the buffered results, in Put order.
		offsets []time.Duration
	}{
		{"three pending results", []time.Duration{2 * time.Minute, 0, time.Minute}},
		{"empty outbox", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newSessionEnv(t)
			e.discovered(blogJobs("pg"), nil)
			var pending []*agentpb.RunResult
			for _, off := range tc.offsets {
				r := sessionResult(sessionT0.Add(off))
				if err := e.outbox.Put(r); err != nil {
					t.Fatal(err)
				}
				pending = append(pending, r)
			}
			slices.SortFunc(pending, func(a, b *agentpb.RunResult) int { return a.GetStartedAt().AsTime().Compare(b.GetStartedAt().AsTime()) })
			acks := &ackLog{}
			e.sink.beforeAck = acks.check(e)

			e.start(t)
			want := []string{"connect", "inventory"}
			for _, r := range pending {
				want = append(want, "result "+r.GetRunId())
			}
			e.expect(t, want...)
			e.waitOutboxEmpty(t)
			acks.assert(t)
			for _, r := range pending {
				if n := e.rows(t, r.GetRunId()); n != 1 {
					t.Errorf("run %s has %d rows, want 1", r.GetRunId(), n)
				}
			}
			if got, want := e.sink.lastInventory(), InventoryFrom(blogJobs("pg"), nil); !proto.Equal(got, want) {
				t.Errorf("inventory = %v, want %v", got, want)
			}
			e.expectQuiet(t)
		})
	}
}

func TestSessionSurvivesDisconnectMidFlush(t *testing.T) {
	e := newSessionEnv(t)
	e.discovered(blogJobs("pg"), nil)
	a, b, c := sessionResult(sessionT0), sessionResult(sessionT0.Add(time.Minute)), sessionResult(sessionT0.Add(2*time.Minute))
	for _, r := range []*agentpb.RunResult{c, a, b} {
		if err := e.outbox.Put(r); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	deliveries := map[string]int{}
	e.sink.beforeAck = func(r *agentpb.RunResult) error {
		mu.Lock()
		defer mu.Unlock()
		deliveries[r.GetRunId()]++
		if r.GetRunId() == b.GetRunId() && deliveries[r.GetRunId()] == 1 {
			// Stored, but the stream ends before the ack.
			return errors.New("connection lost before the ack")
		}
		return nil
	}

	e.start(t)
	e.expect(t,
		"connect", "inventory", "result "+a.GetRunId(), "result "+b.GetRunId(),
		"connect", "inventory", "result "+b.GetRunId(), "result "+c.GetRunId())
	e.waitOutboxEmpty(t)
	e.expectQuiet(t)

	mu.Lock()
	defer mu.Unlock()
	want := map[string]int{a.GetRunId(): 1, b.GetRunId(): 2, c.GetRunId(): 1}
	for id, n := range want {
		if deliveries[id] != n {
			t.Errorf("run %s delivered %d times, want %d", id, deliveries[id], n)
		}
		if rows := e.rows(t, id); rows != 1 {
			t.Errorf("run %s has %d rows, want 1", id, rows)
		}
	}
}

// failingCache is a policy cache whose Save always fails.
type failingCache struct{}

func (failingCache) Save(*agentpb.EffectivePolicy) error { return errors.New("disk full") }

const sessionSecret = "s3-secret-must-not-leak" //nolint:gosec // test sentinel, not a credential

func sessionPolicy(rev string) *agentpb.EffectivePolicy {
	return &agentpb.EffectivePolicy{
		Revision: rev, DefaultPolicyId: "daily",
		Policies: []*agentpb.PolicySpec{{Id: "daily", Schedule: "0 3 * * *", TargetIds: []string{"s3"}}},
		Targets:  []*agentpb.TargetSpec{{Id: "s3", Type: "s3", S3: &agentpb.S3Spec{Bucket: "b", SecretKey: sessionSecret}}},
	}
}

func policyMessage(t *testing.T, p *agentpb.EffectivePolicy) *agentpb.HubMessage {
	t.Helper()
	payload, err := proto.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return &agentpb.HubMessage{Body: &agentpb.HubMessage_Policy{Policy: &agentpb.Policy{Revision: p.GetRevision(), Payload: payload}}}
}

func runJobMessage(job string) *agentpb.HubMessage {
	return &agentpb.HubMessage{Body: &agentpb.HubMessage_RunJob{RunJob: &agentpb.RunJob{Job: job, RequestId: uuid.NewString()}}}
}

func TestSessionAppliesPolicy(t *testing.T) {
	garbage := &agentpb.HubMessage{Body: &agentpb.HubMessage_Policy{Policy: &agentpb.Policy{Revision: "rev-bad", Payload: []byte{0xff, 0xff, 0xff}}}}
	tests := []struct {
		name      string
		failSave  bool
		push      []*agentpb.HubMessage // pushed before the policies
		policies  []string              // revisions to push as valid policies, after push
		wantAcks  []string
		wantRev   string // current and cached revision; "" = none
		wantError bool
	}{
		{name: "applied, cached and acked", policies: []string{"rev-1"}, wantAcks: []string{"rev-1"}, wantRev: "rev-1"},
		{name: "a newer policy replaces it", policies: []string{"rev-1", "rev-2"}, wantAcks: []string{"rev-1", "rev-2"}, wantRev: "rev-2"},
		{name: "an undecodable payload is not acked and keeps the session", push: []*agentpb.HubMessage{garbage}, policies: []string{"rev-2"}, wantAcks: []string{"rev-2"}, wantRev: "rev-2", wantError: true},
		{name: "a policy that cannot be cached is neither applied nor acked", failSave: true, policies: []string{"rev-1"}, wantError: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newSessionEnv(t)
			if tc.failSave {
				e.sess.Cache = failingCache{}
			}
			e.start(t)
			e.expect(t, "connect")
			for _, m := range tc.push {
				e.push(t, m)
			}
			for _, rev := range tc.policies {
				e.push(t, policyMessage(t, sessionPolicy(rev)))
			}
			// A RunJob after the policies marks the point where the agent
			// has handled all of them.
			e.push(t, runJobMessage("marker"))
			select {
			case <-e.sched.runNow:
			case <-time.After(waitTimeout):
				t.Fatal("the session stopped handling messages")
			}
			var want []string
			for _, rev := range tc.wantAcks {
				want = append(want, "policy-ack "+rev)
			}
			e.expect(t, want...)
			e.expectQuiet(t) // no further ack and no reconnect

			cur := e.current.Load()
			if cur.GetRevision() != tc.wantRev || (tc.wantRev != "" && !proto.Equal(cur, sessionPolicy(tc.wantRev))) {
				t.Errorf("current policy = %v, want revision %q", cur, tc.wantRev)
			}
			cached, err := e.cache.Load()
			switch {
			case tc.wantRev == "" && err == nil:
				t.Errorf("a policy was cached: %v", cached.GetRevision())
			case tc.wantRev != "" && (err != nil || !proto.Equal(cached, sessionPolicy(tc.wantRev))):
				t.Errorf("cached policy = %v, %v, want revision %q", cached.GetRevision(), err, tc.wantRev)
			}
			logged := e.log.String()
			if tc.wantError != strings.Contains(logged, "level=ERROR") {
				t.Errorf("error logged = %v, want %v:\n%s", !tc.wantError, tc.wantError, logged)
			}
			if strings.Contains(logged, sessionSecret) {
				t.Errorf("the log leaks a policy secret:\n%s", logged)
			}
		})
	}
}

func TestSessionRunJob(t *testing.T) {
	tests := []struct {
		name     string
		runErr   error
		wantWarn bool
	}{
		{"known job", nil, false},
		{"unknown job", ErrUnknownJob, true},
		{"no policy", ErrNoPolicy, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newSessionEnv(t)
			e.sched.runErr = tc.runErr
			e.start(t)
			e.expect(t, "connect")
			for range 2 { // the session survives a refused run
				e.push(t, runJobMessage("blog"))
				select {
				case job := <-e.sched.runNow:
					if job != "blog" {
						t.Fatalf("RunNow(%q), want blog", job)
					}
				case <-time.After(waitTimeout):
					t.Fatal("RunNow not called")
				}
			}
			e.expectQuiet(t) // no reconnect
			logged := e.log.String()
			if got := strings.Contains(logged, "level=WARN") && strings.Contains(logged, "blog"); got != tc.wantWarn {
				t.Errorf("warning naming the job = %v, want %v:\n%s", got, tc.wantWarn, logged)
			}
		})
	}
}

// failingOutbox is an outbox whose Put fails.
type failingOutbox struct{ *Outbox }

func (failingOutbox) Put(*agentpb.RunResult) error { return errors.New("disk full") }

func TestSessionRunLifecycle(t *testing.T) {
	job := blogJobs("pg")[0]
	pol := sessionPolicy("rev-1")
	tests := []struct {
		name string
		// connectFirst starts the stream before the run.
		connectFirst bool
		failPut      bool
		wantStarted  bool
		wantResult   bool
	}{
		{name: "connected: start and result reach the hub", connectFirst: true, wantStarted: true, wantResult: true},
		{name: "not connected: buffered and sent on connect", wantResult: true},
		{name: "a result that cannot be buffered is not sent", connectFirst: true, failPut: true, wantStarted: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newSessionEnv(t)
			e.discovered(blogJobs("pg"), nil)
			if tc.failPut {
				e.sess.Outbox = failingOutbox{e.outbox}
			}
			acks := &ackLog{}
			e.sink.beforeAck = acks.check(e)
			res := sessionResult(sessionT0)
			res.Trigger = agentpb.Trigger_TRIGGER_MANUAL
			type call struct {
				job     string
				pol     *agentpb.PolicySpec
				p       *agentpb.EffectivePolicy
				trigger agentpb.Trigger
			}
			var got call
			e.sess.Executor = runnerFunc(func(_ context.Context, j discovery.Job, ps *agentpb.PolicySpec, p *agentpb.EffectivePolicy, tr agentpb.Trigger) *agentpb.RunResult {
				got = call{j.Name, ps, p, tr}
				e.sess.OnStart(res.GetRunId(), j.Name, tr, sessionT0)
				return res
			})
			if tc.connectFirst {
				e.start(t)
				e.expect(t, "connect", "inventory")
			}

			began := time.Now()
			e.sess.Exec(context.Background(), job, pol.GetPolicies()[0], pol, agentpb.Trigger_TRIGGER_MANUAL)
			if d := time.Since(began); d > time.Second {
				t.Errorf("Exec took %v", d)
			}
			if got.job != "blog" || got.pol != pol.GetPolicies()[0] || got.p != pol || got.trigger != agentpb.Trigger_TRIGGER_MANUAL {
				t.Errorf("Executor got %+v, want the job, the spec, its snapshot and MANUAL as given", got)
			}
			if !tc.connectFirst {
				if ids := pendingIDs(t, e.outbox); !slices.Equal(ids, []string{res.GetRunId()}) {
					t.Fatalf("outbox = %v, want the result", ids)
				}
				e.start(t)
				e.expect(t, "connect", "inventory")
			}
			if tc.wantStarted {
				e.expect(t, "started "+res.GetRunId())
			}
			if tc.wantResult {
				e.expect(t, "result "+res.GetRunId())
				e.waitOutboxEmpty(t)
				acks.assert(t)
				run, stored, err := e.sink.runs.Get(context.Background(), uuid.MustParse(res.GetRunId()))
				if err != nil || run.Status != "ok" || run.Trigger != "manual" || !proto.Equal(stored, res) {
					t.Errorf("hub stored %+v %v, %v", run, stored, err)
				}
			}
			e.expectQuiet(t)
			if tc.failPut && !strings.Contains(e.log.String(), "level=ERROR") {
				t.Errorf("the lost result was not logged:\n%s", e.log.String())
			}
		})
	}
}

func TestSessionStartWhileDisconnectedDoesNotBlock(t *testing.T) {
	e := newSessionEnv(t)
	began := time.Now()
	runID := uuid.NewString()
	e.sess.OnStart(runID, "blog", agentpb.Trigger_TRIGGER_SCHEDULE, sessionT0)
	e.sess.OnDiscover(blogJobs("pg"), nil)
	if d := time.Since(began); d > 100*time.Millisecond {
		t.Errorf("OnStart and OnDiscover took %v without a connection", d)
	}
	// The deferred inventory and the start of the run, still in flight, are
	// sent on connect.
	e.start(t)
	e.expect(t, "connect", "inventory", "started "+runID)
	e.expectQuiet(t)
}

// TestSessionResendsStartsOfRunsInFlight: a run that started while the
// agent was not connected (or whose start the hub never stored) is reported
// as started on every new session until its result is delivered, so the
// hub's monitor does not take it for a missed run. A run that finished is
// not reported as started again.
func TestSessionResendsStartsOfRunsInFlight(t *testing.T) {
	e := newSessionEnv(t)
	e.discovered(blogJobs("pg"), nil)
	inFlight := uuid.NewString()
	e.sess.OnStart(inFlight, "blog", agentpb.Trigger_TRIGGER_SCHEDULE, sessionT0)
	done := sessionResult(sessionT0.Add(time.Minute))
	e.sess.Executor = runnerFunc(func(_ context.Context, j discovery.Job, _ *agentpb.PolicySpec, _ *agentpb.EffectivePolicy, tr agentpb.Trigger) *agentpb.RunResult {
		e.sess.OnStart(done.GetRunId(), j.Name, tr, done.GetStartedAt().AsTime())
		return done
	})
	pol := sessionPolicy("rev-1")
	e.sess.Exec(context.Background(), blogJobs("pg")[0], pol.GetPolicies()[0], pol, agentpb.Trigger_TRIGGER_SCHEDULE)

	e.start(t)
	e.expect(t, "connect", "inventory", "started "+inFlight, "result "+done.GetRunId())
	e.waitOutboxEmpty(t)
	e.expectQuiet(t)
	run, _, err := e.sink.runs.Get(context.Background(), uuid.MustParse(inFlight))
	if err != nil || run.Status != "running" || run.Job != "blog" || !run.StartedAt.Equal(sessionT0) {
		t.Errorf("hub stored the run in flight as %+v, %v; want blog running since %s", run, err, sessionT0)
	}

	// Once delivered, the run is no longer in flight.
	finished := sessionResult(sessionT0)
	finished.RunId = inFlight
	e.sess.deliver(finished)
	e.expect(t, "result "+inFlight)
	e.waitOutboxEmpty(t)
	if starts := e.sess.inFlight(); len(starts) != 0 {
		t.Errorf("runs in flight after their results = %v, want none", starts)
	}
}

func TestSessionInventoryUpdates(t *testing.T) {
	withProblem := blogJobs("pg-new")
	withProblem[0].Problems = []discovery.Problem{{Container: "blog-db-1", Label: "hortix.db.user", Message: "empty"}}
	orphans := []discovery.Problem{{Container: "stray-1", Label: "hortix.job", Message: "invalid job name"}}
	steps := []struct {
		name     string
		jobs     []discovery.Job
		orphans  []discovery.Problem
		wantSent bool
	}{
		{"same discovery again", blogJobs("pg"), nil, false},
		{"a member's credential changed", blogJobs("pg-new"), nil, true},
		{"equal content in fresh values", blogJobs("pg-new"), []discovery.Problem{}, false},
		{"a job problem appeared", withProblem, nil, true},
		{"an orphan appeared", withProblem, orphans, true},
		{"a job disappeared", nil, orphans, true},
	}

	e := newSessionEnv(t)
	e.discovered(blogJobs("pg"), nil)
	e.start(t)
	e.expect(t, "connect", "inventory")
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			e.discovered(st.jobs, st.orphans)
			// A RunStarted after the discovery marks how far the hub got.
			marker := uuid.NewString()
			e.sess.OnStart(marker, "blog", agentpb.Trigger_TRIGGER_SCHEDULE, sessionT0)
			if st.wantSent {
				e.expect(t, "inventory", "started "+marker)
				if got, want := e.sink.lastInventory(), InventoryFrom(st.jobs, st.orphans); !proto.Equal(got, want) {
					t.Errorf("inventory = %v, want %v", got, want)
				}
			} else {
				e.expect(t, "started "+marker)
			}
		})
	}
	t.Run("a new session always sends", func(t *testing.T) {
		e.reg.Cut(e.agentID) // ends the stream; the agent reconnects
		e.expect(t, "connect", "inventory")
		if got, want := e.sink.lastInventory(), InventoryFrom(nil, orphans); !proto.Equal(got, want) {
			t.Errorf("inventory = %v, want %v", got, want)
		}
	})
}

func TestSessionDefersInventoryUntilDiscovery(t *testing.T) {
	e := newSessionEnv(t)
	e.start(t)
	e.expect(t, "connect")
	marker := uuid.NewString()
	e.sess.OnStart(marker, "blog", agentpb.Trigger_TRIGGER_SCHEDULE, sessionT0)
	e.expect(t, "started "+marker) // no inventory before the first discovery
	e.discovered(blogJobs("pg"), nil)
	e.expect(t, "inventory")
}
