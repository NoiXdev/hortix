package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"
)

func TestRevealOnce(t *testing.T) {
	tests := []struct {
		name       string
		notKept    bool
		wantFirst  int
		wantDetail string // of the refusal
		wantAudit  int
	}{
		{"kept key", false, http.StatusOK, "hub private key was already shown", 1},
		{"forgotten key", true, http.StatusGone, "hub private key is not kept", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.key.notKept = tt.notKept
			adminC := f.adminCookie()
			reveal := request{method: http.MethodPost, path: "/api/v1/encryption/reveal", cookie: adminC}

			w := f.do(reveal)
			if tt.wantFirst == http.StatusOK {
				if w.Code != http.StatusOK {
					t.Fatalf("first reveal: %d %s", w.Code, w.Body)
				}
				if got := decode[struct {
					Identity string `json:"identity"`
				}](t, w); got.Identity != hubIdentity {
					t.Errorf("identity = %q", got.Identity)
				}
				if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
					t.Errorf("Cache-Control = %q, want no-store", cc)
				}
				w = f.do(reveal)
			}
			wantProblem(t, w, http.StatusGone, tt.wantDetail)
			if n := len(f.auditRows("encryption.reveal")); n != tt.wantAudit {
				t.Errorf("encryption.reveal audit rows = %d", n)
			}
		})
	}
}

func TestReloadReturnsWarnings(t *testing.T) {
	tests := []struct {
		name         string
		warnings     []string
		err          error
		wantStatus   int
		wantWarnings []string
		wantLines    []string
	}{
		{"warnings", []string{`target "old" is still used by policy "p"; kept read-only`}, nil, http.StatusOK,
			[]string{`target "old" is still used by policy "p"; kept read-only`}, nil},
		{"no warnings", nil, nil, http.StatusOK, []string{}, nil},
		{"invalid file", nil, errors.New("/etc/hortix/hortix.yml:3: targets[0].type: unknown type\n/etc/hortix/hortix.yml:9: policies[0].schedule: bad cron"),
			http.StatusUnprocessableEntity, nil,
			[]string{"/etc/hortix/hortix.yml:3: targets[0].type: unknown type", "/etc/hortix/hortix.yml:9: policies[0].schedule: bad cron"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			adminC := f.adminCookie()
			f.setReload(func(context.Context) ([]string, error) { return tt.warnings, tt.err })
			w := f.do(request{method: http.MethodPost, path: "/api/v1/config/reload", cookie: adminC})
			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.wantStatus, w.Body)
			}
			if tt.wantStatus != http.StatusOK {
				var lines []string
				for _, e := range decode[problem](t, w).Errors {
					lines = append(lines, e.Message)
				}
				if !slices.Equal(lines, tt.wantLines) {
					t.Errorf("error lines = %q, want %q", lines, tt.wantLines)
				}
				return
			}
			got := decode[struct {
				Warnings []string `json:"warnings"`
			}](t, w)
			if got.Warnings == nil || !slices.Equal(got.Warnings, tt.wantWarnings) {
				t.Errorf("warnings = %#v, want %#v", got.Warnings, tt.wantWarnings)
			}
		})
	}
}

func TestStatus(t *testing.T) {
	f := newFixture(t)
	s := f.seed()
	f.reg.setOnline(s.agent, true)
	got := decode[struct {
		Version      string `json:"version"`
		AgentsOnline int    `json:"agents_online"`
		AgentsTotal  int    `json:"agents_total"`
	}](t, f.do(request{method: http.MethodGet, path: "/api/v1/status"}))
	if got.Version != "1.2.3-test" || got.AgentsOnline != 1 || got.AgentsTotal != 1 {
		t.Errorf("status = %+v", got)
	}
}

func TestRecipients(t *testing.T) {
	f := newFixture(t)
	viewerC := f.viewerCookie()
	got := decode[struct {
		Recipients []string `json:"recipients"`
	}](t, f.do(request{method: http.MethodGet, path: "/api/v1/encryption/recipients", cookie: viewerC}))
	if !slices.Equal(got.Recipients, []string{"age1hubrecipient", "age1extrarecipient"}) {
		t.Errorf("recipients = %q", got.Recipients)
	}
}

func TestAuditList(t *testing.T) {
	f := newFixture(t)
	adminC := f.adminCookie() // audits session.login at t0
	f.clk.Add(time.Minute)
	f.do(request{method: http.MethodPost, path: "/api/v1/config/reload", cookie: adminC})

	type entries struct {
		Entries []struct {
			Actor  string    `json:"actor"`
			Action string    `json:"action"`
			At     time.Time `json:"at"`
		} `json:"entries"`
	}
	tests := []struct {
		name  string
		query url.Values
		want  []string
	}{
		{"newest first", nil, []string{"config.reload", "session.login"}},
		{"limit", url.Values{"limit": {"1"}}, []string{"config.reload"}},
		{"before", url.Values{"before": {t0.Add(time.Second).Format(time.RFC3339)}}, []string{"session.login"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(request{method: http.MethodGet, path: "/api/v1/audit?" + tt.query.Encode(), cookie: adminC})
			var actions []string
			for _, e := range decode[entries](t, w).Entries {
				actions = append(actions, e.Action)
			}
			if !slices.Equal(actions, tt.want) {
				t.Errorf("actions = %v, want %v", actions, tt.want)
			}
		})
	}
	for _, q := range []string{"limit=0", "limit=501", "before=yesterday"} {
		t.Run(q, func(t *testing.T) {
			wantProblem(t, f.do(request{method: http.MethodGet, path: "/api/v1/audit?" + q, cookie: adminC}), http.StatusUnprocessableEntity, "")
		})
	}
}
