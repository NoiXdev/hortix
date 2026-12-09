package notify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/catalog"
)

// offline emits one agent_offline event under key.
func (f *fixture) offline(key string) {
	f.t.Helper()
	f.emit(Event{Kind: KindAgentOffline, At: f.clk.Now(), AgentID: uuid.New(), AgentName: "web-1"}, key)
}

func TestDispatcherRetriesAndGivesUp(t *testing.T) {
	t.Run("gives up after the 6th failure", func(t *testing.T) {
		f := newFixture(t)
		f.emailChannel("mail")
		f.email.fail = func(int, catalog.Channel, Secrets) error { return errBoom }
		f.offline("k")
		start := f.clk.Now()
		delays := []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 6 * time.Hour}
		at := start
		for i, d := range delays {
			f.dispatch()
			r := f.rows()[0]
			at = at.Add(d)
			if r.Status != "pending" || r.Attempts != i+1 || !r.NextAttemptAt.Equal(at) || !strings.Contains(r.LastError, "boom") {
				t.Fatalf("after attempt %d: row = %+v, want next at %v", i+1, r, at)
			}
			// Not due a moment before the next attempt.
			f.clk.advance(d - time.Second)
			f.dispatch()
			if n := len(f.email.sends()); n != i+1 {
				t.Fatalf("sends before attempt %d is due = %d", i+2, n)
			}
			f.clk.advance(time.Second)
		}
		f.dispatch()
		r := f.rows()[0]
		if r.Status != "failed" || r.Attempts != 6 || r.SentAt != nil || !strings.Contains(r.LastError, "boom") {
			t.Fatalf("after the 6th failure: row = %+v", r)
		}
		f.clk.advance(24 * time.Hour)
		f.dispatch()
		if n := len(f.email.sends()); n != 6 {
			t.Fatalf("sends = %d, want 6", n)
		}
		d, err := f.svc.LastDelivery(t.Context(), r.ChannelID)
		if err != nil || d == nil || d.Status != StatusFailed || !d.At.Equal(at) || !strings.Contains(d.Error, "boom") {
			t.Fatalf("last delivery = %+v, %v", d, err)
		}
	})

	t.Run("a success at attempt 3 is sent", func(t *testing.T) {
		f := newFixture(t)
		ch := f.emailChannel("mail")
		f.email.fail = func(n int, _ catalog.Channel, _ Secrets) error {
			if n < 3 {
				return errBoom
			}
			return nil
		}
		if d, err := f.svc.LastDelivery(t.Context(), ch.ID); err != nil || d != nil {
			t.Fatalf("last delivery before any = %+v, %v", d, err)
		}
		f.offline("k")
		f.dispatch()
		f.clk.advance(time.Minute)
		f.dispatch()
		if d, err := f.svc.LastDelivery(t.Context(), ch.ID); err != nil || d == nil || d.Status != StatusPending ||
			!d.At.Equal(f.clk.Now()) || !strings.Contains(d.Error, "boom") {
			t.Fatalf("last delivery while retrying = %+v, %v", d, err)
		}
		f.clk.advance(5 * time.Minute)
		f.dispatch()
		r := f.rows()[0]
		if r.Status != "sent" || r.Attempts != 3 || r.SentAt == nil || !r.SentAt.Equal(f.clk.Now()) {
			t.Fatalf("row = %+v", r)
		}
		f.clk.advance(time.Hour)
		f.dispatch()
		if n := len(f.email.sends()); n != 3 {
			t.Fatalf("sends = %d, want 3", n)
		}
		d, err := f.svc.LastDelivery(t.Context(), ch.ID)
		if err != nil || d == nil || d.Status != StatusSent || !d.At.Equal(*r.SentAt) || d.Error != "" {
			t.Fatalf("last delivery = %+v, %v", d, err)
		}
	})
}

