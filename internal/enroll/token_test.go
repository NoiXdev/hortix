package enroll

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestTokenFormatParse(t *testing.T) {
	tok := Token{ID: uuid.New(), Secret: bytes.Repeat([]byte{7}, 32)}
	tok.CAPin[0], tok.CAPin[31] = 1, 2
	s := Format(tok)
	if !strings.HasPrefix(s, "hxa1.") || strings.Count(s, ".") != 3 || strings.ContainsAny(s, "=+/ ") {
		t.Fatalf("format = %q", s)
	}
	parts := strings.Split(s, ".")

	tests := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{"valid", s, false},
		{"surrounding whitespace", "  " + s + "\n", false},
		{"empty", "", true},
		{"no dots", "hxa1", true},
		{"wrong prefix", "pxa1." + strings.Join(parts[1:], "."), true},
		{"too few parts", strings.Join(parts[:3], "."), true},
		{"too many parts", s + ".x", true},
		{"bad base64 id", strings.Join([]string{parts[0], "!!!", parts[2], parts[3]}, "."), true},
		{"short id", strings.Join([]string{parts[0], parts[1][:10], parts[2], parts[3]}, "."), true},
		{"short secret", strings.Join([]string{parts[0], parts[1], parts[2][:10], parts[3]}, "."), true},
		{"short pin", strings.Join([]string{parts[0], parts[1], parts[2], parts[3][:10]}, "."), true},
		{"padded", strings.Join([]string{parts[0], parts[1], parts[2], parts[3] + "="}, "."), true},
		{"non-canonical trailing bits", strings.Join([]string{parts[0], parts[1], parts[2], parts[3][:len(parts[3])-1] + "B"}, "."), true},
		{"empty parts", "hxa1...", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.in)
			if tt.wantErr {
				if !errors.Is(err, ErrMalformed) {
					t.Fatalf("err = %v, want ErrMalformed", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != tok.ID || !bytes.Equal(got.Secret, tok.Secret) || got.CAPin != tok.CAPin {
				t.Errorf("round trip mismatch")
			}
		})
	}
}
