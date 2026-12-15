package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/restores"
	"github.com/noixdev/hortix/internal/runs"
)

var (
	restoreSource = uuid.MustParse("11111111-1111-4111-8111-111111111111")
	restoreTarget = uuid.MustParse("22222222-2222-4222-8222-222222222222")
)

// restoreManifest is the manifest a seeded restore knows.
const restoreManifest = `{"format":1,"job":"shop","entries":[
	{"kind":"db","service":"db","name":"shop","path":"db/db/shop.sql","sha256":"aa","size":42},
	{"kind":"volume","service":"app","name":"uploads","path":"volumes/app/uploads","sha256":"bb","size":7}]}`

// plannedRestore returns a planned restore of job shop with a manifest.
func plannedRestore() restores.Restore {
	return restores.Restore{
		ID: uuid.New(), SourceAgentID: restoreSource, Job: "shop", TargetID: "s3-main",
		ArchiveKey: restoreSource.String() + "/shop/shop-20261208T100000Z.tar.zst.age", TargetAgentID: restoreTarget,
		Selection: restores.Selection{Paths: []string{"db/db/shop.sql"}}, State: restores.StatePlanned,
		Plan:         &restores.Plan{Lines: []string{"restore db/db/shop.sql"}, Stop: []string{"shop-db-1"}, Unmapped: []string{}},
		ManifestJSON: []byte(restoreManifest), CreatedBy: "admin", CreatedAt: t0,
		Steps: []restores.Step{{Stage: "download", At: t0.Add(time.Second)}},
	}
}

// planBody is a valid plan-restore body.
func planBody() map[string]any {
	return map[string]any{
		"source_agent": restoreSource.String(), "job": "shop", "archive_key": restoreSource.String() + "/shop/a.tar.zst.age",
		"target_id": "s3-main", "target_agent": restoreTarget.String(),
		"selection": map[string]any{"all": true},
	}
}

func TestRestoreRoles(t *testing.T) {
	f := newFixture(t)
	admin, viewer := f.adminCookie(), f.viewerCookie()
	r := plannedRestore()
	f.rest.put(r)
	archives := "/api/v1/jobs/" + restoreTarget.String() + "/shop/archives"
	start := map[string]any{"confirm": "shop"}
	tests := []struct {
		method, path string
		body         any
		viewer       int
		admin        int
	}{
		{http.MethodGet, archives, nil, http.StatusOK, http.StatusOK},
		{http.MethodGet, "/api/v1/restores/" + r.ID.String(), nil, http.StatusOK, http.StatusOK},
		{http.MethodGet, "/api/v1/restores", nil, http.StatusOK, http.StatusOK},
		{http.MethodPost, "/api/v1/restores", planBody(), http.StatusForbidden, http.StatusAccepted},
		{http.MethodPost, "/api/v1/restores/" + r.ID.String() + "/start", start, http.StatusForbidden, http.StatusAccepted},
	}
	for _, tc := range tests {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			if w := f.do(request{method: tc.method, path: tc.path, body: tc.body, cookie: viewer}); w.Code != tc.viewer {
				t.Errorf("viewer: status %d, want %d: %s", w.Code, tc.viewer, w.Body)
			}
			if w := f.do(request{method: tc.method, path: tc.path, body: tc.body, cookie: admin}); w.Code != tc.admin {
				t.Errorf("admin: status %d, want %d: %s", w.Code, tc.admin, w.Body)
			}
			if w := f.do(request{method: tc.method, path: tc.path, body: tc.body}); w.Code != http.StatusUnauthorized {
				t.Errorf("anonymous: status %d, want 401", w.Code)
			}
		})
	}
	plans, starts := f.rest.calls()
	if len(plans) != 1 || len(starts) != 1 {
		t.Errorf("service calls: %d plans, %d starts; want one each (the admin's)", len(plans), len(starts))
	}
}

func TestPlanRestore(t *testing.T) {
	f := newFixture(t)
	admin := f.adminCookie()
	body := planBody()
	body["selection"] = map[string]any{"paths": []string{"db/db/shop.sql"}, "include_globals": true}
	body["allow_unverified"] = true
	w := f.do(request{method: http.MethodPost, path: "/api/v1/restores", body: body, cookie: admin})
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	got := decode[struct{ ID string }](t, w)
	plans, _ := f.rest.calls()
	if len(plans) != 1 {
		t.Fatalf("plans = %d, want 1", len(plans))
	}
	want := restores.PlanRequest{
		SourceAgentID: restoreSource, Job: "shop", ArchiveKey: restoreSource.String() + "/shop/a.tar.zst.age",
		TargetID: "s3-main", TargetAgentID: restoreTarget, By: "admin", AllowUnverified: true,
		Selection: restores.Selection{Paths: []string{"db/db/shop.sql"}, IncludeGlobals: true},
	}
	if !reflect.DeepEqual(plans[0], want) {
		t.Errorf("plan request = %v, want %v", plans[0], want)
	}
	if _, err := f.rest.Get(t.Context(), uuid.MustParse(got.ID)); err != nil {
		t.Errorf("returned id %q is not the planned restore: %v", got.ID, err)
	}
}

