package api

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/argon2"

	"github.com/noixdev/hortix/internal/auth"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/enroll"
	"github.com/noixdev/hortix/internal/notify"
	"github.com/noixdev/hortix/internal/runs"
	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

// t0 is the start instant of the test clock.
var t0 = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

// Secrets the fixture seeds; no response may contain them unless a test says
// so.
const (
	targetSecret = "SK-target-secret-7c1e"
	targetAccess = "AK-target-access-7c1e"
	credPassword = "db-password-5f2a"
	channelPW    = "smtp-seed-pw-6b1d" //nolint:gosec // test fixture, not a credential
	hubIdentity  = "AGE-SECRET-KEY-1HORTIXTESTIDENTITY"
	adminPW      = "admin-password-1"
	viewerPW     = "viewer-password-1"
)

// testPin is the CA pin the fixture formats tokens with.
var testPin = [32]byte{1, 2, 3, 4}

type fixture struct {
	t      *testing.T
	st     *store.Store
	db     *sql.DB
	clk    *clock
	auth   *auth.Service
	setup  *auth.Setup
	enroll *enroll.Service
	cat    *catalog.Catalog
	runs   *runs.Service
	notify *notify.Service
	sender *fakeSender
	reg    *fakeRegistry
	pusher *fakePusher
	keyLog *fakeKeyLog
	key    *fakeHubKey
	rest   *fakeRestores
	logs   *syncBuf
	srv    *server

	reloadMu sync.Mutex
	reload   func(context.Context) ([]string, error)
}

type option func(*Deps)

func withHubURL(u string) option { return func(d *Deps) { d.HubURL = u } }

func withConfigPath(p string) option { return func(d *Deps) { d.ConfigPath = p } }

func withPublicURL(u string) option { return func(d *Deps) { d.PublicURL = u } }

func withLog(l *slog.Logger) option { return func(d *Deps) { d.Log = l } }

// newFixture builds the API over a fresh hub database with real services and
// fake registry, pusher and hub key.
func newFixture(t *testing.T, opts ...option) *fixture {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var key [32]byte
	key[0] = 9
	f := &fixture{
		t: t, st: st, db: st.DB(),
		clk:    &clock{now: t0},
		reg:    &fakeRegistry{online: map[uuid.UUID]bool{}},
		pusher: &fakePusher{calls: make(chan string, 16)},
		keyLog: &fakeKeyLog{},
		key:    &fakeHubKey{},
		rest:   newFakeRestores(),
		logs:   &syncBuf{},
		sender: &fakeSender{},
	}
	log := slog.New(slog.NewTextHandler(f.logs, nil))
	f.auth = &auth.Service{DB: f.db, Now: f.clk.Now, Log: log, Box: secretbox.New(key)}
	f.setup = &auth.Setup{Store: st, Service: f.auth}
	f.enroll = enroll.New(f.db, f.clk.Now)
	f.cat = catalog.New(f.db, secretbox.New(key), f.clk.Now)
	f.runs = &runs.Service{DB: f.db, Now: f.clk.Now, Log: log}
	f.notify = &notify.Service{DB: f.db, Catalog: f.cat, Secrets: f.cat, Now: f.clk.Now, Log: log,
		Senders: map[string]notify.Sender{"email": f.sender, "webhook": f.sender}}
	d := Deps{
		Auth: f.auth, Setup: f.setup, Enroll: f.enroll, Catalog: f.cat, Runs: f.runs, Notify: f.notify,
		Registry: f.reg, Pusher: f.pusher, HubKey: f.key, Restores: f.rest, AgentKeys: f.keyLog,
		Reload: func(ctx context.Context) ([]string, error) {
			f.reloadMu.Lock()
			fn := f.reload
			f.reloadMu.Unlock()
			if fn == nil {
				return nil, nil
			}
			return fn(ctx)
		},
		CAPin:   func() [32]byte { return testPin },
		Version: "1.2.3-test",
		Now:     f.clk.Now,
		Log:     log,
	}
	for _, o := range opts {
		o(&d)
	}
	f.srv = newServer(d)
	return f
}

func (f *fixture) setReload(fn func(context.Context) ([]string, error)) {
	f.reloadMu.Lock()
	defer f.reloadMu.Unlock()
	f.reload = fn
}

