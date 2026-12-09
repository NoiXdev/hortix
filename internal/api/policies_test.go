package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

type policyResp struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Schedule   string   `json:"schedule"`
	TargetIDs  []string `json:"target_ids"`
	ChannelIDs []string `json:"channel_ids"`
	Retention  struct {
		KeepLast    int `json:"keep_last"`
		KeepDaily   int `json:"keep_daily"`
		KeepWeekly  int `json:"keep_weekly"`
		KeepMonthly int `json:"keep_monthly"`
	} `json:"retention"`
	Default       bool     `json:"default"`
	Managed       bool     `json:"managed"`
	ConfigRemoved bool     `json:"config_removed"`
	UsedBy        []string `json:"used_by"`
}

func newPolicyBody(name string, targets ...string) map[string]any {
	return map[string]any{"name": name, "schedule": "30 2 * * *", "target_ids": targets,
		"retention": map[string]any{"keep_last": 3, "keep_daily": 7}}
}

func (f *fixture) policies(t *testing.T, c *http.Cookie) []policyResp {
	t.Helper()
	return decode[struct {
		Policies []policyResp `json:"policies"`
	}](t, f.do(request{method: http.MethodGet, path: "/api/v1/policies", cookie: c})).Policies
}

func TestPolicyLifecycle(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	adminC := f.adminCookie()

	w := f.do(request{method: http.MethodPost, path: "/api/v1/policies", body: newPolicyBody("weekly", s.target.ID), cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	id := decode[idBody](t, w).ID
	f.waitPush()
	got := decode[policyResp](t, f.do(request{method: http.MethodGet, path: "/api/v1/policies/" + id, cookie: adminC}))
	if got.Name != "weekly" || got.Schedule != "30 2 * * *" || !slices.Equal(got.TargetIDs, []string{s.target.ID}) ||
		got.Retention.KeepLast != 3 || got.Retention.KeepDaily != 7 || got.Default || got.Managed {
		t.Fatalf("created = %+v", got)
	}

	upd := newPolicyBody("weekly-2", s.target.ID)
	upd["retention"] = map[string]any{"keep_weekly": 4}
	if w := f.do(request{method: http.MethodPut, path: "/api/v1/policies/" + id, body: upd, cookie: adminC}); w.Code != http.StatusNoContent {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	f.waitPush()
	w = f.do(request{method: http.MethodPost, path: "/api/v1/policies/" + id + "/duplicate", body: map[string]any{"name": "weekly-copy"}, cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("duplicate: %d %s", w.Code, w.Body)
	}
	copyID := decode[idBody](t, w).ID
	f.waitPush()
	cp := decode[policyResp](t, f.do(request{method: http.MethodGet, path: "/api/v1/policies/" + copyID, cookie: adminC}))
	if cp.Name != "weekly-copy" || cp.Retention.KeepWeekly != 4 || cp.Default || cp.Managed {
		t.Fatalf("copy = %+v", cp)
	}
	for _, gone := range []string{id, copyID} {
		if w := f.do(request{method: http.MethodDelete, path: "/api/v1/policies/" + gone, cookie: adminC}); w.Code != http.StatusNoContent {
			t.Fatalf("delete: %d %s", w.Code, w.Body)
		}
		f.waitPush()
	}
	wantProblem(t, f.do(request{method: http.MethodGet, path: "/api/v1/policies/" + id, cookie: adminC}), http.StatusNotFound, "")
	for _, action := range []string{"policy.create", "policy.update", "policy.duplicate", "policy.delete"} {
		if rows := f.auditRows(action); len(rows) == 0 || !strings.HasPrefix(rows[0], "admin "+action+" ") {
			t.Errorf("audit rows for %s = %q", action, rows)
		}
	}
}

func TestPolicyDefaultSwitch(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	adminC := f.adminCookie()
	w := f.do(request{method: http.MethodPost, path: "/api/v1/policies", body: newPolicyBody("second", s.target.ID), cookie: adminC})
	second := decode[idBody](t, w).ID
	f.waitPush()

	before := map[string]bool{}
	for _, p := range f.policies(t, adminC) {
		before[p.Name] = p.Default
	}
	if !before["nightly"] || before["second"] {
		t.Fatalf("defaults before = %v, want nightly only", before)
	}
	if w := f.do(request{method: http.MethodPost, path: "/api/v1/policies/" + second + "/default", cookie: adminC}); w.Code != http.StatusNoContent {
		t.Fatalf("set default: %d %s", w.Code, w.Body)
	}
	f.waitPush()
	after := map[string]bool{}
	for _, p := range f.policies(t, adminC) {
		after[p.Name] = p.Default
	}
	if after["nightly"] || !after["second"] {
		t.Fatalf("defaults after = %v, want second only", after)
	}
	if rows := f.auditRows("policy.set_default"); len(rows) != 1 || !strings.HasPrefix(rows[0], "admin policy.set_default "+second+" ") {
		t.Errorf("audit rows = %q", rows)
	}
	wantProblem(t, f.do(request{method: http.MethodPost, path: "/api/v1/policies/ghost/default", cookie: adminC}), http.StatusNotFound, "")
}

func TestManagedDefaultBlocksSwitch(t *testing.T) {
	f := newFixture(t)
	if _, err := f.cat.Reconcile(t.Context(), managedFile()); err != nil {
		t.Fatal(err)
	}
	adminC := f.adminCookie()
	w := f.do(request{method: http.MethodPost, path: "/api/v1/policies", body: newPolicyBody("mine", "main"), cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	mine := decode[idBody](t, w).ID
	f.waitPush()
	const detail = "managed by config file /etc/hortix/hortix.yml"
	wantProblem(t, f.do(request{method: http.MethodPost, path: "/api/v1/policies/" + mine + "/default", cookie: adminC}), http.StatusConflict, detail)
	wantProblem(t, f.do(request{method: http.MethodPut, path: "/api/v1/policies/nightly", body: newPolicyBody("x", "main"), cookie: adminC}), http.StatusConflict, detail)
	wantProblem(t, f.do(request{method: http.MethodDelete, path: "/api/v1/policies/nightly", cookie: adminC}), http.StatusConflict, detail)
	for _, p := range f.policies(t, adminC) {
		if p.Default != (p.ID == "nightly") {
			t.Errorf("policy %s default = %v after a refused switch", p.Name, p.Default)
		}
	}
	w = f.do(request{method: http.MethodPost, path: "/api/v1/policies/nightly/duplicate", body: map[string]any{"name": "Nightly copy"}, cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Errorf("duplicate managed policy: %d %s", w.Code, w.Body)
	}
}

func TestInvalidCron422(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	adminC := f.adminCookie()
	bad := newPolicyBody("broken", s.target.ID)
	bad["schedule"] = "every day at noon"
	w := f.do(request{method: http.MethodPost, path: "/api/v1/policies", body: bad, cookie: adminC})
	wantProblem(t, w, http.StatusUnprocessableEntity, "")
	if d := decode[problem](t, w).Detail; !strings.Contains(d, "schedule") {
		t.Errorf("detail = %q, want it to name the schedule", d)
	}
	wantProblem(t, f.do(request{method: http.MethodPut, path: "/api/v1/policies/" + s.policy.ID, body: bad, cookie: adminC}), http.StatusUnprocessableEntity, "")
	unknown := newPolicyBody("ghosts", "no-such-target")
	wantProblem(t, f.do(request{method: http.MethodPost, path: "/api/v1/policies", body: unknown, cookie: adminC}), http.StatusUnprocessableEntity, "")
	if n := len(f.auditRows("policy.create")); n != 0 {
		t.Errorf("refused creates wrote %d audit rows", n)
	}
}

func TestPolicyZeroRetentionSerialized(t *testing.T) {
	f := newFixture(t)
	c := f.adminCookie()
	w := f.do(request{method: http.MethodPost, path: "/api/v1/policies", cookie: c,
		body: map[string]any{"name": "minimal", "schedule": "0 3 * * *", "retention": map[string]any{"keep_last": 1}}})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: status %d: %s", w.Code, w.Body)
	}
	id := decode[idBody](t, w).ID
	w = f.do(request{method: http.MethodGet, path: "/api/v1/policies/" + id, cookie: c})
	got := decode[struct {
		Retention map[string]*int `json:"retention"`
	}](t, w).Retention
	for k, want := range map[string]int{"keep_last": 1, "keep_daily": 0, "keep_weekly": 0, "keep_monthly": 0} {
		if v, ok := got[k]; !ok || v == nil || *v != want {
			t.Errorf("retention.%s = %v (present %v), want %d: %s", k, v, ok, want, w.Body)
		}
	}
}