func TestPlanRestoreSelection(t *testing.T) {
	tests := []struct {
		name      string
		selection map[string]any
	}{
		{"neither", map[string]any{}},
		{"neither, empty paths", map[string]any{"all": false, "paths": []string{}}},
		{"both", map[string]any{"all": true, "paths": []string{"db/db/shop.sql"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			body := planBody()
			body["selection"] = tc.selection
			w := f.do(request{method: http.MethodPost, path: "/api/v1/restores", body: body, cookie: f.adminCookie()})
			wantFieldProblem(t, w, "selection", "")
			if plans, _ := f.rest.calls(); len(plans) != 0 {
				t.Errorf("Plan called %d times for an invalid selection", len(plans))
			}
		})
	}
}

// wantFieldProblem asserts a 422 whose error names the request field; an
// empty detail is not checked.
func wantFieldProblem(t *testing.T, w *httptest.ResponseRecorder, field, detail string) {
	t.Helper()
	res := w.Result()
	if res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", res.StatusCode)
	}
	var p problem
	if err := json.NewDecoder(res.Body).Decode(&p); err != nil {
		t.Fatal(err)
	}
	if detail != "" && p.Detail != detail {
		t.Errorf("detail = %q, want %q", p.Detail, detail)
	}
	if len(p.Errors) != 1 || p.Errors[0].Location != "body."+field {
		t.Errorf("errors = %+v, want one on body.%s", p.Errors, field)
	}
	if detail != "" && len(p.Errors) == 1 && p.Errors[0].Message != detail {
		t.Errorf("error message = %q, want %q", p.Errors[0].Message, detail)
	}
}

func TestStartRestoreConfirm(t *testing.T) {
	f := newFixture(t)
	r := plannedRestore()
	f.rest.put(r)
	w := f.do(request{method: http.MethodPost, path: "/api/v1/restores/" + r.ID.String() + "/start",
		body: map[string]any{"confirm": "Shop"}, cookie: f.adminCookie()})
	wantFieldProblem(t, w, "confirm", "type the job name to confirm")
	if _, starts := f.rest.calls(); len(starts) != 0 {
		t.Errorf("Start called on a confirm mismatch: %v", starts)
	}
}

func TestRestoreErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		detail string
		field  string // a 422 names it
	}{
		{"agent offline", restores.ErrAgentOffline, 409, "agent offline", ""},
		{"busy", restores.ErrBusy, 409, "a restore of this job is already active", ""},
		{"job running", restores.ErrJobRunning, 409, "the job is running", ""},
		{"no policy", restores.ErrNoPolicy, 409, "no policy applies to the job", ""},
		{"not ready", restores.ErrNotReady, 409, "the restore is not ready to start", ""},
		{"target gone", restores.ErrTargetGone, 409, "the archive's storage target no longer exists", ""},
		{"key required", restores.ErrKeyRequired, 422, "the hub does not keep its private key; upload the key file", "key"},
		{"bad key", restores.ErrBadKey, 422, "the key could not be read", "key"},
		{"wrong key", restores.ErrWrongKey, 422, "the key does not open this archive", "key"},
		{"target unreadable", restores.ErrTargetUnreadable, 409, "the archive could not be read from its storage target", ""},
		{"not found", restores.ErrNotFound, 404, "restore not found", ""},
		{"invalid target agent", &restores.InvalidError{Field: "target_agent", Detail: "the host is revoked"}, 422, "the host is revoked", "target_agent"},
		{"invalid job", &restores.InvalidError{Field: "job", Detail: "the job is no longer on the host"}, 422, "the job is no longer on the host", "job"},
	}
	for _, tc := range tests {
		for _, op := range []string{"plan", "start"} {
			t.Run(tc.name+"/"+op, func(t *testing.T) {
				f := newFixture(t)
				r := plannedRestore()
				f.rest.put(r)
				req := request{method: http.MethodPost, path: "/api/v1/restores", body: planBody(), cookie: f.adminCookie()}
				if op == "plan" {
					f.rest.setErrs(tc.err, nil)
				} else {
					f.rest.setErrs(nil, tc.err)
					req.path, req.body = "/api/v1/restores/"+r.ID.String()+"/start", map[string]any{"confirm": "shop"}
				}
				w := f.do(req)
				if tc.field != "" {
					wantFieldProblem(t, w, tc.field, tc.detail)
				} else {
					wantProblem(t, w, tc.status, tc.detail)
				}
				if got := f.auditRows("restore.start"); len(got) != 0 {
					t.Errorf("audit rows after a refused request: %v", got)
				}
			})
		}
	}
}

