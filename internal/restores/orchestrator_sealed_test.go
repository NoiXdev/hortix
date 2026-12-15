package restores

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/catalog"
	"github.com/noixdev/hortix/internal/target"
	"github.com/noixdev/hortix/internal/target/targetfake"
	"google.golang.org/protobuf/proto"
)

// sealedTarget is "s3-main" of the orchestrator tests. Each archive is
// sealed on its first read to the hub key (when kept)
// and e.recipients, so a test sets up its keys before it plans or starts.
type sealedTarget struct {
	*targetfake.Target
	t       *testing.T
	e       *orchEnv
	mu      sync.Mutex
	missing map[string]bool // keys never sealed: they are not on the target
}

func (s *sealedTarget) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.Data(key); !ok && strings.HasSuffix(key, ".tar.zst.age") && !s.missing[key] {
		s.Seed(key, s.e.seal(s.t, "archive "+key), t0)
	}
	return s.Target.Get(ctx, key)
}

// seal encrypts payload to the hub key (when kept) and e.recipients.
func (e *orchEnv) seal(t *testing.T, payload string) []byte {
	t.Helper()
	rs := append([]age.Recipient(nil), e.recipients...)
	if e.hubKey != nil {
		rs = append(rs, e.hubKey.Recipient())
	}
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, rs...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, payload); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// opens reports whether fileKey decrypts sealed.
func opens(fileKey, sealed []byte) bool {
	id, err := archive.FileKeyIdentity(fileKey)
	if err != nil {
		return false
	}
	r, err := age.Decrypt(bytes.NewReader(sealed), id)
	if err != nil {
		return false
	}
	_, err = io.ReadAll(r)
	return err == nil
}

// opensArchive reports whether fileKey decrypts the archive at key on
// s3-main.
func (e *orchEnv) opensArchive(t *testing.T, fileKey []byte, key string) bool {
	t.Helper()
	data, ok := e.main.Data(key)
	if !ok {
		t.Fatalf("archive %s was never read from s3-main", key)
	}
	return opens(fileKey, data)
}

// withSealedTarget adds s3-main to the lister's catalogue and targets.
func (e *orchEnv) withSealedTarget(t *testing.T) {
	e.main = &sealedTarget{Target: targetfake.New("s3-main"), t: t, e: e}
	cat := e.lister.Catalog.(*fakeCatalog)
	cat.targets = append(cat.targets, catalog.Target{ID: "s3-main", Name: "main"})
	inner := e.lister.Targets
	e.lister.Targets = func(spec *agentpb.TargetSpec) (target.Target, error) {
		if spec.GetId() == "s3-main" {
			return e.main, nil
		}
		return inner(spec)
	}
}

// TestHubKeyNeverLeavesTheHub: no message to an agent carries the hub key,
// and the file key it gets opens the restored archive only, not another
// archive sealed to the hub key (finding 6).
func TestHubKeyNeverLeavesTheHub(t *testing.T) {
	ctx := context.Background()
	e := newOrchEnv(t)
	e.hubKey = newIdentity(t)
	r, err := e.o.Plan(ctx, e.request(e.unknown, ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.o.Planned(ctx, e.agent, planned(r.ID, "")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.o.Start(ctx, r.ID, ""); err != nil {
		t.Fatal(err)
	}
	other := e.seal(t, "another host's archive")
	var keys [][]byte
	for _, m := range e.push.sent() {
		raw, err := proto.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(e.hubKey.String())) || strings.Contains(m.String(), "AGE-SECRET") {
			t.Fatalf("a pushed message carries the hub key: %v", m)
		}
		if k := m.GetRestorePlan().GetFileKey(); k != nil {
			keys = append(keys, k)
		}
		if k := m.GetRestoreRun().GetFileKey(); k != nil {
			keys = append(keys, k)
		}
	}
	if len(keys) != 2 {
		t.Fatalf("file keys pushed = %d, want one with the plan and one with the run", len(keys))
	}
	for _, k := range keys {
		if !e.opensArchive(t, k, e.unknown) {
			t.Error("the file key does not open the restored archive")
		}
		if opens(k, other) {
			t.Error("the file key opens another archive sealed to the hub key")
		}
	}
}

// TestPlanFileKeyFailures: an archive the hub cannot read the header of is
// refused before any message goes to the agent.
func TestPlanFileKeyFailures(t *testing.T) {
	tests := []struct {
		name  string
		setup func(e *orchEnv)
		check func(t *testing.T, err error)
	}{
		{"archive gone", func(e *orchEnv) { e.main.missing = map[string]bool{e.unknown: true} },
			func(t *testing.T, err error) {
				var inv *InvalidError
				if !errors.As(err, &inv) || inv.Field != "archive_key" {
					t.Errorf("err = %v, want InvalidError(archive_key)", err)
				}
			}},
		{"not an archive", func(e *orchEnv) { e.main.Seed(e.unknown, []byte("garbage"), t0) },
			func(t *testing.T, err error) {
				var inv *InvalidError
				if !errors.As(err, &inv) || inv.Field != "archive_key" {
					t.Errorf("err = %v, want InvalidError(archive_key)", err)
				}
			}},
		{"target fails", func(e *orchEnv) { e.main.SetErr("get", errors.New("connection refused")) },
			func(t *testing.T, err error) {
				if !errors.Is(err, ErrTargetUnreadable) {
					t.Errorf("err = %v, want ErrTargetUnreadable", err)
				}
			}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newOrchEnv(t)
			e.hubKey = newIdentity(t)
			tc.setup(e)
			_, err := e.o.Plan(context.Background(), e.request(e.unknown, ""))
			tc.check(t, err)
			if n := len(e.push.sent()); n != 0 {
				t.Errorf("pushed %d messages", n)
			}
		})
	}
}
