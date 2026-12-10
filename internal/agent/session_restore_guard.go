package agent

import (
	"context"
	"errors"
	"sync"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
)

// writeStages are the restore stages from which on containers are stopped
// and data is being written.
var writeStages = map[string]bool{"stop": true, "restore_entry": true, "start": true}

// restoreGuard tracks the stage of one running restore and cancels it.
// The stage is updated and the cancel decision made under one lock, so a
// restore is either cancelled before it reports stop or given the drain.
// Once the restore has returned the guard cancels nothing: a shutdown that
// comes later did not cut the restore short.
type restoreGuard struct {
	mu       sync.Mutex
	stage    string
	cancel   context.CancelFunc
	shutdown bool
	done     bool
}

func (g *restoreGuard) reached(stage string) {
	g.mu.Lock()
	g.stage = stage
	g.mu.Unlock()
}

// returned records that the restore has returned.
func (g *restoreGuard) returned() {
	g.mu.Lock()
	g.done = true
	g.mu.Unlock()
}

// shutdownAction is what the guard did when the agent began shutting down.
type shutdownAction int

const (
	// shutdownCancelled: the restore was cancelled before its write phase.
	shutdownCancelled shutdownAction = iota
	// shutdownDrain: the restore is writing and gets the drain.
	shutdownDrain
	// shutdownTooLate: the restore had returned already.
	shutdownTooLate
)

// cancelUnlessWriting cancels the restore unless it has returned or is in
// its write phase, and reports what it did.
func (g *restoreGuard) cancelUnlessWriting() shutdownAction {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case g.done:
		return shutdownTooLate
	case writeStages[g.stage]:
		return shutdownDrain
	}
	g.shutdown = true
	g.cancel()
	return shutdownCancelled
}

// cancelNow cancels the restore unless it has returned and reports whether
// it did.
func (g *restoreGuard) cancelNow() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.done {
		return false
	}
	g.shutdown = true
	g.cancel()
	return true
}

func (g *restoreGuard) cancelledByShutdown() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.shutdown
}

// progressSender sends the progress of one restore from its own goroutine.
// report never blocks: it replaces a stage not sent yet, so on a stalled
// stream the hub gets the latest stage once the stream moves again.
type progressSender struct {
	s    *Session
	id   string
	wake chan struct{}
	quit chan struct{}
	done chan struct{}

	mu      sync.Mutex
	pending *agentpb.RestoreProgress
}

func (s *Session) startProgress(id string) *progressSender {
	p := &progressSender{s: s, id: id, wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{})}
	go p.loop()
	return p
}

func (p *progressSender) report(stage, detail string) {
	m := &agentpb.RestoreProgress{RestoreId: p.id, Stage: stage, Detail: detail, At: timestamppb.New(p.s.clock().Now())}
	p.mu.Lock()
	p.pending = m
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *progressSender) loop() {
	defer close(p.done)
	for {
		select {
		case <-p.wake:
			p.flush()
		case <-p.quit:
			p.flush()
			return
		}
	}
}

// flush sends the stage not sent yet, if any, bounded and best effort.
func (p *progressSender) flush() {
	p.mu.Lock()
	m := p.pending
	p.pending = nil
	p.mu.Unlock()
	if m == nil {
		return
	}
	err := p.s.sendBounded(&agentpb.AgentMessage{Body: &agentpb.AgentMessage_RestoreProgress{RestoreProgress: m}})
	if err != nil && !errors.Is(err, errNotConnected) {
		p.s.log().Warn("session: send restore progress", "restore_id", p.id, "stage", m.GetStage(), "err", err)
	}
}

// stop sends the last stage not sent yet and waits for the sender to end,
// so the result follows every progress message.
func (p *progressSender) stop() {
	close(p.quit)
	<-p.done
}
