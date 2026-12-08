package exclude_test

import (
	"testing"

	"github.com/noixdev/hortix/internal/exclude"
)

func TestMatch(t *testing.T) {
	tests := []struct {
		rel      string
		patterns []string
		want     bool
	}{
		{"cache", []string{"cache"}, true},
		{"cache/a/b", []string{"cache"}, true},
		{"cache/a/b", []string{"cache/**"}, true},
		{"x.log", []string{"*.log"}, true},
		{"sub/x.log", []string{"*.log"}, false},
		{"sub/x.log", []string{"**/*.log"}, true},
		{"cachex", []string{"cache"}, false},
		{"", []string{"**"}, false},
		{"a", nil, false},
	}
	for _, tt := range tests {
		if got := exclude.Match(tt.rel, tt.patterns); got != tt.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tt.rel, tt.patterns, got, tt.want)
		}
	}
}

func TestValidate(t *testing.T) {
	if err := exclude.Validate([]string{"a/**", "*.tmp"}); err != nil {
		t.Errorf("valid patterns: %v", err)
	}
	if err := exclude.Validate([]string{"ok", "[unclosed"}); err == nil || err.Error() != `invalid exclude pattern "[unclosed"` {
		t.Errorf("invalid pattern: err = %v", err)
	}
}

func TestLiteral(t *testing.T) {
	for _, p := range []string{"cache", "with space", `we*ird?[x]{a,b}\name`} {
		lit := exclude.Literal(p)
		if err := exclude.Validate([]string{lit}); err != nil {
			t.Fatalf("Literal(%q) = %q is invalid: %v", p, lit, err)
		}
		if !exclude.Match(p, []string{lit}) || !exclude.Match(p+"/child", []string{lit}) {
			t.Errorf("Literal(%q) = %q does not match the path and its children", p, lit)
		}
	}
	if exclude.Match("weXird", []string{exclude.Literal("we*ird")}) {
		t.Error("escaped * still matches as a wildcard")
	}
}
