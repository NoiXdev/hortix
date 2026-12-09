package hubserver

import "testing"

func TestSetupHint(t *testing.T) {
	tests := []struct {
		publicURL string
		want      string
	}{
		{"https://hortix.example.com", "https://hortix.example.com/setup"},
		{"https://hortix.example.com/", "https://hortix.example.com/setup"},
		// Without a public URL the hub cannot know its address.
		{"", "/setup on the web UI"},
	}
	for _, tt := range tests {
		if got := setupHint(tt.publicURL); got != tt.want {
			t.Errorf("setupHint(%q) = %q, want %q", tt.publicURL, got, tt.want)
		}
	}
}
