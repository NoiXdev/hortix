package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const (
	sftpKey     = "PK-sftp-4b2e" //nolint:gosec // test fixture, not a credential
	sftpHostKey = "SHA256:uNiVztksCsDhcc0u9e8BujQXVUpKZIDTMczCvj3tD2s"
)

func newSFTPTargetBody(name string) map[string]any {
	return map[string]any{"name": name, "type": "sftp", "sftp": map[string]any{
		"host": "backup.example.com", "port": 23, "user": "u123", "path": "/backups",
		"host_key": sftpHostKey, "private_key": sftpKey,
	}}
}

type sftpTargetResp struct {
	Type string           `json:"type"`
	S3   *json.RawMessage `json:"s3"`
	SFTP *struct {
		Host          string `json:"host"`
		Port          int    `json:"port"`
		User          string `json:"user"`
		Path          string `json:"path"`
		HostKey       string `json:"host_key"`
		PrivateKeySet bool   `json:"private_key_set"`
	} `json:"sftp"`
}

func TestTargetAPISFTP(t *testing.T) {
	f := newFixture(t)
	adminC := f.adminCookie()

	w := f.do(request{method: http.MethodPost, path: "/api/v1/targets", body: newSFTPTargetBody("box"), cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	id := decode[idBody](t, w).ID
	f.waitPush()

	get := func() (sftpTargetResp, string) {
		t.Helper()
		w := f.do(request{method: http.MethodGet, path: "/api/v1/targets/" + id, cookie: adminC})
		if w.Code != http.StatusOK {
			t.Fatalf("get: %d %s", w.Code, w.Body)
		}
		return decode[sftpTargetResp](t, w), w.Body.String()
	}
	got, raw := get()
	if got.Type != "sftp" || got.SFTP == nil || got.SFTP.Host != "backup.example.com" || got.SFTP.Port != 23 ||
		got.SFTP.User != "u123" || got.SFTP.Path != "/backups" || got.SFTP.HostKey != sftpHostKey || !got.SFTP.PrivateKeySet {
		t.Fatalf("get = %+v", got)
	}
	if !strings.Contains(raw, `"s3":null`) {
		t.Fatalf("view = %s, want s3 null", raw)
	}

	// An S3 target shows its S3 block and a null sftp.
	w = f.do(request{method: http.MethodPost, path: "/api/v1/targets", body: newTargetBody("s3"), cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("create s3: %d %s", w.Code, w.Body)
	}
	f.waitPush()
	s3ID := decode[idBody](t, w).ID
	s3Raw := f.do(request{method: http.MethodGet, path: "/api/v1/targets/" + s3ID, cookie: adminC}).Body.String()
	if !strings.Contains(s3Raw, `"sftp":null`) || strings.Contains(s3Raw, `"s3":null`) {
		t.Fatalf("s3 view = %s, want sftp null", s3Raw)
	}

	// An update without the key keeps it.
	upd := newSFTPTargetBody("box-2")
	delete(upd["sftp"].(map[string]any), "private_key")
	if w := f.do(request{method: http.MethodPut, path: "/api/v1/targets/" + id, body: upd, cookie: adminC}); w.Code != http.StatusNoContent {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	f.waitPush()
	if got, _ := get(); got.SFTP == nil || !got.SFTP.PrivateKeySet {
		t.Fatalf("after update = %+v, want the key kept", got)
	}

	// The type cannot change; the error names the field.
	wantProblem(t, f.do(request{method: http.MethodPut, path: "/api/v1/targets/" + id, body: newTargetBody("box-2"), cookie: adminC}),
		http.StatusUnprocessableEntity, "type: cannot change")

	// An omitted type keeps the current one.
	noType := newSFTPTargetBody("box-3")
	delete(noType, "type")
	delete(noType["sftp"].(map[string]any), "private_key")
	if w := f.do(request{method: http.MethodPut, path: "/api/v1/targets/" + id, body: noType, cookie: adminC}); w.Code != http.StatusNoContent {
		t.Fatalf("update without type: %d %s", w.Code, w.Body)
	}
	f.waitPush()
	if got, _ := get(); got.Type != "sftp" || got.SFTP == nil || !got.SFTP.PrivateKeySet {
		t.Fatalf("after update without type = %+v, want sftp kept", got)
	}

	// A bad fingerprint is a field error.
	bad := newSFTPTargetBody("bad")
	bad["sftp"].(map[string]any)["host_key"] = "MD5:16:27"
	w = f.do(request{method: http.MethodPost, path: "/api/v1/targets", body: bad, cookie: adminC})
	wantProblem(t, w, http.StatusUnprocessableEntity, "")
	if !strings.Contains(w.Body.String(), "sftp.host_key") {
		t.Fatalf("bad fingerprint = %s, want an sftp.host_key error", w.Body)
	}

	list := f.do(request{method: http.MethodGet, path: "/api/v1/targets", cookie: adminC}).Body.String()
	for _, body := range []string{raw, list, w.Body.String()} {
		if strings.Contains(body, sftpKey) || strings.Contains(body, `"private_key"`) {
			t.Errorf("response carries the key: %s", body)
		}
	}
	for _, action := range []string{"target.create", "target.update"} {
		for _, row := range f.auditRows(action) {
			if strings.Contains(row, sftpKey) {
				t.Errorf("audit row %q holds the key", row)
			}
		}
	}
	if strings.Contains(f.logs.String(), sftpKey) {
		t.Errorf("logs hold the key: %s", f.logs.String())
	}
}
