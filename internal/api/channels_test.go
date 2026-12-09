package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/config"
)

// Secrets the channel tests write through the API or the config file.
const (
	smtpPassword  = "smtp-pw-3e8a"   //nolint:gosec // test fixture, not a credential
	signingSecret = "hook-ss-3e8a"   //nolint:gosec // test fixture, not a credential
	filePassword  = "file-smtp-3e8a" //nolint:gosec // test fixture, not a credential
)

func newEmailChannelBody(name string) map[string]any {
	return map[string]any{"name": name, "type": "email", "events": []string{"run_failed", "run_missed"},
		"email": map[string]any{
			"host": "smtp.example.com", "port": 587, "username": "hortix", "password": smtpPassword,
			"from": "hortix@example.com", "to": []string{"ops@example.com"},
		}}
}

func newWebhookChannelBody(name string) map[string]any {
	return map[string]any{"name": name, "type": "webhook", "language": "de",
		"webhook": map[string]any{"url": "https://hooks.example.com/x", "signing_secret": signingSecret}}
}

type channelResp struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Language string   `json:"language"`
	Events   []string `json:"events"`
	Email    *struct {
		Host        string   `json:"host"`
		Port        int      `json:"port"`
		Security    string   `json:"security"`
		Username    string   `json:"username"`
		From        string   `json:"from"`
		To          []string `json:"to"`
		PasswordSet bool     `json:"password_set"`
	} `json:"email"`
	Webhook *struct {
		URL              string `json:"url"`
		SigningSecretSet bool   `json:"signing_secret_set"`
	} `json:"webhook"`
	Managed       bool     `json:"managed"`
	ConfigRemoved bool     `json:"config_removed"`
	UsedBy        []string `json:"used_by"`
}

// channelFile is managedFile plus a managed e-mail channel "ops" that the
// nightly policy routes to.
func channelFile() config.File {
	f := managedFile()
	f.Notifications = []config.Channel{{ID: "ops", Name: "Ops", Type: "email", Email: &config.Email{
		Host: "smtp.example.com", Username: "hortix", Password: filePassword,
		From: "hortix@example.com", To: []string{"ops@example.com"},
	}}}
	f.Policies[0].Notifications = []string{"ops"}
	return f
}

