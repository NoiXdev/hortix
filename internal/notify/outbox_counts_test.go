package notify

import (
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/catalog"
)

func TestOutboxCounts(t *testing.T) {
	f := newFixture(t)
	f.emailChannel("mail")
	want := func(pending, failed int) {
		t.Helper()
		p, fl, err := f.svc.OutboxCounts(t.Context())
		if err != nil || p != pending || fl != failed {
			t.Fatalf("OutboxCounts = %d, %d, %v; want %d, %d", p, fl, err, pending, failed)
		}
	}
	want(0, 0)
	f.offline("k1")
	f.offline("k2")
	want(2, 0)
	f.dispatch()
	want(0, 0)
	f.email.fail = func(int, catalog.Channel, Secrets) error { return errBoom }
	f.offline("k3")
	f.offline("k4")
	for range 12 {
		f.dispatch()
		f.clk.advance(7 * time.Hour)
	}
	want(0, 2)
	f.email.fail = nil
	f.offline("k5")
	want(1, 2)
}
