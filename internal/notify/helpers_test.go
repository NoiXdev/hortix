package notify

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/hub"
	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

// t0 is the start instant of the test clock.
var t0 = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

// Secrets the tests store in channels; no log line, stored error or test
// send error may contain them.
const (
	testPassword = "smtp-pw-9d4e"  //nolint:gosec // test fixture, not a credential
	testSigning  = "hook-ss-9d4e"  //nolint:gosec // test fixture, not a credential
	otherSecret  = "other-pw-9d4e" //nolint:gosec // test fixture, not a credential
)

// clock is a fake clock that is safe for concurrent use.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// syncBuf is a log sink that is safe for concurrent use.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// sent is one message a fakeSender got.
type sent struct {
	Channel catalog.Channel
	Secrets Secrets
	Msg     Message
}

// fakeSender records what it sends; fail, when set, decides its error.
type fakeSender struct {
	mu   sync.Mutex
	got  []sent
	fail func(n int, ch catalog.Channel, s Secrets) error
	// done, when set, receives one value per Send.
	done chan struct{}
}

func (f *fakeSender) Send(_ context.Context, ch catalog.Channel, s Secrets, msg Message) error {
	f.mu.Lock()
	f.got = append(f.got, sent{Channel: ch, Secrets: s, Msg: msg})
	n := len(f.got)
	fail := f.fail
	f.mu.Unlock()
	var err error
	if fail != nil {
		err = fail(n, ch, s)
	}
	if f.done != nil {
		f.done <- struct{}{}
	}
	return err
}

func (f *fakeSender) sends() []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sent(nil), f.got...)
}

type fixture struct {
	t     *testing.T
	st    *store.Store
	db    *sql.DB
	clk   *clock
	cat   *catalog.Catalog
	email *fakeSender
	hook  *fakeSender
	logs  *syncBuf
	svc   *Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return fixtureOn(t, st)
}

// fixtureOn builds a fixture over an open store; two fixtures on one store
// stand for a hub before and after a restart.
func fixtureOn(t *testing.T, st *store.Store) *fixture {
	t.Helper()
	var key [32]byte
	key[0] = 3
	f := &fixture{t: t, st: st, db: st.DB(), clk: &clock{t: t0}, email: &fakeSender{}, hook: &fakeSender{}, logs: &syncBuf{}}
	f.cat = catalog.New(f.db, secretbox.New(key), f.clk.Now)
	f.svc = &Service{
		DB: f.db, Catalog: f.cat, Secrets: f.cat, Now: f.clk.Now,
		Log:     slog.New(slog.NewTextHandler(f.logs, nil)),
		Senders: map[string]Sender{"email": f.email, "webhook": f.hook},
		Version: "1.2.3-test",
	}
	return f
}

func (f *fixture) dispatcher() *Dispatcher { return &Dispatcher{Service: f.svc} }

// dispatch sends the due rows once.
func (f *fixture) dispatch() {
	f.t.Helper()
	if err := f.dispatcher().DispatchDue(f.t.Context()); err != nil {
		f.t.Fatalf("dispatch: %v", err)
	}
}

func (f *fixture) emailChannel(name string, events ...string) catalog.Channel {
	f.t.Helper()
	ch, err := f.cat.CreateChannel(f.t.Context(), catalog.Channel{Name: name, Type: "email", Events: events,
		Email: catalog.EmailSettings{Host: "smtp.example.com", Username: "hortix", Password: testPassword,
			From: "hortix@example.com", To: []string{"ops@example.com"}}})
	if err != nil {
		f.t.Fatalf("create channel %s: %v", name, err)
	}
	return ch
}

func (f *fixture) webhookChannel(name, lang string, events ...string) catalog.Channel {
	f.t.Helper()
	ch, err := f.cat.CreateChannel(f.t.Context(), catalog.Channel{Name: name, Type: "webhook", Language: lang,
		Events: events, Webhook: catalog.WebhookSettings{URL: "https://hooks.example.com/" + name, SigningSecret: testSigning}})
	if err != nil {
		f.t.Fatalf("create channel %s: %v", name, err)
	}
	return ch
}

func (f *fixture) policy(name string, def bool, channels ...string) catalog.Policy {
	f.t.Helper()
	ctx := f.t.Context()
	tg, err := f.cat.CreateTarget(ctx, catalog.Target{Name: "t-" + name, Type: "s3", S3: catalog.S3Settings{
		Endpoint: "s3.example.test", Bucket: "b", AccessKey: "ak", SecretKey: "sk"}})
	if err != nil {
		f.t.Fatalf("create target: %v", err)
	}
	p, err := f.cat.CreatePolicy(ctx, catalog.Policy{Name: name, Schedule: "0 3 * * *", TargetIDs: []string{tg.ID},
		ChannelIDs: channels})
	if err != nil {
		f.t.Fatalf("create policy %s: %v", name, err)
	}
	if def {
		if err := f.cat.SetDefaultPolicy(ctx, p.ID); err != nil {
			f.t.Fatalf("set default: %v", err)
		}
	}
	return p
}

// agent adds an agent with the given jobs.
func (f *fixture) agent(name string, jobs ...string) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	if _, err := f.db.Exec(`INSERT INTO agents (id, name, enrolled_at) VALUES (?, ?, 1)`, id.String(), name); err != nil {
		f.t.Fatal(err)
	}
	inv := &agentpb.Inventory{}
	for _, j := range jobs {
		inv.Jobs = append(inv.Jobs, &agentpb.InventoryJob{Name: j})
	}
	if err := (&hub.Inventory{DB: f.db, Now: f.clk.Now}).Inventory(f.t.Context(), id, inv); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *fixture) assign(agent uuid.UUID, job, policyID string) {
	f.t.Helper()
	if err := f.cat.AssignPolicy(f.t.Context(), agent, job, &policyID); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) emit(ev Event, key string) {
	f.t.Helper()
	if err := f.svc.Emit(f.t.Context(), ev, key); err != nil {
		f.t.Fatalf("emit %s: %v", key, err)
	}
}

// row is one outbox row as the tests read it.
type row struct {
	ChannelID, DedupeKey, Status, LastError string
	Attempts                                int
	NextAttemptAt                           time.Time
	SentAt                                  *time.Time
}

func (f *fixture) rows() []row {
	f.t.Helper()
	rs, err := f.db.Query(`SELECT channel_id, dedupe_key, status, last_error, attempts, next_attempt_at, sent_at
		FROM notify_outbox ORDER BY rowid`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = rs.Close() }()
	var out []row
	for rs.Next() {
		var (
			r    row
			next int64
			at   sql.NullInt64
		)
		if err := rs.Scan(&r.ChannelID, &r.DedupeKey, &r.Status, &r.LastError, &r.Attempts, &next, &at); err != nil {
			f.t.Fatal(err)
		}
		r.NextAttemptAt = time.UnixMilli(next).UTC()
		if at.Valid {
			s := time.UnixMilli(at.Int64).UTC()
			r.SentAt = &s
		}
		out = append(out, r)
	}
	if err := rs.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}

var errBoom = errors.New("boom")
