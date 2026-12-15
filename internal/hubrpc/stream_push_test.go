package hubrpc

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/enroll"
)

// fakeServer is a stream whose sends are counted.
type fakeServer struct {
	agentpb.AgentService_AgentStreamServer
	sent  atomic.Int32
	delay time.Duration // each Send takes this long but completes
}

func (f *fakeServer) Send(*agentpb.HubMessage) error {
	time.Sleep(f.delay)
	f.sent.Add(1)
	return nil
}

// endingServer is a stream whose Send ends the stream (as an agent hanging up
// right after it received the message does) and then returns err.
type endingServer struct {
	agentpb.AgentService_AgentStreamServer
	end func()
	err error
}

func (e *endingServer) Send(*agentpb.HubMessage) error {
	e.end()
	return e.err
}

// TestSendResultWinsOverStreamEnd: a Send that finished reports its own
// outcome even when the stream context is done by the time the caller looks;
// "delivery unknown" is only for a Send still in flight.
func TestSendResultWinsOverStreamEnd(t *testing.T) {
	// One P: the send goroutine runs Send and posts its result before the
	// caller resumes, so the caller always finds both the result and the done
	// stream context ready and Go's select picks one of them at random.
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	sendErr := errors.New("transport closed")
	tests := []struct {
		name    string
		sendErr error
		want    error // nil means a clean send
	}{
		{name: "sent", sendErr: nil, want: nil},
		{name: "send failed", sendErr: sendErr, want: sendErr},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for i := range 200 {
				r := NewRegistry(time.Now)
				srv := &endingServer{err: tc.sendErr}
				ls, _ := r.register(context.Background(), uuid.New(), srv)
				srv.end = func() { ls.cancel(errors.New("agent hung up")) }
				err := ls.send(&agentpb.HubMessage{}, time.Minute)
				if errors.Is(err, ErrPushTimeout) || errors.Is(err, ErrAgentOffline) {
					t.Fatalf("attempt %d: send = %v, want the Send's own outcome", i, err)
				}
				if tc.want == nil && err != nil {
					t.Fatalf("attempt %d: send = %v, want nil", i, err)
				}
				if tc.want != nil && !errors.Is(err, tc.want) {
					t.Fatalf("attempt %d: send = %v, want %v", i, err, tc.want)
				}
			}
		})
	}
}

func TestPushAfterCutIsOffline(t *testing.T) {
	r := NewRegistry(time.Now)
	id := uuid.New()
	srv := &fakeServer{}
	r.register(context.Background(), id, srv)
	if err := r.Push(id, &agentpb.HubMessage{}); err != nil {
		t.Fatal(err)
	}
	r.Cut(id)
	// No Serve is running to deregister the stream: Cut itself must.
	if err := r.Push(id, &agentpb.HubMessage{}); !errors.Is(err, ErrAgentOffline) {
		t.Fatalf("Push after Cut = %v, want ErrAgentOffline", err)
	}
	if r.Online(id) {
		t.Error("Online after Cut")
	}
	if n := srv.sent.Load(); n != 1 {
		t.Errorf("sends = %d, want 1", n)
	}
}

func TestSendAfterCloseIsOffline(t *testing.T) {
	r := NewRegistry(time.Now)
	id := uuid.New()
	srv := &fakeServer{}
	ls, _ := r.register(context.Background(), id, srv)
	ls.close()
	if err := ls.send(&agentpb.HubMessage{}, time.Second); !errors.Is(err, ErrAgentOffline) {
		t.Fatalf("send on a closed stream = %v, want ErrAgentOffline", err)
	}
	if srv.sent.Load() != 0 {
		t.Error("closed stream still sent")
	}
}

// doneHandler reports how Serve ended.
type doneHandler struct {
	inner StreamHandler
	done  chan error
}

func (d doneHandler) Serve(ctx context.Context, a enroll.Agent, s agentpb.AgentService_AgentStreamServer) error {
	err := d.inner.Serve(ctx, a, s)
	d.done <- err
	return err
}

