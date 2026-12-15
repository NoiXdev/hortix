package notify

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// One agent's flood of alerts cannot starve another agent's: a tick takes
// the due rows round-robin per agent, so the victim's alert goes out in the
// first tick even behind more rows than a tick sends.
func TestDispatchIsFairPerAgent(t *testing.T) {
	f := newFixture(t)
	ch := f.emailChannel("mail")
	f.policy("fallback", true, ch.ID)
	noisy := f.agent("noisy", "app")
	victim := f.agent("victim", "db")
	for i := range batchSize * 2 {
		f.emit(Event{Kind: KindRunFailed, At: t0, AgentID: noisy, Job: "app"}, fmt.Sprintf("noisy-%d", i))
	}
	f.clk.advance(time.Second)
	f.emit(Event{Kind: KindRunFailed, At: t0, AgentID: victim, Job: "db"}, "victim")

	f.dispatch()
	sends := f.email.sends()
	if len(sends) != batchSize {
		t.Fatalf("sent %d, want a full tick of %d", len(sends), batchSize)
	}
	victimSent := false
	for _, s := range sends {
		if strings.Contains(s.Msg.Text, "victim") {
			victimSent = true
		}
	}
	if !victimSent {
		t.Fatal("the victim's alert waits behind the noisy agent's rows")
	}
}
