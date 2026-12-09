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
		p, fl, recent, err := f.svc.OutboxCounts(t.Context(), f.clk.Now().Add(-24*time.Hour))
		if err != nil || p != pending || fl != failed || recent > fl {
			t.Fatalf("OutboxCounts = %d, %d, %d, %v; want %d, %d", p, fl, recent, err, pending, failed)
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
	// Only failures whose last attempt is at or after since count as recent.
	for _, tt := range []struct {
		since time.Time
		want  int
	}{{time.Time{}, 2}, {f.clk.Now().Add(time.Hour), 0}} {
		if _, _, recent, err := f.svc.OutboxCounts(t.Context(), tt.since); err != nil || recent != tt.want {
			t.Fatalf("recent failures since %s = %d, %v; want %d", tt.since, recent, err, tt.want)
		}
	}
}
