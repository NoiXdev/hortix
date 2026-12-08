package agent

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/discovery"
)

func TestSchedulerFiresOnCron(t *testing.T) {
	tests := []struct {
		name     string
		schedule string
		start    time.Time
		fires    []time.Time
	}{
		{name: "every five minutes", schedule: "*/5 * * * *", start: utc(2026, 12, 8, 10, 0, 30),
			fires: []time.Time{utc(2026, 12, 8, 10, 5, 0), utc(2026, 12, 8, 10, 10, 0)}},
		{name: "start on a match does not fire", schedule: "@hourly", start: utc(2026, 12, 8, 10, 0, 0),
			fires: []time.Time{utc(2026, 12, 8, 11, 0, 0), utc(2026, 12, 8, 12, 0, 0)}},
		{name: "daily", schedule: "0 3 * * *", start: utc(2026, 12, 8, 2, 59, 59),
			fires: []time.Time{utc(2026, 12, 8, 3, 0, 0), utc(2026, 12, 9, 3, 0, 0)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newSchedHarness(t, tt.start, cronPolicy(tt.schedule), "shop")
			h.start()
			for _, at := range tt.fires {
				h.clock.waitPending(t, at, 1)
				h.clock.Set(at.Add(-time.Second))
				h.expectNoExec()
				got := h.fireAt(at, 1)[0]
				want := execCall{job: "shop", policy: "default", trigger: agentpb.Trigger_TRIGGER_SCHEDULE, at: at, resolvedFrom: true}
				if got != want {
					t.Fatalf("run = %+v, want %+v", got, want)
				}
			}
			h.expectNoExec()
		})
	}
}

func TestSchedulerTimezone(t *testing.T) {
	summer := utc(2026, 7, 1, 0, 0, 0)
	winter := utc(2026, 12, 8, 0, 0, 0)
	tests := []struct {
		name           string
		policyTZ       string
		agentTZ        string
		start          time.Time
		want           time.Time
		wantFireAtTime bool
	}{
		// 03:00 CEST (UTC+2) is 01:00Z; 03:00 CET (UTC+1) is 02:00Z.
		{name: "Berlin in summer", policyTZ: "Europe/Berlin", start: summer, want: utc(2026, 7, 1, 1, 0, 0)},
		{name: "Berlin in winter", policyTZ: "Europe/Berlin", start: winter, want: utc(2026, 12, 8, 2, 0, 0)},
		{name: "agent zone when the hub sends none", agentTZ: "Europe/Berlin", start: summer, want: utc(2026, 7, 1, 1, 0, 0)},
		{name: "policy zone beats agent zone", policyTZ: "America/New_York", agentTZ: "Europe/Berlin", start: winter,
			want: utc(2026, 12, 8, 8, 0, 0)},
		{name: "UTC without any zone", start: winter, want: utc(2026, 12, 8, 3, 0, 0)},
		{name: "invalid zone falls back to UTC", policyTZ: "Mars/Olympus", start: winter, want: utc(2026, 12, 8, 3, 0, 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newSchedHarness(t, tt.start, cronPolicyTZ("0 3 * * *", tt.policyTZ), "shop")
			h.s.Timezone = tt.agentTZ
			h.start()
			got := h.fireAt(tt.want, 1)[0]
			if !got.at.Equal(tt.want) || got.job != "shop" {
				t.Fatalf("run = %+v, want shop at %s", got, tt.want)
			}
		})
	}
}

