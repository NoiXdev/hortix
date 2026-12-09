package api

import (
	"bytes"
	"context"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/hubkey"
	"github.com/noixdev/hortix/internal/notify"
)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fakeRegistry is a stream registry with settable online agents and push
// outcome.
type fakeRegistry struct {
	mu      sync.Mutex
	online  map[uuid.UUID]bool
	pushErr error
	pushed  []*agentpb.HubMessage
}

func (r *fakeRegistry) Online(id uuid.UUID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.online[id]
}

func (r *fakeRegistry) Push(_ uuid.UUID, m *agentpb.HubMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pushErr != nil {
		return r.pushErr
	}
	r.pushed = append(r.pushed, m)
	return nil
}

func (r *fakeRegistry) setOnline(id uuid.UUID, on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.online[id] = on
}

func (r *fakeRegistry) setPushErr(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pushErr = err
}

func (r *fakeRegistry) lastPush() *agentpb.HubMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pushed) == 0 {
		return nil
	}
	return r.pushed[len(r.pushed)-1]
}

// fakePusher signals every push on its channel: an agent id, or "all".
type fakePusher struct{ calls chan string }

func (p *fakePusher) PushAgent(_ context.Context, id uuid.UUID) error {
	p.calls <- id.String()
	return nil
}

func (p *fakePusher) PushAll(context.Context) error {
	p.calls <- "all"
	return nil
}

// fakeHubKey reveals hubIdentity once, or never when it is not kept.
type fakeHubKey struct {
	mu      sync.Mutex
	shown   bool
	notKept bool
}

func (k *fakeHubKey) Recipients(context.Context) ([]string, error) {
	return []string{"age1hubrecipient", "age1extrarecipient"}, nil
}

func (k *fakeHubKey) RevealOnce(context.Context) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	switch {
	case k.notKept:
		return "", hubkey.ErrNotKept
	case k.shown:
		return "", hubkey.ErrAlreadyShown
	}
	k.shown = true
	return hubIdentity, nil
}

// syncBuf is a goroutine-safe log sink.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// fakeSender is a notification sender whose error the test sets.
type fakeSender struct {
	mu    sync.Mutex
	err   error
	sends []notify.Message
}

func (s *fakeSender) Send(_ context.Context, _ catalog.Channel, _ notify.Secrets, msg notify.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sends = append(s.sends, msg)
	return s.err
}

func (s *fakeSender) setErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

func (s *fakeSender) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sends)
}