// addUser inserts a user whose password hash uses the smallest argon2id
// parameters, so logins in tests are cheap; CheckPassword reads the
// parameters from the hash, so the real verification runs.
func (f *fixture) addUser(username, pw string, role auth.Role) {
	f.t.Helper()
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	key := argon2.IDKey([]byte(pw), salt, 1, 8, 1, 32)
	enc := base64.RawStdEncoding.EncodeToString
	hash := fmt.Sprintf("$argon2id$v=%d$m=8,t=1,p=1$%s$%s", argon2.Version, enc(salt), enc(key))
	if _, err := f.db.Exec(`INSERT INTO users(id, username, password_hash, role, managed, created_at) VALUES(?, ?, ?, ?, 0, ?)`,
		uuid.NewString(), username, hash, string(role), t0.UnixMilli()); err != nil {
		f.t.Fatal(err)
	}
}

// request is one API call.
type request struct {
	method, path string
	body         any
	cookie       *http.Cookie
	header       map[string]string
	tls          bool
}

// do serves the request and returns the recorded response.
func (f *fixture) do(r request) *httptest.ResponseRecorder {
	f.t.Helper()
	var body io.Reader
	if r.body != nil {
		raw, ok := r.body.(string)
		if !ok {
			b, err := json.Marshal(r.body)
			if err != nil {
				f.t.Fatal(err)
			}
			raw = string(b)
		}
		body = strings.NewReader(raw)
	}
	req := httptest.NewRequest(r.method, "http://hortix.test"+r.path, body)
	if r.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if r.tls {
		req.TLS = &tls.ConnectionState{}
	}
	for k, v := range r.header {
		req.Header.Set(k, v)
	}
	if r.cookie != nil {
		req.AddCookie(r.cookie)
	}
	w := httptest.NewRecorder()
	f.srv.h.ServeHTTP(w, req)
	return w
}

// login logs in and returns the session cookie.
func (f *fixture) login(username, pw string) *http.Cookie {
	f.t.Helper()
	w := f.do(request{method: http.MethodPost, path: "/api/v1/session", body: map[string]string{"username": username, "password": pw}})
	if w.Code != http.StatusOK {
		f.t.Fatalf("login %s: status %d: %s", username, w.Code, w.Body)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.SessionCookie {
			return c
		}
	}
	f.t.Fatalf("login %s: no session cookie", username)
	return nil
}

// adminCookie and viewerCookie create the user and log in.
func (f *fixture) adminCookie() *http.Cookie {
	f.t.Helper()
	f.addUser("admin", adminPW, auth.RoleAdmin)
	return f.login("admin", adminPW)
}

func (f *fixture) viewerCookie() *http.Cookie {
	f.t.Helper()
	f.addUser("viewer", viewerPW, auth.RoleViewer)
	return f.login("viewer", viewerPW)
}

// decode reads a JSON response body into v.
func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return v
}

// problem is an RFC 9457 problem document.
type problem struct {
	Status int    `json:"status"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Errors []struct {
		Message  string `json:"message"`
		Location string `json:"location"`
	} `json:"errors"`
}

// wantProblem asserts status and detail of a problem response.
func wantProblem(t *testing.T, w *httptest.ResponseRecorder, status int, detail string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d: %s", w.Code, status, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/problem+json") {
		t.Errorf("content type = %q, want problem JSON", ct)
	}
	if detail == "" {
		return
	}
	if p := decode[problem](t, w); p.Detail != detail {
		t.Errorf("detail = %q, want %q", p.Detail, detail)
	}
}

// auditRows returns "actor action object detail" for every audit row of the
// action, oldest first.
func (f *fixture) auditRows(action string) []string {
	f.t.Helper()
	rows, err := f.db.Query(`SELECT actor, action, object, detail_json FROM audit WHERE action = ? ORDER BY id`, action)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var a, act, o, d string
		if err := rows.Scan(&a, &act, &o, &d); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, strings.Join([]string{a, act, o, d}, " "))
	}
	return out
}

// waitPush waits for the next push signal.
func (f *fixture) waitPush() string {
	f.t.Helper()
	select {
	case c := <-f.pusher.calls:
		return c
	case <-time.After(5 * time.Second):
		f.t.Fatal("no policy push")
		return ""
	}
}
