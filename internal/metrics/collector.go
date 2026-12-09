// Package metrics exposes the hub's state as Prometheus metrics and as a
// JSON health document. Both are read from a Source at scrape time; nothing
// is kept between scrapes.
package metrics

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// scrapeTimeout bounds the Source read of one scrape.
const scrapeTimeout = 15 * time.Second

// Agent is a non-revoked agent.
type Agent struct {
	ID, Name string
	// Up is whether the agent has a live connection to the hub right now.
	Up bool
	// Offline is the monitor's rule: not connected for more than five
	// minutes, counted from the later of its last contact and the hub start.
	// Unlike Up it does not flap on a brief reconnect.
	Offline bool
}

// Job is a present job of a non-revoked agent.
type Job struct {
	AgentID, Agent, Name string
	// Health is one of the runs.Health values.
	Health string
	// LastRun and LastSuccess are zero when there is none.
	LastRun, LastSuccess time.Time
}

// Target is a backup target.
type Target struct {
	ID, Name   string
	LatestSize int64
}

// Snapshot is the hub's state at one instant.
type Snapshot struct {
	Agents               []Agent
	Jobs                 []Job
	Targets              []Target
	NotificationsPending int
	// NotificationsFailed is every delivery that failed for good, ever.
	NotificationsFailed int
	// NotificationsFailedRecent counts those that failed in the last 24 h.
	NotificationsFailedRecent int
}

// Source reads the hub's current state.
type Source interface {
	// Snapshot is everything the metrics show.
	Snapshot(ctx context.Context) (Snapshot, error)
	// Health is the cheaper part /health needs: Agents (with Offline), Jobs
	// (Health only) and NotificationsFailedRecent.
	Health(ctx context.Context) (Snapshot, error)
}

// collector reads its Source on every scrape. It describes nothing, so the
// registry treats it as unchecked.
type collector struct {
	src     Source
	version string

	buildInfo, agentUp, jobHealth, lastRun, lastSuccess, targetSize, notifications *prometheus.Desc
}

// New returns a registry of its own (never the global default) holding the
// hub's metrics, read from src on every scrape.
func New(src Source, version string) *prometheus.Registry {
	d := func(name, help string, labels ...string) *prometheus.Desc {
		return prometheus.NewDesc("hortix_"+name, help, labels, nil)
	}
	c := &collector{
		src: src, version: version,
		buildInfo: d("build_info", "The hub's version.", "version"),
		agentUp:   d("agent_up", "Whether the agent has a live connection to the hub (1) or not (0).", "agent_id", "agent"),
		jobHealth: d("job_health", "The job's health: 1 for its current health value, labelled health.",
			"agent_id", "agent", "job", "health"),
		lastRun: d("job_last_run_timestamp_seconds", "When the job's last run started, in Unix seconds.",
			"agent_id", "agent", "job"),
		lastSuccess: d("job_last_success_timestamp_seconds",
			"When the job's last successful run finished, in Unix seconds; absent before the first success.",
			"agent_id", "agent", "job"),
		targetSize: d("target_latest_size_bytes", "The size of the latest backups on the target.", "target_id", "target"),
		notifications: d("notifications", "Notification deliveries in the outbox by status (pending, failed).",
			"status"),
	}
	reg := prometheus.NewRegistry()
	reg.MustRegister(c)
	return reg
}

// Describe sends nothing: the metric set depends on the data.
func (c *collector) Describe(chan<- *prometheus.Desc) {}

// Collect reads the Source; when that fails the scrape fails.
func (c *collector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), scrapeTimeout)
	defer cancel()
	snap, err := c.src.Snapshot(ctx)
	if err != nil {
		ch <- prometheus.NewInvalidMetric(c.buildInfo, err)
		return
	}
	g := func(d *prometheus.Desc, v float64, labels ...string) {
		m, err := prometheus.NewConstMetric(d, prometheus.GaugeValue, v, labels...)
		if err != nil {
			m = prometheus.NewInvalidMetric(d, err) // e.g. a label that is not valid UTF-8
		}
		ch <- m
	}
	g(c.buildInfo, 1, c.version)
	for _, a := range snap.Agents {
		up := 0.0
		if a.Up {
			up = 1
		}
		g(c.agentUp, up, a.ID, a.Name)
	}
	for _, j := range snap.Jobs {
		g(c.jobHealth, 1, j.AgentID, j.Agent, j.Name, j.Health)
		if !j.LastRun.IsZero() {
			g(c.lastRun, float64(j.LastRun.Unix()), j.AgentID, j.Agent, j.Name)
		}
		if !j.LastSuccess.IsZero() {
			g(c.lastSuccess, float64(j.LastSuccess.Unix()), j.AgentID, j.Agent, j.Name)
		}
	}
	for _, t := range snap.Targets {
		g(c.targetSize, float64(t.LatestSize), t.ID, t.Name)
	}
	g(c.notifications, float64(snap.NotificationsPending), "pending")
	g(c.notifications, float64(snap.NotificationsFailed), "failed")
}