// noPush fails when a policy push follows within a short wait.
func (f *fixture) noPush(after string) {
	f.t.Helper()
	select {
	case c := <-f.pusher.calls:
		f.t.Fatalf("push %q after %s; channel changes stay on the hub", c, after)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestChannelAPI(t *testing.T) {
	f := newFixture(t)
	if _, err := f.cat.Reconcile(t.Context(), channelFile()); err != nil {
		t.Fatal(err)
	}
	adminC, viewerC := f.adminCookie(), f.viewerCookie()
	secrets := []string{smtpPassword, signingSecret, filePassword}
	var bodies []string
	get := func(id string, c *http.Cookie) channelResp {
		t.Helper()
		w := f.do(request{method: http.MethodGet, path: "/api/v1/notifications/" + id, cookie: c})
		if w.Code != http.StatusOK {
			t.Fatalf("get %s: %d %s", id, w.Code, w.Body)
		}
		bodies = append(bodies, w.Body.String())
		return decode[channelResp](t, w)
	}

	// A viewer reads, but may not write.
	ops := get("ops", viewerC)
	if !ops.Managed || ops.Name != "Ops" || ops.Language != "en" || ops.Events == nil || len(ops.Events) != 0 ||
		ops.Webhook != nil || ops.Email == nil || ops.Email.Security != "starttls" || !ops.Email.PasswordSet ||
		!slices.Equal(ops.UsedBy, []string{"Nightly"}) {
		t.Fatalf("ops = %+v", ops)
	}
	w := f.do(request{method: http.MethodGet, path: "/api/v1/notifications", cookie: viewerC})
	if w.Code != http.StatusOK {
		t.Fatalf("viewer list: %d %s", w.Code, w.Body)
	}
	bodies = append(bodies, w.Body.String())
	wantProblem(t, f.do(request{method: http.MethodPost, path: "/api/v1/notifications", body: newEmailChannelBody("x"), cookie: viewerC}),
		http.StatusForbidden, "")

	// A managed channel is read-only, and the 409 names the file.
	const detail = "managed by config file /etc/hortix/hortix.yml"
	wantProblem(t, f.do(request{method: http.MethodPut, path: "/api/v1/notifications/ops", body: newEmailChannelBody("renamed"), cookie: adminC}),
		http.StatusConflict, detail)
	wantProblem(t, f.do(request{method: http.MethodDelete, path: "/api/v1/notifications/ops", cookie: adminC}), http.StatusConflict, detail)

	// Create, update with the password kept, duplicate, delete.
	w = f.do(request{method: http.MethodPost, path: "/api/v1/notifications", body: newEmailChannelBody("mail"), cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	bodies = append(bodies, w.Body.String())
	id := decode[idBody](t, w).ID
	if got := get(id, adminC); got.Managed || got.Type != "email" || !got.Email.PasswordSet || got.Email.Port != 587 ||
		!slices.Equal(got.Events, []string{"run_failed", "run_missed"}) || !slices.Equal(got.Email.To, []string{"ops@example.com"}) {
		t.Fatalf("created = %+v", got)
	}
	upd := newEmailChannelBody("mail-2")
	delete(upd, "type")
	delete(upd["email"].(map[string]any), "password")
	if w := f.do(request{method: http.MethodPut, path: "/api/v1/notifications/" + id, body: upd, cookie: adminC}); w.Code != http.StatusNoContent {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	if got := get(id, adminC); got.Name != "mail-2" || !got.Email.PasswordSet {
		t.Fatalf("after update = %+v, want the password kept", got)
	}
	wantProblem(t, f.do(request{method: http.MethodPut, path: "/api/v1/notifications/" + id, body: newWebhookChannelBody("mail-2"), cookie: adminC}),
		http.StatusUnprocessableEntity, "type: cannot change")
	w = f.do(request{method: http.MethodPost, path: "/api/v1/notifications/ops/duplicate", body: map[string]any{"name": "Ops copy"}, cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("duplicate managed: %d %s", w.Code, w.Body)
	}
	copyID := decode[idBody](t, w).ID
	if cp := get(copyID, adminC); cp.Managed || cp.Name != "Ops copy" || !cp.Email.PasswordSet || len(cp.UsedBy) != 0 {
		t.Fatalf("copy = %+v", cp)
	}
	w = f.do(request{method: http.MethodPost, path: "/api/v1/notifications", body: newWebhookChannelBody("hook"), cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("create webhook: %d %s", w.Code, w.Body)
	}
	hookID := decode[idBody](t, w).ID
	if hook := get(hookID, adminC); hook.Email != nil || hook.Webhook == nil || !hook.Webhook.SigningSecretSet ||
		hook.Webhook.URL != "https://hooks.example.com/x" || hook.Language != "de" {
		t.Fatalf("hook = %+v", hook)
	}
	if w := f.do(request{method: http.MethodDelete, path: "/api/v1/notifications/" + copyID, cookie: adminC}); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	wantProblem(t, f.do(request{method: http.MethodGet, path: "/api/v1/notifications/" + copyID, cookie: adminC}), http.StatusNotFound, "")
	f.noPush("channel mutations")

	// Validation errors are field-addressed and carry no secret.
	bad := newEmailChannelBody("bad")
	bad["email"].(map[string]any)["to"] = []string{}
	w = f.do(request{method: http.MethodPost, path: "/api/v1/notifications", body: bad, cookie: adminC})
	wantProblem(t, w, http.StatusUnprocessableEntity, "email.to: at least one recipient required")
	bodies = append(bodies, w.Body.String())
	plain := newEmailChannelBody("plain")
	plain["email"].(map[string]any)["security"] = "none"
	w = f.do(request{method: http.MethodPost, path: "/api/v1/notifications", body: plain, cookie: adminC})
	wantProblem(t, w, http.StatusUnprocessableEntity, "email.security: none sends the login in plain text; use starttls or tls, or a loopback host")
	bodies = append(bodies, w.Body.String())

	// A policy routes to channels; one in use cannot be deleted.
	pol := newPolicyBody("routed")
	pol["channel_ids"] = []string{id, hookID}
	w = f.do(request{method: http.MethodPost, path: "/api/v1/policies", body: pol, cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("create policy: %d %s", w.Code, w.Body)
	}
	f.waitPush()
	w = f.do(request{method: http.MethodDelete, path: "/api/v1/notifications/" + id, cookie: adminC})
	wantProblem(t, w, http.StatusConflict, "in use")
	if refs := decode[struct {
		Refs []string `json:"refs"`
	}](t, w).Refs; !slices.Equal(refs, []string{"routed"}) {
		t.Fatalf("refs = %q", refs)
	}

	for _, body := range bodies {
		for _, s := range secrets {
			if strings.Contains(body, s) {
				t.Errorf("response holds %q: %s", s, body)
			}
		}
		if strings.Contains(body, `"password"`) || strings.Contains(body, `"signing_secret"`) {
			t.Errorf("response has a secret field: %s", body)
		}
	}
	for _, action := range []string{"channel.create", "channel.update", "channel.duplicate", "channel.delete"} {
		rows := f.auditRows(action)
		if len(rows) == 0 || !strings.HasPrefix(rows[0], "admin "+action+" ") {
			t.Errorf("audit rows for %s = %q", action, rows)
		}
		for _, row := range rows {
			for _, s := range secrets {
				if strings.Contains(row, s) {
					t.Errorf("audit row %q holds a secret", row)
				}
			}
		}
	}
	if logs := f.logs.String(); slices.ContainsFunc(secrets, func(s string) bool { return strings.Contains(logs, s) }) {
		t.Errorf("logs hold a secret: %s", logs)
	}
}

func TestPolicyChannelIDsAPI(t *testing.T) {
	f := newFixture(t)
	if _, err := f.cat.Reconcile(t.Context(), channelFile()); err != nil {
		t.Fatal(err)
	}
	adminC := f.adminCookie()
	if p := decode[policyResp](t, f.do(request{method: http.MethodGet, path: "/api/v1/policies/nightly", cookie: adminC})); !slices.Equal(p.ChannelIDs, []string{"ops"}) {
		t.Fatalf("managed policy = %+v", p)
	}

	w := f.do(request{method: http.MethodPost, path: "/api/v1/policies", body: newPolicyBody("plain"), cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	f.waitPush()
	id := decode[idBody](t, w).ID
	getIDs := func() []string {
		t.Helper()
		p := decode[policyResp](t, f.do(request{method: http.MethodGet, path: "/api/v1/policies/" + id, cookie: adminC}))
		if p.ChannelIDs == nil {
			t.Fatal("channel_ids is null, want a list")
		}
		return p.ChannelIDs
	}
	if ids := getIDs(); len(ids) != 0 {
		t.Fatalf("channel ids = %v, want none", ids)
	}
	put := func(body map[string]any) {
		t.Helper()
		if w := f.do(request{method: http.MethodPut, path: "/api/v1/policies/" + id, body: body, cookie: adminC}); w.Code != http.StatusNoContent {
			t.Fatalf("update: %d %s", w.Code, w.Body)
		}
		f.waitPush()
	}

	body := newPolicyBody("plain")
	body["channel_ids"] = []string{"ops"}
	put(body)
	if ids := getIDs(); !slices.Equal(ids, []string{"ops"}) {
		t.Fatalf("channel ids = %v, want [ops]", ids)
	}
	// An update without channel_ids keeps them; an empty list clears them.
	put(newPolicyBody("plain-2"))
	if ids := getIDs(); !slices.Equal(ids, []string{"ops"}) {
		t.Fatalf("channel ids after an update without them = %v, want kept", ids)
	}
	body = newPolicyBody("plain-2")
	body["channel_ids"] = []string{}
	put(body)
	if ids := getIDs(); len(ids) != 0 {
		t.Fatalf("channel ids = %v, want cleared", ids)
	}

	body["channel_ids"] = []string{"ghost"}
	wantProblem(t, f.do(request{method: http.MethodPut, path: "/api/v1/policies/" + id, body: body, cookie: adminC}),
		http.StatusUnprocessableEntity, `notifications[0]: unknown notification channel "ghost"`)
}

func TestChannelWebhookURLMaskedForViewers(t *testing.T) {
	f := newFixture(t)
	adminC, viewerC := f.adminCookie(), f.viewerCookie()
	body := newWebhookChannelBody("hook")
	body["webhook"].(map[string]any)["url"] = "https://hooks.example.com:8443/services/T0/B0/token-9f2c?k=v"
	w := f.do(request{method: http.MethodPost, path: "/api/v1/notifications", body: body, cookie: adminC})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	id := decode[idBody](t, w).ID

	tests := []struct {
		name   string
		cookie *http.Cookie
		want   string
	}{
		{"admin sees the full URL", adminC, "https://hooks.example.com:8443/services/T0/B0/token-9f2c?k=v"},
		{"viewer sees scheme and host", viewerC, "https://hooks.example.com:8443/…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(request{method: http.MethodGet, path: "/api/v1/notifications/" + id, cookie: tt.cookie})
			if got := decode[channelResp](t, w); got.Webhook == nil || got.Webhook.URL != tt.want {
				t.Fatalf("get: webhook = %+v, want url %q", got.Webhook, tt.want)
			}
			w = f.do(request{method: http.MethodGet, path: "/api/v1/notifications", cookie: tt.cookie})
			list := decode[struct {
				Channels []channelResp `json:"channels"`
			}](t, w).Channels
			if len(list) != 1 || list[0].Webhook == nil || list[0].Webhook.URL != tt.want {
				t.Fatalf("list = %+v, want url %q", list, tt.want)
			}
			if tt.cookie == viewerC && strings.Contains(w.Body.String(), "token-9f2c") {
				t.Fatalf("viewer list holds the URL token: %s", w.Body)
			}
		})
	}
}
