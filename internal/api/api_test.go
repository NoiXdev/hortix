package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// route names an operation by method and path template, with a concrete
// path to call it.
type routeCase struct {
	method, template, path string
	body                   any
}

// adminMutations lists every state-changing operation that needs the admin
// role. TestViewerCannotMutate fails when the OpenAPI document has a
// state-changing operation missing here and from nonAdminMutations.
func adminMutations(s seeded) []routeCase {
	job := "/api/v1/jobs/" + s.agent.String() + "/" + s.present
	target, policy := "/api/v1/targets/"+s.target.ID, "/api/v1/policies/"+s.policy.ID
	channel := "/api/v1/notifications/" + s.channel.ID
	return []routeCase{
		{http.MethodPost, "/api/v1/agents/tokens", "/api/v1/agents/tokens", map[string]any{}},
		{http.MethodDelete, "/api/v1/agents/tokens/{id}", "/api/v1/agents/tokens/" + s.token.String(), nil},
		{http.MethodPut, "/api/v1/agents/{id}", "/api/v1/agents/" + s.agent.String(), map[string]any{"name": "web2"}},
		{http.MethodPut, "/api/v1/agents/{id}/recipients", "/api/v1/agents/" + s.agent.String() + "/recipients", map[string]any{"recipients": []string{}}},
		{http.MethodDelete, "/api/v1/agents/{id}", "/api/v1/agents/" + s.agent.String(), nil},
		{http.MethodPut, "/api/v1/jobs/{agent}/{job}/policy", job + "/policy", map[string]any{"policy_id": nil}},
		{http.MethodPost, "/api/v1/jobs/{agent}/{job}/run", job + "/run", nil},
		{http.MethodPost, "/api/v1/encryption/reveal", "/api/v1/encryption/reveal", nil},
		{http.MethodPost, "/api/v1/config/reload", "/api/v1/config/reload", nil},
		{http.MethodPost, "/api/v1/targets", "/api/v1/targets", newTargetBody("t")},
		{http.MethodPut, "/api/v1/targets/{id}", target, newTargetBody("t")},
		{http.MethodDelete, "/api/v1/targets/{id}", target, nil},
		{http.MethodPost, "/api/v1/targets/{id}/duplicate", target + "/duplicate", map[string]any{"name": "c"}},
		{http.MethodPut, "/api/v1/targets/{id}/agent-keys/{agent}", target + "/agent-keys/" + s.agent.String(), map[string]any{"access_key": "a", "secret_key": "s"}},
		{http.MethodDelete, "/api/v1/targets/{id}/agent-keys/{agent}", target + "/agent-keys/" + s.agent.String(), nil},
		{http.MethodPost, "/api/v1/policies", "/api/v1/policies", newPolicyBody("p", s.target.ID)},
		{http.MethodPut, "/api/v1/policies/{id}", policy, newPolicyBody("p", s.target.ID)},
		{http.MethodDelete, "/api/v1/policies/{id}", policy, nil},
		{http.MethodPost, "/api/v1/policies/{id}/duplicate", policy + "/duplicate", map[string]any{"name": "c"}},
		{http.MethodPost, "/api/v1/policies/{id}/default", policy + "/default", nil},
		{http.MethodPost, "/api/v1/notifications", "/api/v1/notifications", newWebhookChannelBody("n")},
		{http.MethodPut, "/api/v1/notifications/{id}", channel, newWebhookChannelBody("n")},
		{http.MethodDelete, "/api/v1/notifications/{id}", channel, nil},
		{http.MethodPost, "/api/v1/notifications/{id}/duplicate", channel + "/duplicate", map[string]any{"name": "c"}},
		{http.MethodPost, "/api/v1/notifications/{id}/test", channel + "/test", nil},
		{http.MethodPost, "/api/v1/credentials", "/api/v1/credentials", map[string]any{"id": "c1", "user": "u", "password": "p"}},
		{http.MethodPut, "/api/v1/credentials/{id}", "/api/v1/credentials/dbcred", map[string]any{"user": "u"}},
		{http.MethodDelete, "/api/v1/credentials/{id}", "/api/v1/credentials/dbcred", nil},
		{http.MethodPost, "/api/v1/credentials/{id}/allow", "/api/v1/credentials/dbcred/allow", map[string]any{"agent_id": s.agent.String(), "job": "shop"}},
		{http.MethodPost, "/api/v1/credentials/{id}/disallow", "/api/v1/credentials/dbcred/disallow", map[string]any{"agent_id": s.agent.String(), "job": "shop"}},
		{http.MethodPost, "/api/v1/users", "/api/v1/users", map[string]any{"username": "u1", "password": "u1-password-1", "role": "viewer"}},
		{http.MethodPut, "/api/v1/users/{id}", "/api/v1/users/" + anyUserID, map[string]any{"role": "viewer"}},
		{http.MethodDelete, "/api/v1/users/{id}", "/api/v1/users/" + anyUserID, nil},
		{http.MethodDelete, "/api/v1/users/{id}/totp", "/api/v1/users/" + anyUserID + "/totp", nil},
		{http.MethodPost, "/api/v1/restores", "/api/v1/restores", planBody()},
		{http.MethodPost, "/api/v1/restores/{id}/start", "/api/v1/restores/" + s.restore.String() + "/start", map[string]any{"confirm": s.present}},
	}
}

