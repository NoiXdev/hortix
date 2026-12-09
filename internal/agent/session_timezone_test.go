package agent

import "testing"

func TestSessionSendsTimezone(t *testing.T) {
	tests := []struct {
		name       string
		agentZone  string
		policyZone string // "" with havePolicy: a policy without a zone
		havePolicy bool
		want       string
	}{
		{"agent zone without a policy", "Europe/Berlin", "", false, "Europe/Berlin"},
		{"agent zone when the policy has none", "Europe/Berlin", "", true, "Europe/Berlin"},
		{"the policy zone wins", "Europe/Berlin", "America/New_York", true, "America/New_York"},
		{"no zone at all", "", "", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSessionEnv(t)
			e.sess.Timezone = tt.agentZone
			if tt.havePolicy {
				p := sessionPolicy("r1")
				p.Timezone = tt.policyZone
				e.current.Store(p)
			}
			e.discovered(blogJobs("pg"), nil)
			e.start(t)
			e.expect(t, "connect", "inventory")
			got := e.sink.lastInventory()
			if got.GetTimezone() != tt.want {
				t.Errorf("inventory timezone = %q, want %q", got.GetTimezone(), tt.want)
			}
			if len(got.GetJobs()) != 1 {
				t.Errorf("inventory jobs = %v, want the discovered job", got.GetJobs())
			}
		})
	}
}

// TestSessionResendsInventoryOnZoneChange: a policy that changes the zone is
// reported by the next discovery pass even when the jobs did not change.
func TestSessionResendsInventoryOnZoneChange(t *testing.T) {
	e := newSessionEnv(t)
	e.sess.Timezone = "Europe/Berlin"
	e.discovered(blogJobs("pg"), nil)
	e.start(t)
	e.expect(t, "connect", "inventory")
	p := sessionPolicy("r2")
	p.Timezone = "Asia/Tokyo"
	e.push(t, policyMessage(t, p))
	e.expect(t, "policy-ack r2")
	e.discovered(blogJobs("pg"), nil)
	e.expect(t, "inventory")
	if got := e.sink.lastInventory().GetTimezone(); got != "Asia/Tokyo" {
		t.Errorf("inventory timezone = %q, want Asia/Tokyo", got)
	}
}
