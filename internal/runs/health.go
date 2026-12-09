package runs

// Job health values.
const (
	HealthOK      = "ok"
	HealthWarning = "warning"
	HealthFailed  = "failed"
	HealthUnknown = "unknown"
)

// Health rates a job by its last final run (nil: none yet):
//
//   - unknown: no final run yet, or the agent is revoked;
//   - failed: the last final run failed or was missed;
//   - warning: the last final run is partial or skipped_busy, or the job has
//     label problems;
//   - ok: otherwise.
//
// The API and the metrics both use this one rule.
func Health(lastFinal *Run, revoked, problems bool) string {
	switch {
	case lastFinal == nil || revoked:
		return HealthUnknown
	case lastFinal.Status == StatusFailed, lastFinal.Status == StatusMissed:
		return HealthFailed
	case lastFinal.Status == StatusPartial, lastFinal.Status == StatusSkippedBusy, problems:
		return HealthWarning
	}
	return HealthOK
}