func TestDispatcherSendsOldestFirstAtMost50(t *testing.T) {
	f := newFixture(t)
	f.emailChannel("mail")
	for i := range 60 {
		f.offline(fmt.Sprintf("k%02d", i))
		f.clk.advance(time.Millisecond)
	}
	f.dispatch()
	got := f.email.sends()
	if len(got) != 50 {
		t.Fatalf("sends = %d, want 50", len(got))
	}
	rows := f.rows()
	for i, r := range rows {
		if want := i < 50; (r.Status == "sent") != want {
			t.Fatalf("row %d (%s) status %s", i, r.DedupeKey, r.Status)
		}
	}
	f.dispatch()
	if n := len(f.email.sends()); n != 60 {
		t.Fatalf("sends = %d, want 60", n)
	}
}

func TestDispatcherSurvivesRestart(t *testing.T) {
	first := newFixture(t)
	first.emailChannel("mail")
	first.offline("k")
	first.offline("k2")
	first.dispatch()
	first.offline("k3") // pending when the hub stops

	second := fixtureOn(t, first.st)
	second.clk.advance(time.Hour)
	second.dispatch()
	second.dispatch()
	second.offline("k") // a repeat after the restart
	second.dispatch()
	if n := len(second.email.sends()); n != 1 {
		t.Fatalf("second hub sent %d, want only the pending row", n)
	}
	if n := len(first.email.sends()); n != 2 {
		t.Fatalf("first hub sent %d", n)
	}
	for _, r := range second.rows() {
		if r.Status != "sent" {
			t.Fatalf("row %+v not sent", r)
		}
	}
}

func TestSendErrorsCarryNoSecret(t *testing.T) {
	f := newFixture(t)
	mail := f.emailChannel("mail")
	hook := f.webhookChannel("hook", "en")
	echo := func(_ int, _ catalog.Channel, s Secrets) error {
		return fmt.Errorf("server said: bad login %q, signed with %s; %s", s.Password, s.SigningSecret, strings.Repeat("y", 400))
	}
	f.email.fail, f.hook.fail = echo, echo
	f.offline("k")
	f.dispatch()
	rows := f.rows()
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	sawSecret := false
	for _, s := range append(f.email.sends(), f.hook.sends()...) {
		sawSecret = sawSecret || s.Secrets.Password == testPassword || s.Secrets.SigningSecret == testSigning
	}
	if !sawSecret {
		t.Fatal("the senders got no secret; the test proves nothing")
	}
	errs := []string{rows[0].LastError, rows[1].LastError}
	for _, id := range []string{mail.ID, hook.ID} {
		if err := f.svc.SendTest(t.Context(), id); err == nil {
			t.Fatalf("send test %s: want an error", id)
		} else {
			errs = append(errs, err.Error())
		}
		d, err := f.svc.LastDelivery(t.Context(), id)
		if err != nil || d == nil {
			t.Fatalf("last delivery = %v, %v", d, err)
		}
		errs = append(errs, d.Error)
	}
	for _, e := range errs {
		if strings.Contains(e, testPassword) || strings.Contains(e, testSigning) {
			t.Errorf("error holds a secret: %q", e)
		}
		if !strings.Contains(e, "server said") {
			t.Errorf("error %q lost its text", e)
		}
		if n := len([]rune(e)); n > 300 {
			t.Errorf("error is %d characters, want at most 300", n)
		}
	}
	if logs := f.logs.String(); strings.Contains(logs, testPassword) || strings.Contains(logs, testSigning) {
		t.Errorf("logs hold a secret: %s", logs)
	}
}

func TestDispatcherDoesNotCountShutdown(t *testing.T) {
	f := newFixture(t)
	f.emailChannel("mail")
	ctx, cancel := context.WithCancel(t.Context())
	f.email.fail = func(int, catalog.Channel, Secrets) error {
		cancel()
		return context.Canceled
	}
	f.offline("k")
	if err := f.dispatcher().DispatchDue(ctx); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("dispatch: %v", err)
	}
	if r := f.rows()[0]; r.Status != "pending" || r.Attempts != 0 || r.LastError != "" {
		t.Fatalf("row = %+v, want untouched by a send cut by shutdown", r)
	}
}

