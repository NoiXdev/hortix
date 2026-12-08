package hubkey

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/secretbox"
	"github.com/noixdev/hortix/internal/store"
)

func setup(t *testing.T) (context.Context, *store.Store, *secretbox.Box) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return ctx, st, secretbox.New([32]byte{1, 2, 3})
}

func TestEnsureStable(t *testing.T) {
	ctx, st, box := setup(t)
	first, err := Ensure(ctx, st, box)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if !strings.HasPrefix(first.Recipient, "age1") {
		t.Fatalf("recipient = %q, want age1 prefix", first.Recipient)
	}
	second, err := Ensure(ctx, st, box)
	if err != nil || second != first {
		t.Fatalf("second Ensure = %+v, %v, want %+v", second, err, first)
	}
	shown, ok, err := st.Setting(ctx, "hubkey.shown")
	if err != nil || !ok || string(shown) != "false" {
		t.Errorf("hubkey.shown = %q, %v, %v, want false", shown, ok, err)
	}

	t.Run("concurrent first start agrees on one key", func(t *testing.T) {
		ctx, st, box := setup(t)
		const n = 8
		got := make([]Key, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got[i], errs[i] = Ensure(ctx, st, box)
			}()
		}
		wg.Wait()
		for i := range n {
			if errs[i] != nil || got[i] != got[0] || got[i].Recipient == "" {
				t.Fatalf("Ensure[%d] = %+v, %v, want %+v", i, got[i], errs[i], got[0])
			}
		}
		id, err := RevealOnce(ctx, st, box)
		if err != nil {
			t.Fatalf("RevealOnce: %v", err)
		}
		parsed, err := age.ParseX25519Identity(id)
		if err != nil || parsed.Recipient().String() != got[0].Recipient {
			t.Errorf("stored identity does not match the agreed recipient")
		}
	})

	t.Run("adopts a pre-existing identity", func(t *testing.T) {
		ctx, st, box := setup(t)
		pre, err := age.GenerateX25519Identity() //nolint:staticcheck // SA1019: X25519 is mandated by spec 6.3
		if err != nil {
			t.Fatal(err)
		}
		sealed, err := box.Seal([]byte(pre.String()), []byte("hubkey"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.CreateSetting(ctx, "hubkey.identity", sealed); err != nil {
			t.Fatal(err)
		}
		k, err := Ensure(ctx, st, box)
		if err != nil || k.Recipient != pre.Recipient().String() {
			t.Fatalf("Ensure = %+v, %v, want recipient %s", k, err, pre.Recipient())
		}
	})
}

func TestRevealOnce(t *testing.T) {
	ctx, st, box := setup(t)
	key, err := Ensure(ctx, st, box)
	if err != nil {
		t.Fatal(err)
	}
	id, err := RevealOnce(ctx, st, box)
	if err != nil {
		t.Fatalf("RevealOnce: %v", err)
	}
	parsed, err := age.ParseX25519Identity(id)
	if err != nil || parsed.Recipient().String() != key.Recipient {
		t.Fatalf("revealed identity does not match recipient: %v", err)
	}
	if _, err := RevealOnce(ctx, st, box); !errors.Is(err, ErrAlreadyShown) {
		t.Errorf("second RevealOnce err = %v, want ErrAlreadyShown", err)
	}

	t.Run("concurrent calls reveal at most once", func(t *testing.T) {
		ctx, st, box := setup(t)
		if _, err := Ensure(ctx, st, box); err != nil {
			t.Fatal(err)
		}
		const n = 16
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = RevealOnce(ctx, st, box)
			}()
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case !errors.Is(err, ErrAlreadyShown):
				t.Errorf("unexpected error: %v", err)
			}
		}
		if ok != 1 {
			t.Errorf("%d successful reveals, want exactly 1", ok)
		}
	})
}

func TestRecipientsMergeConfig(t *testing.T) {
	ctx, st, box := setup(t)
	if _, err := Recipients(ctx, st, nil); err == nil {
		t.Fatal("Recipients before Ensure must fail")
	}
	key, err := Ensure(ctx, st, box)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name  string
		extra []string
		want  []string
	}{
		{"no extras", nil, []string{key.Recipient}},
		{"merged, trimmed, deduplicated and sorted",
			[]string{" age1zzz ", "age1aaa", "age1zzz", key.Recipient, ""},
			sorted(key.Recipient, "age1aaa", "age1zzz")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Recipients(ctx, st, tt.extra)
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Recipients = %v, %v, want %v", got, err, tt.want)
			}
		})
	}
}

func sorted(s ...string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestForget(t *testing.T) {
	ctx, st, box := setup(t)
	key, err := Ensure(ctx, st, box)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Identity(ctx, st, box); err != nil {
		t.Fatalf("Identity before Forget: %v", err)
	}
	for i := range 2 { // idempotent
		if err := Forget(ctx, st); err != nil {
			t.Fatalf("Forget #%d: %v", i, err)
		}
	}
	if _, err := Identity(ctx, st, box); !errors.Is(err, ErrNotKept) {
		t.Errorf("Identity err = %v, want ErrNotKept", err)
	}
	if _, err := RevealOnce(ctx, st, box); !errors.Is(err, ErrNotKept) {
		t.Errorf("RevealOnce err = %v, want ErrNotKept", err)
	}
	again, err := Ensure(ctx, st, box)
	if err != nil || again != key {
		t.Errorf("Ensure after Forget = %+v, %v, want unchanged %+v", again, err, key)
	}
	if _, ok, _ := st.Setting(ctx, "hubkey.identity"); ok {
		t.Error("Ensure after Forget regenerated the identity")
	}
	rs, err := Recipients(ctx, st, nil)
	if err != nil || len(rs) != 1 || rs[0] != key.Recipient {
		t.Errorf("Recipients after Forget = %v, %v", rs, err)
	}

	t.Run("NotKept wins over AlreadyShown", func(t *testing.T) {
		ctx, st, box := setup(t)
		if _, err := Ensure(ctx, st, box); err != nil {
			t.Fatal(err)
		}
		if _, err := RevealOnce(ctx, st, box); err != nil {
			t.Fatal(err)
		}
		if err := Forget(ctx, st); err != nil {
			t.Fatal(err)
		}
		if _, err := RevealOnce(ctx, st, box); !errors.Is(err, ErrNotKept) {
			t.Errorf("err = %v, want ErrNotKept", err)
		}
	})
}

func TestIdentitySealed(t *testing.T) {
	ctx, st, box := setup(t)
	if _, err := Ensure(ctx, st, box); err != nil {
		t.Fatal(err)
	}
	raw, ok, err := st.Setting(ctx, "hubkey.identity")
	if err != nil || !ok {
		t.Fatalf("identity setting: %v, %v", ok, err)
	}
	if bytes.Contains(raw, []byte("AGE-SECRET-KEY")) {
		t.Error("stored identity contains plaintext key material")
	}
	if _, err := box.Open(raw, []byte("other")); err == nil {
		t.Error("identity opened under the wrong AAD")
	}
	id, err := Identity(ctx, st, box)
	if err != nil || id == nil {
		t.Fatalf("Identity = %v, %v", id, err)
	}
	if _, err := Identity(ctx, st, secretbox.New([32]byte{9})); err == nil {
		t.Error("Identity opened under the wrong master key")
	} else if strings.Contains(err.Error(), "AGE-SECRET-KEY") {
		t.Error("error leaks key material")
	}
}