func TestStartRestoreAudit(t *testing.T) {
	tests := []struct {
		name      string
		selection restores.Selection
		want      string
	}{
		{"all", restores.Selection{All: true}, `"selection":"all"`},
		{"paths", restores.Selection{Paths: []string{"a", "b"}}, `"selection":2`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			r := plannedRestore()
			r.Selection = tc.selection
			f.rest.put(r)
			w := f.do(request{method: http.MethodPost, path: "/api/v1/restores/" + r.ID.String() + "/start",
				body: map[string]any{"confirm": "shop"}, cookie: f.adminCookie()})
			if w.Code != http.StatusAccepted {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			if v := decode[struct{ ID, State string }](t, w); v.ID != r.ID.String() || v.State != "running" {
				t.Errorf("response = %+v, want the running restore", v)
			}
			rows := f.auditRows("restore.start")
			want := "admin restore.start " + restoreTarget.String() + "/shop " +
				`{"restore_id":"` + r.ID.String() + `","archive_key":"` + r.ArchiveKey +
				`","source_agent_id":"` + restoreSource.String() + `",` + tc.want + `}`
			if len(rows) != 1 || rows[0] != want {
				t.Errorf("audit rows = %q, want [%q]", rows, want)
			}
		})
	}
}

func TestListArchives(t *testing.T) {
	f := newFixture(t)
	f.rest.keyKept = false
	f.rest.listing = restores.Listing{
		Archives: []restores.Archive{
			{Key: "k1", TargetID: "s3-main", TargetName: "Main", Name: "a1", Kind: restores.KindBackup,
				CreatedAt: t0, SizeBytes: 10, RunID: "run-1", HasManifest: true, Verified: true},
			{Key: "k2", TargetID: "s3-main", TargetName: "Main", Name: "a2", Kind: restores.KindPreRestore, CreatedAt: t0},
		},
		TargetErrors: []restores.TargetError{{TargetID: "s3-old", TargetName: "Old", Error: "list: timeout"}},
	}
	w := f.do(request{method: http.MethodGet, path: "/api/v1/jobs/" + restoreTarget.String() + "/shop/archives", cookie: f.viewerCookie()})
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	want := `{"archives":[` +
		`{"key":"k1","target_id":"s3-main","target_name":"Main","name":"a1","kind":"backup","created_at":"2026-12-08T10:00:00Z","size_bytes":10,"run_id":"run-1","has_manifest":true,"verified":true},` +
		`{"key":"k2","target_id":"s3-main","target_name":"Main","name":"a2","kind":"pre-restore","created_at":"2026-12-08T10:00:00Z","size_bytes":0,"run_id":null,"has_manifest":false,"verified":false}],` +
		`"target_errors":[{"target_id":"s3-old","target_name":"Old","error":"list: timeout"}],"hub_key_kept":false}`
	wantJSON(t, w.Body.Bytes(), want)
	if want := (runs.JobKey{AgentID: restoreTarget, Job: "shop"}); f.rest.archived != want {
		t.Errorf("listed %v, want %v", f.rest.archived, want)
	}

	empty := newFixture(t)
	viewer := empty.viewerCookie()
	w = empty.do(request{method: http.MethodGet, path: "/api/v1/jobs/" + restoreTarget.String() + "/shop/archives", cookie: viewer})
	wantJSON(t, w.Body.Bytes(), `{"archives":[],"target_errors":[],"hub_key_kept":true}`)

	w = empty.do(request{method: http.MethodGet, path: "/api/v1/jobs/not-a-uuid/shop/archives", cookie: viewer})
	wantProblem(t, w, http.StatusNotFound, "job not found")
}

// wantJSON compares JSON documents, ignoring "$schema" and formatting.
func wantJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("decode %s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("decode want: %v", err)
	}
	if m, ok := g.(map[string]any); ok {
		delete(m, "$schema")
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("body = %s\nwant   %s", got, want)
	}
}