func TestDispatcherRun(t *testing.T) {
	f := newFixture(t)
	f.emailChannel("mail")
	f.email.done = make(chan struct{}, 4)
	ticks := make(chan time.Time)
	d := &Dispatcher{Service: f.svc, Ticks: ticks}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()

	f.offline("k")
	ticks <- f.clk.Now()
	<-f.email.done
	f.offline("k2")
	ticks <- f.clk.Now()
	<-f.email.done
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
	if n := len(f.email.sends()); n != 2 {
		t.Fatalf("sends = %d", n)
	}
}

func TestSendTest(t *testing.T) {
	f := newFixture(t)
	f.svc.PublicURL = "https://hortix.example.com"
	mail := f.emailChannel("mail", "run_failed")
	hook := f.webhookChannel("hook", "de")
	if err := f.svc.SendTest(t.Context(), mail.ID); err != nil {
		t.Fatalf("send test: %v", err)
	}
	if err := f.svc.SendTest(t.Context(), hook.ID); err != nil {
		t.Fatalf("send test: %v", err)
	}
	m, h := f.email.sends(), f.hook.sends()
	if len(m) != 1 || m[0].Msg.Subject != "[Hortix] Test notification" || m[0].Secrets.Password != testPassword ||
		m[0].Channel.ID != mail.ID {
		t.Fatalf("mail sends = %+v", m)
	}
	if len(h) != 1 || h[0].Msg.Subject != "[Hortix] Testbenachrichtigung" || h[0].Secrets.SigningSecret != testSigning {
		t.Fatalf("hook sends = %+v", h)
	}
	if rows := f.rows(); len(rows) != 0 {
		t.Fatalf("a test send left outbox rows: %+v", rows)
	}
	if err := f.svc.SendTest(t.Context(), "ghost"); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("send test to an unknown channel = %v, want not found", err)
	}
	f.hook.fail = func(int, catalog.Channel, Secrets) error { return errBoom }
	err := f.svc.SendTest(t.Context(), hook.ID)
	var se *SendError
	if !errors.As(err, &se) || !strings.Contains(se.Error(), "boom") {
		t.Fatalf("send test error = %v, want a SendError", err)
	}
}

func TestDispatcherHoldsAFailingChannel(t *testing.T) {
	f := newFixture(t)
	f.emailChannel("mail")
	f.webhookChannel("hook", "en")
	f.email.fail = func(int, catalog.Channel, Secrets) error { return errBoom }
	f.offline("k1")
	f.offline("k2")
	f.offline("k3")
	f.dispatch()
	// The failing channel tries its oldest row only; the other channel is
	// not held up by it.
	if n := len(f.email.sends()); n != 1 {
		t.Fatalf("e-mail sends = %d, want 1", n)
	}
	if n := len(f.hook.sends()); n != 3 {
		t.Fatalf("webhook sends = %d, want 3", n)
	}
	f.dispatch()
	if n := len(f.email.sends()); n != 2 {
		t.Fatalf("e-mail sends after a 2nd tick = %d, want 2 (the next row)", n)
	}
}

func TestDispatcherFailsAnUnreadableRow(t *testing.T) {
	f := newFixture(t)
	f.emailChannel("mail")
	f.offline("k1")
	f.offline("k2")
	if _, err := f.db.Exec(`UPDATE notify_outbox SET event_json = '{' WHERE dedupe_key = 'k1'`); err != nil {
		t.Fatal(err)
	}
	f.dispatch()
	rows := f.rows()
	if rows[0].Status != "failed" || !strings.Contains(rows[0].LastError, "decode event") || rows[1].Status != "sent" {
		t.Fatalf("rows = %+v", rows)
	}
	if n := len(f.email.sends()); n != 1 {
		t.Fatalf("sends = %d, want 1", n)
	}
}

// expiringMarks hands out mark contexts that the test expires at will, so
// "the mark timeout elapsed during the send" needs no sleep.
type expiringMarks struct {
	mu      sync.Mutex
	cancels []context.CancelFunc
}

