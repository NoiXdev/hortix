// Package retention selects which archives to keep under a GFS policy,
// following restic's forget semantics.
package retention

import (
	"fmt"
	"sort"
	"time"
)

// PreRestoreTTL is how long pre-restore safety archives are kept.
const PreRestoreTTL = 7 * 24 * time.Hour

// Policy states how many archives to keep per rule. A rule with a value <= 0
// is disabled; a policy with all rules disabled keeps everything.
type Policy struct{ KeepLast, KeepDaily, KeepWeekly, KeepMonthly int }

// Item is one archive with its creation time.
type Item struct {
	Key  string
	Time time.Time
}

func (p Policy) isZero() bool {
	return p.KeepLast <= 0 && p.KeepDaily <= 0 && p.KeepWeekly <= 0 && p.KeepMonthly <= 0
}

// Select splits items into those to keep and those to drop, both newest first.
// The newest item is always kept. Callers must pass only items with a parsed
// time: a zero Time sorts oldest and would be dropped. The input slice is not modified.
func Select(items []Item, p Policy) (keep, drop []Item) {
	sorted := append([]Item(nil), items...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if !sorted[i].Time.Equal(sorted[j].Time) {
			return sorted[i].Time.After(sorted[j].Time)
		}
		return sorted[i].Key > sorted[j].Key
	})

	keepIdx := make([]bool, len(sorted))
	if p.isZero() {
		for i := range keepIdx {
			keepIdx[i] = true
		}
	} else {
		for i := 0; i < p.KeepLast && i < len(sorted); i++ {
			keepIdx[i] = true
		}
		mark(sorted, keepIdx, p.KeepDaily, func(t time.Time) string { return t.Format("2006-01-02") })
		mark(sorted, keepIdx, p.KeepWeekly, func(t time.Time) string {
			y, w := t.ISOWeek()
			return fmt.Sprintf("%04d-W%02d", y, w)
		})
		mark(sorted, keepIdx, p.KeepMonthly, func(t time.Time) string { return t.Format("2006-01") })
	}
	if len(sorted) > 0 {
		keepIdx[0] = true
	}

	keep, drop = []Item{}, []Item{}
	for i, it := range sorted {
		if keepIdx[i] {
			keep = append(keep, it)
		} else {
			drop = append(drop, it)
		}
	}
	return keep, drop
}

// mark flags the newest item of each of the n most recent distinct buckets.
func mark(sorted []Item, keepIdx []bool, n int, bucket func(time.Time) string) {
	if n <= 0 {
		return
	}
	last := ""
	for i, it := range sorted {
		b := bucket(it.Time.UTC())
		if b == last {
			continue
		}
		last = b
		keepIdx[i] = true
		n--
		if n == 0 {
			return
		}
	}
}