// anyUserID is a user id for routes the role check refuses before the
// handler looks the user up.
const anyUserID = "00000000-0000-4000-8000-000000000001"

// nonAdminMutations are the state-changing operations open to everyone
// (setup, login and its TOTP step) or to every signed-in user (logout, own
// password change, own TOTP).
var nonAdminMutations = []string{
	"POST /api/v1/setup",
	"POST /api/v1/session",
	"POST /api/v1/session/totp",
	"DELETE /api/v1/session",
	"PUT /api/v1/session/password",
	"POST /api/v1/session/totp/setup",
	"POST /api/v1/session/totp/confirm",
	"DELETE /api/v1/session/totp",
}

// readRoutes lists every GET operation. TestNoSecretsInResponses walks it
// and fails when the OpenAPI document has a GET operation missing here.
func readRoutes(s seeded) []routeCase {
	job := "/api/v1/jobs/" + s.agent.String() + "/" + s.present
	return []routeCase{
		{http.MethodGet, "/api/v1/setup/status", "/api/v1/setup/status", nil},
		{http.MethodGet, "/api/v1/session", "/api/v1/session", nil},
		{http.MethodGet, "/api/v1/agents", "/api/v1/agents", nil},
		{http.MethodGet, "/api/v1/agents/tokens", "/api/v1/agents/tokens", nil},
		{http.MethodGet, "/api/v1/agents/{id}", "/api/v1/agents/" + s.agent.String(), nil},
		{http.MethodGet, "/api/v1/jobs", "/api/v1/jobs", nil},
		{http.MethodGet, "/api/v1/jobs/{agent}/{job}", job, nil},
		{http.MethodGet, "/api/v1/runs", "/api/v1/runs", nil},
		{http.MethodGet, "/api/v1/runs/{id}", "/api/v1/runs/" + s.run.String(), nil},
		{http.MethodGet, "/api/v1/encryption/recipients", "/api/v1/encryption/recipients", nil},
		{http.MethodGet, "/api/v1/audit", "/api/v1/audit", nil},
		{http.MethodGet, "/api/v1/status", "/api/v1/status", nil},
		{http.MethodGet, "/api/v1/targets", "/api/v1/targets", nil},
		{http.MethodGet, "/api/v1/targets/{id}", "/api/v1/targets/" + s.target.ID, nil},
		{http.MethodGet, "/api/v1/policies", "/api/v1/policies", nil},
		{http.MethodGet, "/api/v1/policies/{id}", "/api/v1/policies/" + s.policy.ID, nil},
		{http.MethodGet, "/api/v1/notifications", "/api/v1/notifications", nil},
		{http.MethodGet, "/api/v1/notifications/{id}", "/api/v1/notifications/" + s.channel.ID, nil},
		{http.MethodGet, "/api/v1/credentials", "/api/v1/credentials", nil},
		{http.MethodGet, "/api/v1/users", "/api/v1/users", nil},
		{http.MethodGet, "/api/v1/jobs/{agent}/{job}/archives", job + "/archives", nil},
		{http.MethodGet, "/api/v1/restores", "/api/v1/restores", nil},
		{http.MethodGet, "/api/v1/restores/{id}", "/api/v1/restores/" + s.restore.String(), nil},
	}
}

