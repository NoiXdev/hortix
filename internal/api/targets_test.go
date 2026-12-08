package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/config"
)

// Secrets the tests write through the API.
const (
	newAccess = "AK-new-1d9c"
	newSecret = "SK-new-1d9c" //nolint:gosec // test fixture, not a credential
)

// newTargetBody is a valid create or update body for a target.
func newTargetBody(name string) map[string]any {
	return map[string]any{"name": name, "type": "s3", "s3": map[string]any{
		"endpoint": "minio:9000", "region": "eu-1", "bucket": "backups", "prefix": "hortix",
		"path_style": true, "access_key": newAccess, "secret_key": newSecret,
	}}
}

type idBody struct {
	ID string `json:"id"`
}

type targetResp struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	S3   struct {
		Endpoint     string `json:"endpoint"`
		Bucket       string `json:"bucket"`
		PathStyle    bool   `json:"path_style"`
		AccessKeySet bool   `json:"access_key_set"`
		SecretKeySet bool   `json:"secret_key_set"`
	} `json:"s3"`
	Managed       bool     `json:"managed"`
	ConfigRemoved bool     `json:"config_removed"`
	UsedBy        []string `json:"used_by"`
}

// managedFile is a config file with one target "main" and one default policy
// "nightly".
func managedFile() config.File {
	return config.File{
		Path: "/etc/hortix/hortix.yml",
		Targets: []config.Target{{ID: "main", Name: "Main", Type: "s3", S3: &config.S3{
			Endpoint: "minio:9000", Bucket: "backups", AccessKey: "file-ak", SecretKey: "file-sk",
		}}},
		Policies: []config.Policy{{ID: "nightly", Name: "Nightly", Schedule: "0 3 * * *", Default: true,
			Targets: []string{"main"}, Retention: config.Retention{KeepDaily: 7}}},
	}
}