func TestSchedulerNoCatchUp(t *testing.T) {
	tests := []struct {
		name      string
		schedule  string
		start     time.Time
		firstFire time.Time
		jumpTo    time.Time
		wantNext  time.Time
	}{
		{name: "clock jumps one hour", schedule: "*/5 * * * *", start: utc(2026, 12, 8, 10, 0, 30),
			firstFire: utc(2026, 12, 8, 10, 5, 0), jumpTo: utc(2026, 12, 8, 11, 2, 0), wantNext: utc(2026, 12, 8, 11, 5, 0)},
		{name: "late by less than one period", schedule: "*/5 * * * *", start: utc(2026, 12, 8, 10, 0, 30),
			firstFire: utc(2026, 12, 8, 10, 5, 0), jumpTo: utc(2026, 12, 8, 10, 7, 0), wantNext: utc(2026, 12, 8, 10, 10, 0)},
		{name: "host slept two days", schedule: "0 3 * * *", start: utc(2026, 12, 8, 2, 0, 0),
			firstFire: utc(2026, 12, 8, 3, 0, 0), jumpTo: utc(2026, 12, 10, 10, 0, 0), wantNext: utc(2026, 12, 11, 3, 0, 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newSchedHarness(t, tt.start, cronPolicy(tt.schedule), "shop")
			h.start()
			h.clock.waitPending(t, tt.firstFire, 1)
			h.clock.Set(tt.jumpTo)
			if got := h.expectExec(); !got.at.Equal(tt.jumpTo) {
				t.Fatalf("late run at %s, want %s", got.at, tt.jumpTo)
			}
			h.clock.waitPending(t, tt.wantNext, 1)
			h.expectNoExec() // exactly one run for all the missed firings
			if got := h.fireAt(tt.wantNext, 1)[0]; !got.at.Equal(tt.wantNext) {
				t.Fatalf("next run at %s, want %s", got.at, tt.wantNext)
			}
			h.expectNoExec()
		})
	}
}

func TestRunNowUnknownJob(t *testing.T) {
	start := utc(2026, 12, 8, 10, 0, 0)
	noDefault := cronPolicy("0 3 * * *")
	noDefault.DefaultPolicyId = ""
	assigned := cronPolicy("0 3 * * *")
	assigned.Policies = append(assigned.Policies, &agentpb.PolicySpec{Id: "manual", Schedule: "0 4 * * *"})
	assigned.Assignments = map[string]string{"shop": "manual"}
	tests := []struct {
		name       string
		notRunning bool
		policy     *agentpb.EffectivePolicy
		job        string
		wantErr    error
		wantPolicy string
	}{
		{name: "unknown job", policy: cronPolicy("0 3 * * *"), job: "nope", wantErr: ErrUnknownJob},
		{name: "scheduler not running", notRunning: true, policy: cronPolicy("0 3 * * *"), job: "shop", wantErr: ErrUnknownJob},
		{name: "no policy applies", policy: noDefault, job: "shop", wantErr: ErrNoPolicy},
		{name: "no policy yet", policy: nil, job: "shop", wantErr: ErrNoPolicy},
		{name: "default policy", policy: cronPolicy("0 3 * * *"), job: "shop", wantPolicy: "default"},
		{name: "assigned policy", policy: assigned, job: "shop", wantPolicy: "manual"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newSchedHarness(t, start, tt.policy, "shop")
			if !tt.notRunning {
				h.start()
				h.waitDiscovered()
			}
			err := h.s.RunNow(tt.job)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("RunNow = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				h.expectNoExec()
				return
			}
			want := execCall{job: tt.job, policy: tt.wantPolicy, trigger: agentpb.Trigger_TRIGGER_MANUAL, at: start, resolvedFrom: true}
			if got := h.expectExec(); got != want {
				t.Fatalf("run = %+v, want %+v", got, want)
			}
		})
	}
}

func TestNewJobUsesCachedDefault(t *testing.T) {
	start := utc(2026, 12, 8, 10, 0, 30)
	fire := utc(2026, 12, 8, 10, 5, 0)
	cached := func(assignments map[string]string) *agentpb.EffectivePolicy {
		p := cronPolicy("*/5 * * * *")
		p.Assignments = assignments
		return p
	}
	tests := []struct {
		name       string
		cached     *agentpb.EffectivePolicy // nil: no cache file
		wantPolicy string                   // "": not scheduled
	}{
		{name: "new job gets the cached default", cached: cached(map[string]string{"shop": "default"}), wantPolicy: "default"},
		{name: "assignment to a policy missing from the cache", cached: cached(map[string]string{"fresh": "gone"})},
		{name: "no cache yet", cached: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cache := &PolicyCache{Dir: t.TempDir(), Key: [32]byte{7}}
			if tt.cached != nil {
				if err := cache.Save(tt.cached); err != nil {
					t.Fatal(err)
				}
			}
			h := newSchedHarness(t, start, nil, "fresh")
			h.s.Policy = func() *agentpb.EffectivePolicy {
				p, err := cache.Load() // no hub: the cache is all there is
				if err != nil {
					return nil
				}
				return p
			}
			h.start()
			if tt.wantPolicy == "" {
				h.clock.waitPending(t, start.Add(h.s.Interval), 1) // the first pass is done
				h.expectNoExec()
				h.clock.Set(fire)
				h.expectNoExec()
				return
			}
			got := h.fireAt(fire, 1)[0]
			want := execCall{job: "fresh", policy: tt.wantPolicy, trigger: agentpb.Trigger_TRIGGER_SCHEDULE, at: fire, resolvedFrom: true}
			if got != want {
				t.Fatalf("run = %+v, want %+v", got, want)
			}
		})
	}
}

