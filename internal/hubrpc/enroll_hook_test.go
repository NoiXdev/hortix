package hubrpc

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/noixdev/hortix/internal/agentpb"
)

// The Enrolled hook hears of every successful enrolment, a namesake of an
// enrolled agent included, and of no refused one.
func TestEnrollRunsEnrolledHook(t *testing.T) {
	var (
		mu  sync.Mutex
		got []string
	)
	e := newEnvWith(t, func(d *Deps) {
		d.Enrolled = func(_ context.Context, id uuid.UUID) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, id.String())
		}
	})
	heard := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
	_, first, _ := e.enrolled(t, "shop")
	if want := []string{first.GetAgentId()}; !slices.Equal(heard(), want) {
		t.Fatalf("hook calls = %v, want %v", heard(), want)
	}

	_, csr := newCSR(t)
	refused := []*agentpb.EnrollRequest{
		{Token: "nonsense-token-value", CsrPem: csr, Name: "shop"},
		{Token: e.token(t), CsrPem: []byte("nope"), Name: "shop"},
		{Token: e.token(t), CsrPem: csr, Name: "a\nb"},
	}
	for _, req := range refused {
		if _, err := e.dial(t).Enroll(context.Background(), req); err == nil {
			t.Fatalf("enroll %q: want an error", req.GetName())
		}
	}
	if want := []string{first.GetAgentId()}; !slices.Equal(heard(), want) {
		t.Fatalf("hook calls after refused enrolments = %v, want %v", heard(), want)
	}

	_, second, _ := e.enrolled(t, "shop")
	if want := []string{first.GetAgentId(), second.GetAgentId()}; !slices.Equal(heard(), want) {
		t.Fatalf("hook calls = %v, want %v", heard(), want)
	}
}