func TestTargetLifecycle(t *testing.T) {
	f := newFixture(t)
	adminC := f.adminCookie()

	w := f.do(request{method: http.MethodPost, path: "/api/v1/targets", body: newTargetBody("offsite"), cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	id := decode[idBody](t, w).ID
	if id == "" {
		t.Fatalf("create returned no id: %s", w.Body)
	}
	if got := f.waitPush(); got != "all" {
		t.Errorf("push after create = %q", got)
	}

	w = f.do(request{method: http.MethodGet, path: "/api/v1/targets/" + id, cookie: adminC})
	got := decode[targetResp](t, w)
	if w.Code != http.StatusOK || got.Name != "offsite" || got.Type != "s3" || got.S3.Endpoint != "minio:9000" ||
		!got.S3.PathStyle || !got.S3.AccessKeySet || !got.S3.SecretKeySet || got.Managed || len(got.UsedBy) != 0 {
		t.Fatalf("get after create = %d %+v", w.Code, got)
	}

	renamed := newTargetBody("offsite-2")
	renamed["s3"].(map[string]any)["access_key"] = ""
	delete(renamed["s3"].(map[string]any), "secret_key")
	w = f.do(request{method: http.MethodPut, path: "/api/v1/targets/" + id, body: renamed, cookie: adminC})
	if w.Code != http.StatusNoContent {
		t.Fatalf("rename: %d %s", w.Code, w.Body)
	}
	f.waitPush()
	got = decode[targetResp](t, f.do(request{method: http.MethodGet, path: "/api/v1/targets/" + id, cookie: adminC}))
	if got.Name != "offsite-2" || !got.S3.AccessKeySet || !got.S3.SecretKeySet {
		t.Fatalf("after rename = %+v, want the new name and kept secrets", got)
	}

	w = f.do(request{method: http.MethodPost, path: "/api/v1/targets/" + id + "/duplicate", body: map[string]any{"name": "copy"}, cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("duplicate: %d %s", w.Code, w.Body)
	}
	copyID := decode[idBody](t, w).ID
	f.waitPush()
	cp := decode[targetResp](t, f.do(request{method: http.MethodGet, path: "/api/v1/targets/" + copyID, cookie: adminC}))
	if copyID == id || cp.Name != "copy" || !cp.S3.SecretKeySet || cp.S3.Bucket != "backups" {
		t.Fatalf("copy = %+v (id %s, source %s)", cp, copyID, id)
	}

	for _, gone := range []string{id, copyID} {
		w = f.do(request{method: http.MethodDelete, path: "/api/v1/targets/" + gone, cookie: adminC})
		if w.Code != http.StatusNoContent {
			t.Fatalf("delete %s: %d %s", gone, w.Code, w.Body)
		}
		f.waitPush()
		wantProblem(t, f.do(request{method: http.MethodGet, path: "/api/v1/targets/" + gone, cookie: adminC}), http.StatusNotFound, "")
	}

	for _, action := range []string{"target.create", "target.update", "target.duplicate", "target.delete"} {
		rows := f.auditRows(action)
		if len(rows) == 0 || !strings.HasPrefix(rows[0], "admin "+action+" ") {
			t.Errorf("audit rows for %s = %q", action, rows)
		}
	}
	list := decode[struct {
		Targets []targetResp `json:"targets"`
	}](t, f.do(request{method: http.MethodGet, path: "/api/v1/targets", cookie: adminC}))
	if len(list.Targets) != 0 {
		t.Errorf("targets after deletes = %+v", list.Targets)
	}
}

func TestTargetSecretWriteOnly(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	adminC := f.adminCookie()
	secrets := []string{targetAccess, targetSecret, newAccess, newSecret}

	tests := []struct {
		name string
		req  request
		code int
	}{
		{"create", request{method: http.MethodPost, path: "/api/v1/targets", body: newTargetBody("fresh")}, http.StatusCreated},
		{"update", request{method: http.MethodPut, path: "/api/v1/targets/" + s.target.ID, body: newTargetBody("s3")}, http.StatusNoContent},
		{"invalid type", request{method: http.MethodPost, path: "/api/v1/targets", body: map[string]any{
			"name": "bad", "type": "rsync", "s3": map[string]any{"access_key": newAccess, "secret_key": newSecret}}}, http.StatusUnprocessableEntity},
		{"unknown field", request{method: http.MethodPost, path: "/api/v1/targets", body: map[string]any{
			"name": "bad", "type": "s3", "password": newSecret}}, http.StatusUnprocessableEntity},
		{"wrong shape", request{method: http.MethodPost, path: "/api/v1/targets", body: map[string]any{
			"name": "bad", "type": "s3", "s3": map[string]any{"secret_key": 12345, "access_key": newAccess}}}, http.StatusUnprocessableEntity},
		{"get", request{method: http.MethodGet, path: "/api/v1/targets/" + s.target.ID}, http.StatusOK},
		{"list", request{method: http.MethodGet, path: "/api/v1/targets"}, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.req.cookie = adminC
			w := f.do(tt.req)
			if w.Code != tt.code {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.code, w.Body)
			}
			for _, secret := range secrets {
				if strings.Contains(w.Body.String(), secret) {
					t.Errorf("response holds %q: %s", secret, w.Body)
				}
			}
			if strings.Contains(w.Body.String(), `"access_key"`) || strings.Contains(w.Body.String(), `"secret_key"`) {
				t.Errorf("response has a secret field: %s", w.Body)
			}
		})
	}
	for _, e := range f.auditRows("target.create") {
		for _, secret := range secrets {
			if strings.Contains(e, secret) {
				t.Errorf("audit row %q holds a secret", e)
			}
		}
	}
	if logs := f.logs.String(); slices.ContainsFunc(secrets, func(s string) bool { return strings.Contains(logs, s) }) {
		t.Errorf("logs hold a secret: %s", logs)
	}
	got := decode[targetResp](t, f.do(request{method: http.MethodGet, path: "/api/v1/targets/" + s.target.ID, cookie: adminC}))
	if !got.S3.AccessKeySet || !got.S3.SecretKeySet || len(got.UsedBy) != 1 || got.UsedBy[0] != "nightly" {
		t.Errorf("target = %+v, want secrets set and used by nightly", got)
	}
}

func TestDeleteInUseListsRefs(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	adminC := f.adminCookie()
	tests := []struct {
		name, path string
		refs       []string
	}{
		{"target used by a policy", "/api/v1/targets/" + s.target.ID, []string{"nightly"}},
		{"default policy", "/api/v1/policies/" + s.policy.ID, []string{"default"}},
		{"credential used by a job", "/api/v1/credentials/dbcred", []string{"web/shop"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(request{method: http.MethodDelete, path: tt.path, cookie: adminC})
			wantProblem(t, w, http.StatusConflict, "in use")
			body := decode[struct {
				Refs []string `json:"refs"`
			}](t, w)
			if !slices.Equal(body.Refs, tt.refs) {
				t.Errorf("refs = %q, want %q", body.Refs, tt.refs)
			}
		})
	}
	if rows := f.auditRows("target.delete"); len(rows) != 0 {
		t.Errorf("refused delete wrote audit rows %q", rows)
	}
}

func TestManagedTarget409(t *testing.T) {
	f := newFixture(t)
	if _, err := f.cat.Reconcile(t.Context(), managedFile()); err != nil {
		t.Fatal(err)
	}
	adminC := f.adminCookie()
	const detail = "managed by config file /etc/hortix/hortix.yml"

	tg := decode[targetResp](t, f.do(request{method: http.MethodGet, path: "/api/v1/targets/main", cookie: adminC}))
	if !tg.Managed || tg.Name != "Main" {
		t.Fatalf("managed target = %+v", tg)
	}
	wantProblem(t, f.do(request{method: http.MethodPut, path: "/api/v1/targets/main", body: newTargetBody("renamed"), cookie: adminC}), http.StatusConflict, detail)
	wantProblem(t, f.do(request{method: http.MethodDelete, path: "/api/v1/targets/main", cookie: adminC}), http.StatusConflict, detail)

	w := f.do(request{method: http.MethodPost, path: "/api/v1/targets/main/duplicate", body: map[string]any{"name": "Main copy"}, cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("duplicate managed: %d %s", w.Code, w.Body)
	}
	cp := decode[targetResp](t, f.do(request{method: http.MethodGet, path: "/api/v1/targets/" + decode[idBody](t, w).ID, cookie: adminC}))
	if cp.Managed || cp.Name != "Main copy" {
		t.Errorf("copy = %+v, want an API-owned target", cp)
	}
	wantProblem(t, f.do(request{method: http.MethodGet, path: "/api/v1/targets/ghost", cookie: adminC}), http.StatusNotFound, "")
	wantProblem(t, f.do(request{method: http.MethodDelete, path: "/api/v1/targets/ghost", cookie: adminC}), http.StatusNotFound, "")
}
