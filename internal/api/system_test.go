package api

import (
	"context"
	"encoding/base64"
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

func TestStatusConfigPath(t *testing.T) {
	tests := []struct {
		name   string
		opts   []option
		cookie func(*fixture) *http.Cookie
		want   string
	}{
		{"signed in, with a config file", []option{withConfigPath("/etc/hortix/hortix.yml")}, (*fixture).viewerCookie, "/etc/hortix/hortix.yml"},
		{"signed in, without a config file", nil, (*fixture).viewerCookie, ""},
		{"anonymous", []option{withConfigPath("/etc/hortix/hortix.yml")}, func(*fixture) *http.Cookie { return nil }, ""},
		{"invalid session", []option{withConfigPath("/etc/hortix/hortix.yml")}, func(*fixture) *http.Cookie {
			return &http.Cookie{Name: "hortix_session", Value: "bogus", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, tt.opts...)
			rec := f.do(request{method: http.MethodGet, path: "/api/v1/status", cookie: tt.cookie(f)})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			got := decode[struct {
				ConfigPath *string `json:"config_path"`
			}](t, rec)
			if got.ConfigPath == nil || *got.ConfigPath != tt.want {
				t.Errorf("config_path = %v, want %q", got.ConfigPath, tt.want)
			}
		})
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

	tests := []struct {
		name  string
		query url.Values
		want  []string
	}{
		{"newest first", nil, []string{"config.reload", "session.login"}},
		{"limit", url.Values{"limit": {"1"}}, []string{"config.reload"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(request{method: http.MethodGet, path: "/api/v1/audit?" + tt.query.Encode(), cookie: adminC})
			var actions []string
			for _, e := range decode[auditPage](t, w).Entries {
				actions = append(actions, e.Action)
			}
			if !slices.Equal(actions, tt.want) {
				t.Errorf("actions = %v, want %v", actions, tt.want)
			}
		})
	}
	b64 := base64.RawURLEncoding.EncodeToString
	for _, q := range []string{"limit=0", "limit=501", "cursor=%25%25", "cursor=" + b64([]byte("12345")),
		"cursor=" + b64([]byte("soon:7")), "cursor=" + b64([]byte("12345:seven"))} {
		t.Run(q, func(t *testing.T) {
			wantProblem(t, f.do(request{method: http.MethodGet, path: "/api/v1/audit?" + q, cookie: adminC}), http.StatusUnprocessableEntity, "")
		})
	}
}

// auditPage is the body of GET /audit.
type auditPage struct {
	Entries []struct {
		ID     int64     `json:"id"`
		Action string    `json:"action"`
		At     time.Time `json:"at"`
	} `json:"entries"`
	NextCursor string `json:"next_cursor"`
}

func TestAuditPagingKeepsTies(t *testing.T) {
	f := newFixture(t)
	adminC := f.adminCookie()
	// Five reloads in one millisecond: every page boundary falls inside
	// the tie.
	for range 5 {
		if w := f.do(request{method: http.MethodPost, path: "/api/v1/config/reload", cookie: adminC}); w.Code != http.StatusOK {
			t.Fatalf("reload: %d %s", w.Code, w.Body)
		}
	}
	var want []int64
	for _, e := range decode[auditPage](t, f.do(request{method: http.MethodGet, path: "/api/v1/audit?limit=500", cookie: adminC})).Entries {
		want = append(want, e.ID)
	}
	if len(want) != 6 {
		t.Fatalf("audit has %d entries, want 6", len(want))
	}

	var got []int64
	cursor := ""
	for page := 0; ; page++ {
		if page > len(want) {
			t.Fatal("paging does not end")
		}
		q := url.Values{"limit": {"2"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		w := f.do(request{method: http.MethodGet, path: "/api/v1/audit?" + q.Encode(), cookie: adminC})
		if w.Code != http.StatusOK {
			t.Fatalf("page %d: %d %s", page, w.Code, w.Body)
		}
		p := decode[auditPage](t, w)
		for _, e := range p.Entries {
			got = append(got, e.ID)
		}
		if p.NextCursor == "" {
			break
		}
		cursor = p.NextCursor
	}
	if !slices.Equal(got, want) {
		t.Errorf("paged ids = %v, want %v", got, want)
	}
}
