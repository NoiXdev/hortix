package api

import (
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/restores"
)

// TestRestoreKeyNeverEchoed: the age identity an admin uploads reaches the
// restore service, and no response, audit row or log line (Debug
// included) holds it: not on a bad key, not on a key a restore did not
// need, not on a request the schema refuses.
func TestRestoreKeyNeverEchoed(t *testing.T) {
	id, err := age.GenerateX25519Identity() //nolint:staticcheck // SA1019: the hub key an operator uploads is X25519 (spec 6.3)
	if err != nil {
		t.Fatal(err)
	}
	key := id.String()
	// The secret part of the key: a response may name the field "key", but
	// never carry this.
	secret := strings.TrimPrefix(key, "AGE-SECRET-KEY-1")
	tooLong := key + "\n" + strings.Repeat("A", maxKeyLength)
	tests := []struct {
		name string
		// run sends the requests; it returns the bodies to check.
		run func(t *testing.T, f *fixture) []string
		// forwarded is whether the service must have got the key.
		forwarded bool
	}{
		{"bad key on plan", func(t *testing.T, f *fixture) []string {
			f.rest.setErrs(restores.ErrBadKey, nil)
			body := planBody()
			body["key"] = key
			w := f.do(request{method: http.MethodPost, path: "/api/v1/restores", body: body, cookie: f.adminCookie()})
			wantFieldProblem(t, w, "key", "the key could not be read")
			return []string{w.Body.String()}
		}, true},
		{"bad key on start", func(t *testing.T, f *fixture) []string {
			f.rest.setErrs(nil, restores.ErrBadKey)
			r := plannedRestore()
			f.rest.put(r)
			w := f.do(request{method: http.MethodPost, path: "/api/v1/restores/" + r.ID.String() + "/start",
				body: map[string]any{"confirm": "shop", "key": key}, cookie: f.adminCookie()})
			wantFieldProblem(t, w, "key", "the key could not be read")
			return []string{w.Body.String()}
		}, true},
		{"key a restore did not need", func(t *testing.T, f *fixture) []string {
			admin := f.adminCookie()
			body := planBody()
			body["key"] = key
			plan := f.do(request{method: http.MethodPost, path: "/api/v1/restores", body: body, cookie: admin})
			if plan.Code != http.StatusAccepted {
				t.Fatalf("plan: status %d: %s", plan.Code, plan.Body)
			}
			r := plannedRestore()
			f.rest.put(r)
			start := f.do(request{method: http.MethodPost, path: "/api/v1/restores/" + r.ID.String() + "/start",
				body: map[string]any{"confirm": "shop", "key": key}, cookie: admin})
			if start.Code != http.StatusAccepted {
				t.Fatalf("start: status %d: %s", start.Code, start.Body)
			}
			if rows := f.auditRows("restore.start"); len(rows) != 1 {
				t.Fatalf("audit rows = %v, want one", rows)
			}
			view := f.do(request{method: http.MethodGet, path: "/api/v1/restores/" + r.ID.String(), cookie: admin})
			list := f.do(request{method: http.MethodGet, path: "/api/v1/restores", cookie: admin})
			return []string{plan.Body.String(), start.Body.String(), view.Body.String(), list.Body.String()}
		}, true},
		{"schema refuses the start body", func(t *testing.T, f *fixture) []string {
			r := plannedRestore()
			f.rest.put(r)
			admin := f.adminCookie()
			var out []string
			for _, body := range []map[string]any{
				{"confirm": "shop", "key": tooLong},
				{"confirm": 7, "key": key},
				{"key": key},
				{"confirm": "shop", "key": key, "extra": key},
			} {
				w := f.do(request{method: http.MethodPost, path: "/api/v1/restores/" + r.ID.String() + "/start", body: body, cookie: admin})
				if w.Code != http.StatusUnprocessableEntity {
					t.Errorf("%v: status %d, want 422", body["confirm"], w.Code)
				}
				out = append(out, w.Body.String())
			}
			return out
		}, false},
		{"malformed start body", func(t *testing.T, f *fixture) []string {
			r := plannedRestore()
			f.rest.put(r)
			// A truncated JSON document: the key is in the bytes, the parse fails.
			w := f.do(request{method: http.MethodPost, path: "/api/v1/restores/" + r.ID.String() + "/start",
				body: `{"confirm":"shop","key":"` + key + `"`, cookie: f.adminCookie()})
			if w.Code != http.StatusBadRequest {
				t.Errorf("status %d, want 400: %s", w.Code, w.Body)
			}
			return []string{w.Body.String()}
		}, false},
		{"schema refuses the plan body", func(t *testing.T, f *fixture) []string {
			admin := f.adminCookie()
			long := planBody()
			long["key"] = tooLong
			badAgent := planBody()
			badAgent["key"], badAgent["source_agent"] = key, "not-a-uuid"
			var out []string
			for _, body := range []map[string]any{long, badAgent} {
				w := f.do(request{method: http.MethodPost, path: "/api/v1/restores", body: body, cookie: admin})
				if w.Code != http.StatusUnprocessableEntity {
					t.Errorf("status %d, want 422: %s", w.Code, w.Body)
				}
				out = append(out, w.Body.String())
			}
			return out
		}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := &syncBuf{}
			f := newFixture(t, withLog(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))))
			bodies := tc.run(t, f)
			for _, b := range bodies {
				if strings.Contains(b, secret) {
					t.Errorf("response holds the key: %s", b)
				}
			}
			if strings.Contains(logs.String(), secret) || strings.Contains(f.logs.String(), secret) {
				t.Errorf("a log line holds the key")
			}
			rows, err := f.db.Query(`SELECT action, object, detail_json FROM audit`)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var a, o, d string
				if err := rows.Scan(&a, &o, &d); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(a+o+d, secret) {
					t.Errorf("audit row %s %s holds the key: %s", a, o, d)
				}
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			plans, starts := f.rest.calls()
			got := false
			for _, p := range plans {
				got = got || p.Key == key
			}
			for _, s := range starts {
				got = got || strings.HasSuffix(s, " "+key)
			}
			if got != tc.forwarded {
				t.Errorf("key forwarded to the service = %v, want %v", got, tc.forwarded)
			}
		})
	}
}
