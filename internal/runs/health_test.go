package runs

import "testing"

func TestHealth(t *testing.T) {
	run := func(s Status) *Run { return &Run{Status: s} }
	tests := []struct {
		name     string
		last     *Run
		revoked  bool
		problems bool
		want     string
	}{
		{"no run", nil, false, false, HealthUnknown},
		{"revoked", run(StatusOK), true, false, HealthUnknown},
		{"failed", run(StatusFailed), false, false, HealthFailed},
		{"missed", run(StatusMissed), false, false, HealthFailed},
		{"partial", run(StatusPartial), false, false, HealthWarning},
		{"skipped busy", run(StatusSkippedBusy), false, false, HealthWarning},
		{"ok with problems", run(StatusOK), false, true, HealthWarning},
		{"ok", run(StatusOK), false, false, HealthOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Health(tt.last, tt.revoked, tt.problems); got != tt.want {
				t.Errorf("Health = %q, want %q", got, tt.want)
			}
		})
	}
}
