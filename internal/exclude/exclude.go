// Package exclude matches hortix.exclude glob patterns (doublestar syntax)
// against paths relative to a copied volume or path root. Backups use it to
// leave paths out of an archive and restores to keep those paths in place.
package exclude

import (
	"fmt"
	"path"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// Validate returns an error naming the first invalid pattern.
func Validate(patterns []string) error {
	for _, p := range patterns {
		if !doublestar.ValidatePattern(p) {
			return fmt.Errorf("invalid exclude pattern %q", p)
		}
	}
	return nil
}

// Match reports whether rel or any of its parent directories matches one of
// patterns, so excluding a directory covers everything inside it. The empty
// path (the root itself) never matches.
func Match(rel string, patterns []string) bool {
	if rel == "" || len(patterns) == 0 {
		return false
	}
	for p := rel; p != "." && p != "/"; p = path.Dir(p) {
		for _, pat := range patterns {
			if ok, _ := doublestar.Match(pat, p); ok {
				return true
			}
		}
	}
	return false
}

// Literal returns a pattern that matches exactly p: glob metacharacters are
// escaped with a backslash.
func Literal(p string) string {
	var b strings.Builder
	for _, r := range p {
		if strings.ContainsRune(`\*?[]{}`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
