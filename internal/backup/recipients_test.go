package backup

import (
	"slices"
	"strings"
	"testing"

	"filippo.io/age"
)

// noString is a recipient kind without a text form.
type noString struct{ age.Recipient }

func TestRecipientStrings(t *testing.T) {
	x, err := age.GenerateX25519Identity() //nolint:staticcheck // X25519 is the default recipient kind and must keep working
	if err != nil {
		t.Fatal(err)
	}
	h, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		in      []age.Recipient
		want    []string
		wantErr string
	}{
		{"in order", []age.Recipient{h.Recipient(), x.Recipient()}, []string{h.Recipient().String(), x.Recipient().String()}, ""},
		{"none", nil, nil, ""},
		{"no text form", []age.Recipient{x.Recipient(), noString{x.Recipient()}}, nil, "recipient 1 has no text form"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := RecipientStrings(tt.in)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || !slices.Equal(got, tt.want) {
				t.Fatalf("RecipientStrings = %v, %v; want %v", got, err, tt.want)
			}
		})
	}
}