func TestGetRestore(t *testing.T) {
	f := newFixture(t)
	r := plannedRestore()
	f.rest.put(r)
	viewer := f.viewerCookie()
	w := f.do(request{method: http.MethodGet, path: "/api/v1/restores/" + r.ID.String(), cookie: viewer})
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	want := `{"id":"` + r.ID.String() + `","state":"planned","source_agent_id":"` + restoreSource.String() +
		`","job":"shop","archive_key":"` + r.ArchiveKey + `","target_id":"s3-main","target_agent_id":"` + restoreTarget.String() + `",` +
		`"selection":{"all":false,"paths":["db/db/shop.sql"],"include_globals":false},` +
		`"plan":{"lines":["restore db/db/shop.sql"],"stop":["shop-db-1"],"unmapped":[]},` +
		`"steps":[{"stage":"download","detail":"","at":"2026-12-08T10:00:01Z"}],` +
		`"error":"","safety_archive_key":"","left_stopped":false,"created_by":"admin","created_at":"2026-12-08T10:00:00Z",` +
		`"started_at":null,"finished_at":null,"hub_key_kept":true,` +
		`"entries":[{"kind":"db","service":"db","name":"shop","path":"db/db/shop.sql","size":42},` +
		`{"kind":"volume","service":"app","name":"uploads","path":"volumes/app/uploads","size":7}]}`
	wantJSON(t, w.Body.Bytes(), want)

	bare := restores.Restore{ID: uuid.New(), SourceAgentID: restoreSource, Job: "shop", TargetAgentID: restoreTarget,
		Selection: restores.Selection{All: true}, State: restores.StatePlanning, CreatedAt: t0}
	f.rest.put(bare)
	w = f.do(request{method: http.MethodGet, path: "/api/v1/restores/" + bare.ID.String(), cookie: viewer})
	got := decode[map[string]any](t, w)
	if got["plan"] != nil || !reflect.DeepEqual(got["entries"], []any{}) || !reflect.DeepEqual(got["steps"], []any{}) ||
		!reflect.DeepEqual(got["selection"], map[string]any{"all": true, "paths": []any{}, "include_globals": false}) {
		t.Errorf("bare restore: plan %v, entries %v, steps %v, selection %v; want null, [], [], all", got["plan"], got["entries"], got["steps"], got["selection"])
	}

	for _, id := range []string{uuid.NewString(), "not-a-uuid"} {
		w = f.do(request{method: http.MethodGet, path: "/api/v1/restores/" + id, cookie: viewer})
		wantProblem(t, w, http.StatusNotFound, "restore not found")
	}
}

func TestListRestores(t *testing.T) {
	f := newFixture(t)
	r := plannedRestore()
	r.State = restores.StateFinished
	f.rest.put(r)
	viewer := f.viewerCookie()
	w := f.do(request{method: http.MethodGet, path: "/api/v1/restores?agent=" + restoreTarget.String() + "&job=shop&limit=5", cookie: viewer})
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	got := decode[struct {
		Restores []map[string]any `json:"restores"`
	}](t, w)
	if len(got.Restores) != 1 || got.Restores[0]["id"] != r.ID.String() || got.Restores[0]["state"] != "finished" {
		t.Fatalf("restores = %v, want the finished restore", got.Restores)
	}
	if _, ok := got.Restores[0]["entries"]; ok {
		t.Errorf("a listed restore has entries: %v", got.Restores[0])
	}
	if want := (restores.ListFilter{AgentID: &restoreTarget, Job: "shop", Limit: 5}); !reflect.DeepEqual(f.rest.filter, want) {
		t.Errorf("filter = %+v, want %+v", f.rest.filter, want)
	}

	w = f.do(request{method: http.MethodGet, path: "/api/v1/restores", cookie: viewer})
	if want := (restores.ListFilter{Limit: 20}); w.Code != http.StatusOK || !reflect.DeepEqual(f.rest.filter, want) {
		t.Errorf("default: status %d, filter %+v; want 200, %+v", w.Code, f.rest.filter, want)
	}

	w = f.do(request{method: http.MethodGet, path: "/api/v1/restores?agent=nope", cookie: viewer})
	var p problem
	if err := json.NewDecoder(w.Result().Body).Decode(&p); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusUnprocessableEntity || len(p.Errors) != 1 || p.Errors[0].Location != "query.agent" {
		t.Errorf("bad agent: status %d, errors %+v; want 422 with one error on query.agent", w.Code, p.Errors)
	}

	for _, q := range []string{"agent=nope", "limit=0", "limit=101"} {
		w = f.do(request{method: http.MethodGet, path: "/api/v1/restores?" + q, cookie: viewer})
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Header().Get("Content-Type"), "problem") {
			t.Errorf("%s: status %d, want a 422 problem", q, w.Code)
		}
	}
}
