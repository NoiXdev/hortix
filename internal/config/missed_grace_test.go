package config

import (
	"strings"
	"testing"
	"time"
)

func TestMissedGraceConfig(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		env     map[string]string
		want    time.Duration
		wantErr string
	}{
		{name: "default", yaml: "hub:\n  listen: \":8080\"\n", want: 30 * time.Minute},
		{name: "from the file", yaml: "hub:\n  missed_grace: 10m\n", want: 10 * time.Minute},
		{name: "the minimum", yaml: "hub:\n  missed_grace: 5m\n", want: 5 * time.Minute},
		{name: "below the minimum", yaml: "hub:\n  missed_grace: 4m\n", wantErr: "hub.missed_grace: must be at least 5m0s"},
		{name: "negative", yaml: "hub:\n  missed_grace: -1h\n", wantErr: "hub.missed_grace: must be at least 5m0s"},
		{name: "not a duration", yaml: "hub:\n  missed_grace: soon\n", wantErr: "hub.missed_grace: must be a duration"},
		{name: "from the environment", yaml: "hub:\n  missed_grace: 10m\n",
			env: map[string]string{"HORTIX_HUB_MISSED_GRACE": "45m"}, want: 45 * time.Minute},
		{name: "bad environment value", env: map[string]string{"HORTIX_HUB_MISSED_GRACE": "later"},
			wantErr: "HORTIX_HUB_MISSED_GRACE"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Load("/c.yml", true, mapEnv(tt.env), mapFS(map[string]string{"/c.yml": tt.yaml}))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Load err = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if f.Hub.MissedGrace != tt.want {
				t.Errorf("missed_grace = %s, want %s", f.Hub.MissedGrace, tt.want)
			}
		})
	}
}