func (m *expiringMarks) new(ctx context.Context) (context.Context, context.CancelFunc) {
	c, cancel := context.WithCancel(context.WithoutCancel(ctx))
	m.mu.Lock()
	m.cancels = append(m.cancels, cancel)
	m.mu.Unlock()
	return c, cancel
}

// expire ends every mark context handed out so far.
func (m *expiringMarks) expire() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.cancels {
		c()
	}
}

func TestDispatcherRecordsASlowSend(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("fail=%v", fail), func(t *testing.T) {
			f := newFixture(t)
			f.emailChannel("mail")
			marks := &expiringMarks{}
			f.email.fail = func(int, catalog.Channel, Secrets) error {
				// The send outlasts any mark context made before it.
				marks.expire()
				if fail {
					return errBoom
				}
				return nil
			}
			f.offline("k")
			d := &Dispatcher{Service: f.svc, markContext: marks.new}
			if err := d.DispatchDue(t.Context()); err != nil {
				t.Fatal(err)
			}
			r := f.rows()[0]
			if r.Attempts != 1 {
				t.Fatalf("row = %+v, want the attempt recorded", r)
			}
			if fail && (r.Status != "pending" || !strings.Contains(r.LastError, "boom")) {
				t.Fatalf("row = %+v, want pending with the error", r)
			}
			if !fail && r.Status != "sent" {
				t.Fatalf("row = %+v, want sent", r)
			}
		})
	}
}

func TestDispatcherPassesTheRowID(t *testing.T) {
	f := newFixture(t)
	f.emailChannel("mail")
	f.email.fail = func(n int, _ catalog.Channel, _ Secrets) error {
		if n == 1 {
			return errBoom
		}
		return nil
	}
	f.offline("k")
	f.dispatch()
	f.clk.advance(time.Minute)
	f.dispatch()
	var id string
	if err := f.db.QueryRow(`SELECT id FROM notify_outbox`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	got := f.email.sends()
	if len(got) != 2 || got[0].Msg.ID != id || got[1].Msg.ID != id {
		t.Fatalf("message ids = %q, %q, want the row id %q on every attempt", got[0].Msg.ID, got[1].Msg.ID, id)
	}
	if err := f.svc.SendTest(t.Context(), f.rows()[0].ChannelID); err != nil {
		t.Fatal(err)
	}
	if tid := f.email.sends()[2].Msg.ID; tid == "" || tid == id {
		t.Fatalf("test send id = %q, want a fresh one", tid)
	}
}

func TestStoredErrorOmitsTheResponseBody(t *testing.T) {
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "no route for "+r.URL.Path) //nolint:gosec // test server echoes the path on purpose
	}))
	t.Cleanup(hook.Close)
	f := newFixture(t)
	f.svc.Senders["webhook"] = &WebhookSender{Client: hook.Client(), Version: "t"}
	ch, err := f.cat.CreateChannel(t.Context(), catalog.Channel{Name: "hook", Type: "webhook",
		Webhook: catalog.WebhookSettings{URL: hook.URL + "/token-5a7b"}})
	if err != nil {
		t.Fatal(err)
	}
	f.offline("k")
	f.dispatch()
	d, err := f.svc.LastDelivery(t.Context(), ch.ID)
	if err != nil || d == nil || !strings.Contains(d.Error, "500") || strings.Contains(d.Error, "token-5a7b") ||
		strings.Contains(d.Error, "no route") {
		t.Fatalf("last delivery = %+v, %v; want the status without the body", d, err)
	}
	if logs := f.logs.String(); strings.Contains(logs, "token-5a7b") {
		t.Fatalf("logs hold the URL path: %s", logs)
	}
	// The admin's test send shows the body excerpt.
	err = f.svc.SendTest(t.Context(), ch.ID)
	if err == nil || !strings.Contains(err.Error(), "no route for /token-5a7b") {
		t.Fatalf("send test error = %v, want the body excerpt", err)
	}
}
