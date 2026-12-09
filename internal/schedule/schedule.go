// Package schedule evaluates policy cron schedules the way the agent's
// scheduler does, so the hub can show when a job runs next.
package schedule

import (
	"errors"
	"fmt"
	"time"

	"github.com/robfig/cron/v3"
)

var (
	// errNever means a schedule has no firing time after the instant asked.
	errNever = errors.New("schedule never fires")
	// errLocal means the zone is "Local": the zone of whichever host
	// evaluates it, so the hub cannot know the agent's.
	errLocal = errors.New(`time zone "Local" is host-specific`)
)

// Next returns the first firing of the cron expression expr strictly after
// after, evaluated in the time zone tz ("" means UTC), as a UTC instant. The
// expression is parsed with cron.ParseStandard, as the agent parses it. An
// unknown zone, "Local", a bad expression or a schedule that never fires is
// an error.
func Next(expr, tz string, after time.Time) (time.Time, error) {
	s, err := Parse(expr, tz)
	if err != nil {
		return time.Time{}, err
	}
	return s.Next(after)
}

// Schedule is a cron expression parsed for a time zone; its zero value is
// not usable. Parse it once to walk many firings.
type Schedule struct {
	expr  string
	sched cron.Schedule
	loc   *time.Location
}

// Parse parses expr for the time zone tz as Next does.
func Parse(expr, tz string) (Schedule, error) {
	if tz == "Local" {
		return Schedule{}, errLocal
	}
	loc, err := time.LoadLocation(tz) // "" is UTC
	if err != nil {
		return Schedule{}, fmt.Errorf("load time zone %q: %w", tz, err)
	}
	sched, err := cron.ParseStandard(expr)
	if err != nil {
		return Schedule{}, fmt.Errorf("parse schedule %q: %w", expr, err)
	}
	return Schedule{expr: expr, sched: sched, loc: loc}, nil
}

// Next returns the schedule's first firing strictly after after, as a UTC
// instant; a schedule that never fires is an error.
func (s Schedule) Next(after time.Time) (time.Time, error) {
	next := s.sched.Next(after.In(s.loc))
	if next.IsZero() {
		return time.Time{}, fmt.Errorf("schedule %q: %w", s.expr, errNever)
	}
	return next.UTC(), nil
}