// fillWindow pushes 1 MiB policies to an agent that never reads until one
// Push blocks, and returns a channel with that Push's result.
func fillWindow(t *testing.T, se *streamEnv) <-chan error {
	t.Helper()
	payload := make([]byte, 1<<20)
	blocked := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		for {
			ch := make(chan error, 1)
			go func() {
				ch <- se.reg.Push(se.id, &agentpb.HubMessage{Body: &agentpb.HubMessage_Policy{Policy: &agentpb.Policy{Payload: payload}}})
			}()
			select {
			case err := <-ch:
				if err != nil {
					result <- err
					close(blocked)
					return
				}
			case <-time.After(500 * time.Millisecond):
				close(blocked)
				result <- <-ch
				return
			}
		}
	}()
	select {
	case <-blocked:
	case <-time.After(20 * time.Second):
		t.Fatal("no Push ever blocked")
	}
	return result
}

func TestCutEndsStreamWithBlockedPush(t *testing.T) {
	se := newStreamEnv(t, newFakeSink())
	dh := doneHandler{inner: se.handler, done: make(chan error, 1)}
	se.sw.set(dh)
	_ = se.connected(t) // never Recv
	fillWindow(t, se)
	se.reg.Cut(se.id)
	select {
	case err := <-dh.done:
		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("Serve returned %v, want Unauthenticated", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return within 5s of Cut: stuck behind a blocked Send")
	}
}

func TestPushTimesOutOnStuckAgent(t *testing.T) {
	se := newStreamEnv(t, newFakeSink())
	se.reg.pushTimeout = 300 * time.Millisecond
	dh := doneHandler{inner: se.handler, done: make(chan error, 1)}
	se.sw.set(dh)
	_ = se.connected(t) // never Recv
	result := fillWindow(t, se)
	select {
	case err := <-result:
		if !errors.Is(err, ErrPushTimeout) {
			t.Fatalf("blocked Push = %v, want ErrPushTimeout", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Push did not time out")
	}
	select {
	case err := <-dh.done:
		if status.Code(err) != codes.ResourceExhausted || status.Convert(err).Message() != "agent not reading" {
			t.Fatalf("Serve returned %v, want ResourceExhausted \"agent not reading\"", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not end after the Push timeout")
	}
}

func TestCutEndsStreamBlockedInResultAck(t *testing.T) {
	se := newStreamEnv(t, newFakeSink())
	dh := doneHandler{inner: se.handler, done: make(chan error, 1)}
	se.sw.set(dh)
	s := se.connected(t) // never Recv
	fillWindow(t, se)
	if err := s.Send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_RunResult{RunResult: &agentpb.RunResult{RunId: "r1"}}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-se.sink.got:
	case <-time.After(wait):
		t.Fatal("RunResult not dispatched")
	}
	time.Sleep(200 * time.Millisecond) // let Serve reach its ResultAck send
	se.reg.Cut(se.id)
	select {
	case err := <-dh.done:
		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("Serve returned %v, want Unauthenticated", err)
		}
	case <-time.After(wait):
		t.Fatal("Serve stuck after Cut: handler blocked in its own ResultAck send")
	}
}

func TestQueuedPushesDoNotCancelHealthyStream(t *testing.T) {
	r := NewRegistry(time.Now)
	r.pushTimeout = 200 * time.Millisecond
	id := uuid.New()
	srv := &fakeServer{delay: 150 * time.Millisecond} // slow but completing
	_, ctx := r.register(context.Background(), id, srv)
	errs := make(chan error, 4)
	for range 4 {
		go func() { errs <- r.Push(id, &agentpb.HubMessage{}) }()
	}
	var timeouts int
	for range 4 {
		switch err := <-errs; {
		case err == nil:
		case errors.Is(err, ErrPushTimeout):
			timeouts++
		default:
			t.Fatalf("Push = %v", err)
		}
	}
	if timeouts == 0 {
		t.Error("no Push timed out while queued; the test does not exercise the wait bound")
	}
	if ctx.Err() != nil {
		t.Fatalf("a Push that only waited cancelled the stream: %v", context.Cause(ctx))
	}
	if !r.Online(id) {
		t.Error("stream no longer registered")
	}
}

// TestResultAckTimeoutKeepsStream: a ResultAck that waited out the push
// timeout behind other sends (the stream itself is healthy) must not end the
// stream; the result is stored and the agent re-sends it from its outbox.
func TestResultAckTimeoutKeepsStream(t *testing.T) {
	se := newStreamEnv(t, newFakeSink())
	se.reg.pushTimeout = 200 * time.Millisecond
	s := se.connected(t)

	// Hold the stream's send lock so the ack can only time out while queued.
	se.reg.mu.Lock()
	ls := se.reg.streams[se.id][0]
	se.reg.mu.Unlock()
	ls.sendMu.Lock()
	if err := s.Send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_RunResult{RunResult: &agentpb.RunResult{RunId: "r1"}}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-se.sink.got:
	case <-time.After(wait):
		t.Fatal("RunResult not dispatched")
	}
	deadline := time.Now().Add(wait)
	for !strings.Contains(se.log.String(), "level=WARN") {
		if time.Now().After(deadline) {
			ls.sendMu.Unlock()
			t.Fatalf("no warning for the undelivered ack:\n%s", se.log.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	ls.sendMu.Unlock()

	// The stream lives on: the next message is dispatched.
	if err := s.Send(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_Heartbeat{Heartbeat: &agentpb.Heartbeat{Version: "v2"}}}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-se.sink.got:
		if got != "Seen" {
			t.Fatalf("dispatched %s, want Seen", got)
		}
	case <-time.After(wait):
		t.Fatalf("stream ended after the ack timed out:\n%s", se.log.String())
	}
	if !se.reg.Online(se.id) {
		t.Error("agent offline after the ack timed out")
	}
	logged := se.log.String()
	for _, want := range []string{"agent_id=" + se.id.String(), "run_id=r1"} {
		if !strings.Contains(logged, want) {
			t.Errorf("warning lacks %q:\n%s", want, logged)
		}
	}
	if strings.Contains(logged, "level=ERROR") {
		t.Errorf("ack timeout logged as an error:\n%s", logged)
	}
}

// TestOnlineSince: an agent is online since its newest live stream
// registered, at the registry's clock.
func TestOnlineSince(t *testing.T) {
	t1 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	now := t1
	r := NewRegistry(func() time.Time { return now })
	id := uuid.New()
	if _, ok := r.OnlineSince(id); ok {
		t.Fatal("OnlineSince of an agent without a stream: online")
	}
	first, _ := r.register(context.Background(), id, &fakeServer{})
	if got, ok := r.OnlineSince(id); !ok || !got.Equal(t1) {
		t.Fatalf("OnlineSince = %s, %v; want %s, true", got, ok, t1)
	}
	now = t1.Add(time.Minute)
	if got, _ := r.OnlineSince(id); !got.Equal(t1) {
		t.Errorf("OnlineSince moved with the clock to %s", got)
	}
	// A reconnect before the old stream ended: the newest stream counts.
	second, _ := r.register(context.Background(), id, &fakeServer{})
	if got, ok := r.OnlineSince(id); !ok || !got.Equal(t1.Add(time.Minute)) {
		t.Errorf("OnlineSince with two streams = %s, %v; want %s", got, ok, t1.Add(time.Minute))
	}
	r.deregister(id, first)
	if got, ok := r.OnlineSince(id); !ok || !got.Equal(t1.Add(time.Minute)) {
		t.Errorf("OnlineSince after the old stream ended = %s, %v; want %s", got, ok, t1.Add(time.Minute))
	}
	r.deregister(id, second)
	if _, ok := r.OnlineSince(id); ok {
		t.Error("OnlineSince after the last stream ended: online")
	}
}