// operations returns "METHOD template" of every operation in the OpenAPI
// document, split into reads (GET) and the rest.
func operations(t *testing.T, f *fixture) (reads, writes []string) {
	t.Helper()
	w := f.do(request{method: http.MethodGet, path: "/api/openapi.json"})
	if w.Code != http.StatusOK {
		t.Fatalf("openapi.json: %d", w.Code)
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	for path, ops := range doc.Paths {
		for method := range ops {
			op := strings.ToUpper(method) + " " + path
			if strings.EqualFold(method, http.MethodGet) {
				reads = append(reads, op)
			} else {
				writes = append(writes, op)
			}
		}
	}
	return reads, writes
}

func TestViewerCannotMutate(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	viewerC := f.viewerCookie()
	routes := adminMutations(s)

	t.Run("every mutation is listed", func(t *testing.T) {
		listed := slices.Clone(nonAdminMutations)
		for _, r := range routes {
			listed = append(listed, r.method+" "+r.template)
		}
		_, writes := operations(t, f)
		for _, op := range writes {
			if !slices.Contains(listed, op) {
				t.Errorf("%s is not in adminMutations or nonAdminMutations", op)
			}
		}
	})
	for _, r := range routes {
		t.Run(r.method+" "+r.template, func(t *testing.T) {
			wantProblem(t, f.do(request{method: r.method, path: r.path, body: r.body, cookie: viewerC}), http.StatusForbidden, "forbidden")
			wantProblem(t, f.do(request{method: r.method, path: r.path, body: r.body}), http.StatusUnauthorized, "authentication required")
		})
	}
	t.Run("audit log is admin-only", func(t *testing.T) {
		wantProblem(t, f.do(request{method: http.MethodGet, path: "/api/v1/audit", cookie: viewerC}), http.StatusForbidden, "forbidden")
	})
	t.Run("user list is admin-only", func(t *testing.T) {
		wantProblem(t, f.do(request{method: http.MethodGet, path: "/api/v1/users", cookie: viewerC}), http.StatusForbidden, "forbidden")
	})
	if n := len(f.auditRows("agent.revoke")) + len(f.auditRows("token.create")) + len(f.auditRows("restore.start")); n != 0 {
		t.Errorf("refused requests wrote %d audit rows", n)
	}
}

func TestCrossOriginRejected(t *testing.T) {
	f := newFixture(t, withPublicURL("https://hortix.example"))
	f.addUser("alice", "alice-password-1", "admin")
	login := map[string]string{"username": "alice", "password": "alice-password-1"}
	tests := []struct {
		name    string
		method  string
		path    string
		header  map[string]string
		refused bool
	}{
		{"cross-site POST", http.MethodPost, "/api/v1/session", map[string]string{"Sec-Fetch-Site": "cross-site"}, true},
		{"same-site other origin POST", http.MethodPost, "/api/v1/session", map[string]string{"Sec-Fetch-Site": "same-site"}, true},
		{"foreign Origin without Sec-Fetch-Site", http.MethodPost, "/api/v1/session", map[string]string{"Origin": "https://evil.example"}, true},
		{"same-origin POST", http.MethodPost, "/api/v1/session", map[string]string{"Sec-Fetch-Site": "same-origin"}, false},
		{"non-browser POST", http.MethodPost, "/api/v1/session", nil, false},
		{"trusted public URL origin", http.MethodPost, "/api/v1/session", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://hortix.example"}, false},
		{"cross-site GET", http.MethodGet, "/api/v1/status", map[string]string{"Sec-Fetch-Site": "cross-site"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := request{method: tt.method, path: tt.path, header: tt.header}
			if tt.method == http.MethodPost {
				r.body = login
			}
			w := f.do(r)
			if tt.refused {
				wantProblem(t, w, http.StatusForbidden, "cross-origin request refused")
				return
			}
			if w.Code != http.StatusOK {
				t.Errorf("status = %d, want 200: %s", w.Code, w.Body)
			}
		})
	}
}

func TestAuditWritten(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	f.reg.setOnline(s.agent, true)
	adminC := f.adminCookie()
	jobObj := s.agent.String() + "/" + s.present
	job := "/api/v1/jobs/" + jobObj
	const newUserPW, newAdminPW = "new-user-password-1", "admin-password-2"
	f.addUser("frank", "frank-password-1", "viewer")
	frank := "/api/v1/users/" + f.userID("frank")

	var totpSecret, totpCodeUsed string
	tests := []struct {
		action string
		req    request
		want   string // the row's start: actor, action and object
	}{
		{"token.create", request{method: http.MethodPost, path: "/api/v1/agents/tokens", body: map[string]any{"max_uses": 2}}, "admin token.create "},
		{"token.revoke", request{method: http.MethodDelete, path: "/api/v1/agents/tokens/" + s.token.String()}, "admin token.revoke " + s.token.String() + " "},
		{"job.assign_policy", request{method: http.MethodPut, path: job + "/policy", body: map[string]any{"policy_id": s.policy.ID}}, "admin job.assign_policy " + jobObj + " "},
		{"job.run", request{method: http.MethodPost, path: job + "/run"}, "admin job.run " + jobObj + " "},
		{"encryption.reveal", request{method: http.MethodPost, path: "/api/v1/encryption/reveal"}, "admin encryption.reveal hub-key "},
		{"config.reload", request{method: http.MethodPost, path: "/api/v1/config/reload"}, "admin config.reload config "},
		{"restore.start", request{method: http.MethodPost, path: "/api/v1/restores/" + s.restore.String() + "/start", body: map[string]any{"confirm": s.present}}, "admin restore.start " + jobObj + " "},
		{"agent.recipients", request{method: http.MethodPut, path: "/api/v1/agents/" + s.agent.String() + "/recipients", body: map[string]any{"recipients": []string{recipientA}}}, "admin agent.recipients " + s.agent.String() + " "},
		{"agent.rename", request{method: http.MethodPut, path: "/api/v1/agents/" + s.agent.String(), body: map[string]any{"name": "web2"}}, "admin agent.rename " + s.agent.String() + " "},
		{"agent.revoke", request{method: http.MethodDelete, path: "/api/v1/agents/" + s.agent.String()}, "admin agent.revoke " + s.agent.String() + " "},
		{"user.create", request{method: http.MethodPost, path: "/api/v1/users", body: map[string]any{"username": "erin", "password": newUserPW, "role": "viewer"}}, "admin user.create erin "},
		{"user.update", request{method: http.MethodPut, path: frank, body: map[string]any{"role": "admin", "password": newUserPW}}, "admin user.update frank "},
		{"user.totp_reset", request{method: http.MethodDelete, path: frank + "/totp"}, "admin user.totp_reset frank "},
		{"user.delete", request{method: http.MethodDelete, path: frank}, "admin user.delete frank "},
		{"session.totp_enable", request{method: http.MethodPost, path: "/api/v1/session/totp/confirm"}, "admin session.totp_enable admin "},
		{"session.totp_disable", request{method: http.MethodDelete, path: "/api/v1/session/totp", body: map[string]any{"password": adminPW}}, "admin session.totp_disable admin "},
		{"session.password_change", request{method: http.MethodPut, path: "/api/v1/session/password", body: map[string]any{"current": adminPW, "new": newAdminPW}}, "admin session.password_change admin "},
		{"session.logout", request{method: http.MethodDelete, path: "/api/v1/session"}, "admin session.logout admin "},
	}
	// prep returns the body of a request that needs earlier steps.
	prep := map[string]func(t *testing.T) any{
		"session.totp_enable": func(t *testing.T) any {
			totpSecret = f.setupTOTP(adminC).Secret
			totpCodeUsed = totpCode(t, totpSecret, f.clk.Now())
			return map[string]any{"password": adminPW, "code": totpCodeUsed}
		},
	}
	var token string
	for _, tt := range tests {
		t.Run(tt.action, func(t *testing.T) {
			tt.req.cookie = adminC
			if p := prep[tt.action]; p != nil {
				tt.req.body = p(t)
			}
			w := f.do(tt.req)
			if w.Code >= 300 {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			if tt.action == "token.create" {
				token = decode[struct {
					Token string `json:"token"`
				}](t, w).Token
			}
			rows := f.auditRows(tt.action)
			if len(rows) != 1 {
				t.Fatalf("audit rows = %q, want one", rows)
			}
			if !strings.HasPrefix(rows[0], tt.want) {
				t.Errorf("audit row = %q, want it to start with %q", rows[0], tt.want)
			}
			for _, secret := range []string{targetSecret, targetAccess, credPassword, hubIdentity, adminPW, token, newUserPW, newAdminPW, "argon2", totpSecret, totpCodeUsed, "otpauth"} {
				if secret != "" && strings.Contains(rows[0], secret) {
					t.Errorf("audit row %q holds a secret", rows[0])
				}
			}
		})
	}
	if token == "" {
		t.Fatal("no token was created")
	}
}

func TestNoSecretsInResponses(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	f.reg.setOnline(s.agent, true)
	adminC := f.adminCookie()

	w := f.do(request{method: http.MethodPost, path: "/api/v1/agents/tokens", body: map[string]any{}, cookie: adminC})
	token := decode[struct {
		Token string `json:"token"`
	}](t, w).Token
	if token == "" {
		t.Fatalf("create token: %d %s", w.Code, w.Body)
	}
	w = f.do(request{method: http.MethodPost, path: "/api/v1/encryption/reveal", cookie: adminC})
	if !strings.Contains(w.Body.String(), hubIdentity) {
		t.Fatalf("reveal: %d %s", w.Code, w.Body)
	}
	// A pending TOTP secret is stored; only its setup response shows it.
	totpKey := f.setupTOTP(adminC)
	// No response may carry a password hash or a TOTP secret either.
	secrets := []string{targetSecret, targetAccess, credPassword, channelPW, hubIdentity, token, adminPW, "argon2", "password_hash",
		totpKey.Secret, "totp_secret", "otpauth"}

	routes := readRoutes(s)
	t.Run("every read is listed", func(t *testing.T) {
		var listed []string
		for _, r := range routes {
			listed = append(listed, r.method+" "+r.template)
		}
		reads, _ := operations(t, f)
		for _, op := range reads {
			if !slices.Contains(listed, op) {
				t.Errorf("%s is not in readRoutes", op)
			}
		}
	})
	for _, r := range routes {
		t.Run(r.template, func(t *testing.T) {
			w := f.do(request{method: r.method, path: r.path, cookie: adminC})
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			for _, secret := range secrets {
				if strings.Contains(w.Body.String(), secret) {
					t.Errorf("response holds secret %q: %s", secret, w.Body)
				}
			}
		})
	}
	if logs := f.logs.String(); slices.ContainsFunc(secrets, func(s string) bool { return strings.Contains(logs, s) }) {
		t.Errorf("logs hold a secret: %s", logs)
	}
}