func TestSchedulerRediscovery(t *testing.T) {
	start := utc(2026, 12, 8, 10, 0, 30)
	type event struct {
		at   time.Time
		jobs []string // runs expected at at, sorted; nil: none
	}
	tests := []struct {
		name   string
		first  *agentpb.EffectivePolicy
		second func(h *schedHarness)
		events []event
	}{
		{name: "vanished job stops", first: cronPolicy("*/5 * * * *"),
			second: func(h *schedHarness) { h.setJobs() },
			events: []event{{at: utc(2026, 12, 8, 10, 5, 0)}}},
		{name: "new job starts", first: cronPolicy("*/5 * * * *"),
			second: func(h *schedHarness) { h.setJobs("shop", "blog") },
			events: []event{{at: utc(2026, 12, 8, 10, 5, 0), jobs: []string{"blog", "shop"}}}},
		{name: "schedule change reschedules", first: cronPolicy("*/5 * * * *"),
			second: func(h *schedHarness) { h.setPolicy(cronPolicy("0 11 * * *")) },
			events: []event{{at: utc(2026, 12, 8, 10, 5, 0)}, {at: utc(2026, 12, 8, 11, 0, 0), jobs: []string{"shop"}}}},
		{name: "time zone change reschedules", first: cronPolicyTZ("0 12 * * *", "UTC"),
			second: func(h *schedHarness) { h.setPolicy(cronPolicyTZ("0 12 * * *", "Europe/Berlin")) },
			events: []event{{at: utc(2026, 12, 8, 11, 0, 0), jobs: []string{"shop"}}, {at: utc(2026, 12, 8, 12, 0, 0)}}},
		{name: "policy gone stops", first: cronPolicy("*/5 * * * *"),
			second: func(h *schedHarness) { h.setPolicy(nil) },
			events: []event{{at: utc(2026, 12, 8, 10, 5, 0)}}},
		{name: "discover error keeps schedules", first: cronPolicy("*/5 * * * *"),
			second: func(h *schedHarness) { h.setDiscoverErr(errors.New("daemon down")) },
			events: []event{{at: utc(2026, 12, 8, 10, 5, 0), jobs: []string{"shop"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newSchedHarness(t, start, tt.first, "shop")
			h.s.Interval = time.Minute
			h.start()
			h.clock.waitPending(t, start.Add(time.Minute), 1)
			tt.second(h)
			h.clock.Set(start.Add(time.Minute))
			h.clock.waitPending(t, start.Add(2*time.Minute), 1) // the second pass is done
			for _, ev := range tt.events {
				if len(ev.jobs) == 0 {
					h.clock.Set(ev.at)
					h.expectNoExec()
					continue
				}
				var got []string
				for _, c := range h.fireAt(ev.at, len(ev.jobs)) {
					got = append(got, c.job)
				}
				if !slices.Equal(got, ev.jobs) {
					t.Fatalf("runs at %s = %v, want %v", ev.at, got, ev.jobs)
				}
			}
			h.expectNoExec()
		})
	}
}

func TestSchedulerSnapshot(t *testing.T) {
	start := utc(2026, 12, 8, 10, 0, 30)
	orphan := discovery.Problem{Container: "x", Label: "hortix.job", Message: "invalid job name"}
	tests := []struct {
		name        string
		second      func(h *schedHarness)
		wantJobs    []string
		wantOrphans int
		wantNotify  bool
	}{
		{name: "a new discovery replaces it", wantNotify: true, wantJobs: []string{"blog", "shop"}, wantOrphans: 1,
			second: func(h *schedHarness) {
				h.setJobs("blog", "shop")
				h.mu.Lock()
				h.orphans = []discovery.Problem{orphan}
				h.mu.Unlock()
			}},
		{name: "a failed discovery keeps it", wantJobs: []string{"shop"},
			second: func(h *schedHarness) { h.setDiscoverErr(errors.New("daemon down")) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newSchedHarness(t, start, nil, "shop")
			h.s.Interval = time.Minute
			if jobs, orphans := h.s.Snapshot(); len(jobs) != 0 || len(orphans) != 0 {
				t.Fatalf("snapshot before Run = %v %v", jobs, orphans)
			}
			h.start()
			if first := h.waitDiscovered(); len(first) != 1 || first[0].Name != "shop" {
				t.Fatalf("OnDiscover jobs = %v", first)
			}
			jobs, _ := h.s.Snapshot()
			jobs[0].Name = "mutated" // the snapshot is a copy
			tt.second(h)
			h.clock.waitPending(t, start.Add(time.Minute), 1)
			h.clock.Set(start.Add(time.Minute))
			h.clock.waitPending(t, start.Add(2*time.Minute), 1)
			select {
			case got := <-h.discovered:
				if !tt.wantNotify {
					t.Fatalf("OnDiscover called after a failed discovery: %v", got)
				}
			default:
				if tt.wantNotify {
					t.Fatal("OnDiscover not called")
				}
			}
			jobs, orphans := h.s.Snapshot()
			var names []string
			for _, j := range jobs {
				names = append(names, j.Name)
			}
			if !slices.Equal(names, tt.wantJobs) || len(orphans) != tt.wantOrphans {
				t.Fatalf("snapshot = %v / %v, want %v / %d orphans", names, orphans, tt.wantJobs, tt.wantOrphans)
			}
		})
	}
}

func TestSchedulerRunsAreConcurrent(t *testing.T) {
	tests := []struct {
		name string
		jobs []string
	}{
		{name: "one job keeps firing while its run blocks", jobs: []string{"shop"}},
		{name: "jobs do not wait for each other", jobs: []string{"blog", "shop"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start := utc(2026, 12, 8, 10, 0, 30)
			h := newSchedHarness(t, start, cronPolicy("*/5 * * * *"), tt.jobs...)
			h.block = make(chan struct{})
			h.start()
			h.fireAt(utc(2026, 12, 8, 10, 5, 0), len(tt.jobs))
			// Every run still blocks; the next firing happens anyway. The
			// Executor's job lock turns an overlap into SKIPPED_BUSY.
			h.fireAt(utc(2026, 12, 8, 10, 10, 0), len(tt.jobs))

			h.cancel()
			select {
			case err := <-h.done:
				t.Fatalf("Run returned %v while runs were still going", err)
			case <-time.After(20 * time.Millisecond):
			}
			close(h.block)
			select {
			case err := <-h.done:
				h.done <- err // for the cleanup check
			case <-time.After(waitTimeout):
				t.Fatal("Run did not return after the runs finished")
			}
		})
	}
}

// TestSchedulerExecGetsResolvingSnapshot: Exec receives the very policy
// snapshot its PolicySpec was resolved from, so a policy swap between
// resolving and running cannot pair the spec with another policy's targets.
func TestSchedulerExecGetsResolvingSnapshot(t *testing.T) {
	start := utc(2026, 12, 8, 10, 0, 30)
	fire := utc(2026, 12, 8, 10, 5, 0)
	tests := []struct {
		name    string
		trigger agentpb.Trigger
	}{
		{name: "scheduled firing", trigger: agentpb.Trigger_TRIGGER_SCHEDULE},
		{name: "run now", trigger: agentpb.Trigger_TRIGGER_MANUAL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newSchedHarness(t, start, nil, "shop")
			var mu sync.Mutex
			reads := 0
			// Every read is a new snapshot, as after a hub push.
			h.s.Policy = func() *agentpb.EffectivePolicy {
				mu.Lock()
				defer mu.Unlock()
				reads++
				p := cronPolicy("*/5 * * * *")
				p.Revision = fmt.Sprintf("rev-%d", reads)
				return p
			}
			h.start()
			var got execCall
			if tt.trigger == agentpb.Trigger_TRIGGER_MANUAL {
				h.waitDiscovered()
				if err := h.s.RunNow("shop"); err != nil {
					t.Fatal(err)
				}
				got = h.expectExec()
			} else {
				got = h.fireAt(fire, 1)[0]
			}
			if got.trigger != tt.trigger || got.policy != "default" {
				t.Fatalf("run = %+v", got)
			}
			if !got.resolvedFrom {
				t.Fatalf("Exec got policy snapshot %s, which the spec was not resolved from", got.revision)
			}
		})
	}
}
