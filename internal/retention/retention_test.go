package retention_test

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/noixdev/hortix/internal/retention"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func item(s string) retention.Item { return retention.Item{Key: s, Time: at(s)} }

func keys(items []retention.Item) []string {
	out := []string{}
	for _, i := range items {
		out = append(out, i.Key)
	}
	return out
}

func TestSelect(t *testing.T) {
	fiveDays := []retention.Item{}
	for d := 1; d <= 5; d++ {
		fiveDays = append(fiveDays,
			item(fmt.Sprintf("2026-12-%02dT02:00:00Z", d)),
			item(fmt.Sprintf("2026-12-%02dT14:00:00Z", d)))
	}

	tests := []struct {
		name     string
		items    []retention.Item
		policy   retention.Policy
		wantKeep []string
		wantDrop []string
	}{
		{
			name:     "zero policy keeps all",
			items:    []retention.Item{item("2026-12-01T00:00:00Z"), item("2026-12-02T00:00:00Z")},
			wantKeep: []string{"2026-12-02T00:00:00Z", "2026-12-01T00:00:00Z"},
			wantDrop: []string{},
		},
		{
			name:     "empty input",
			policy:   retention.Policy{KeepLast: 1},
			wantKeep: []string{},
			wantDrop: []string{},
		},
		{
			name:     "keep last 2 of 5",
			items:    fiveDays[:5],
			policy:   retention.Policy{KeepLast: 2},
			wantKeep: []string{"2026-12-03T02:00:00Z", "2026-12-02T14:00:00Z"},
			wantDrop: []string{"2026-12-02T02:00:00Z", "2026-12-01T14:00:00Z", "2026-12-01T02:00:00Z"},
		},
		{
			name:     "keep daily 3 with two per day",
			items:    fiveDays,
			policy:   retention.Policy{KeepDaily: 3},
			wantKeep: []string{"2026-12-05T14:00:00Z", "2026-12-04T14:00:00Z", "2026-12-03T14:00:00Z"},
			wantDrop: []string{
				"2026-12-05T02:00:00Z", "2026-12-04T02:00:00Z", "2026-12-03T02:00:00Z",
				"2026-12-02T14:00:00Z", "2026-12-02T02:00:00Z", "2026-12-01T14:00:00Z", "2026-12-01T02:00:00Z",
			},
		},
		{
			name: "keep weekly 2 uses ISO weeks",
			items: []retention.Item{
				item("2026-12-27T10:00:00Z"), item("2026-12-28T10:00:00Z"), item("2026-12-21T10:00:00Z"),
			},
			policy:   retention.Policy{KeepWeekly: 2},
			wantKeep: []string{"2026-12-28T10:00:00Z", "2026-12-27T10:00:00Z"},
			wantDrop: []string{"2026-12-21T10:00:00Z"},
		},
		{
			name: "weekly across ISO year boundary",
			items: []retention.Item{
				item("2027-01-03T10:00:00Z"), // ISO 2026-W53
				item("2027-01-04T10:00:00Z"), // ISO 2027-W01
			},
			policy:   retention.Policy{KeepWeekly: 2},
			wantKeep: []string{"2027-01-04T10:00:00Z", "2027-01-03T10:00:00Z"},
			wantDrop: []string{},
		},
		{
			name: "monthly buckets are UTC",
			items: []retention.Item{
				{Key: "a", Time: at("2026-12-01T00:30:00+02:00")}, // 2026-11-30 22:30 UTC
				{Key: "b", Time: at("2026-12-15T10:00:00Z")},
			},
			policy:   retention.Policy{KeepMonthly: 2},
			wantKeep: []string{"b", "a"},
			wantDrop: []string{},
		},
		{
			name: "monthly skips empty months",
			items: []retention.Item{
				item("2026-12-10T00:00:00Z"), item("2026-12-02T00:00:00Z"),
				item("2026-09-10T00:00:00Z"), item("2026-08-10T00:00:00Z"),
			},
			policy:   retention.Policy{KeepMonthly: 2},
			wantKeep: []string{"2026-12-10T00:00:00Z", "2026-09-10T00:00:00Z"},
			wantDrop: []string{"2026-12-02T00:00:00Z", "2026-08-10T00:00:00Z"},
		},
		{
			name:     "rules combine as union",
			items:    fiveDays,
			policy:   retention.Policy{KeepLast: 1, KeepDaily: 2, KeepMonthly: 1},
			wantKeep: []string{"2026-12-05T14:00:00Z", "2026-12-04T14:00:00Z"},
			wantDrop: []string{
				"2026-12-05T02:00:00Z", "2026-12-04T02:00:00Z",
				"2026-12-03T14:00:00Z", "2026-12-03T02:00:00Z", "2026-12-02T14:00:00Z",
				"2026-12-02T02:00:00Z", "2026-12-01T14:00:00Z", "2026-12-01T02:00:00Z",
			},
		},
		{
			name: "input order irrelevant",
			items: []retention.Item{
				item("2026-12-02T00:00:00Z"), item("2026-12-04T00:00:00Z"), item("2026-12-03T00:00:00Z"),
			},
			policy:   retention.Policy{KeepLast: 1},
			wantKeep: []string{"2026-12-04T00:00:00Z"},
			wantDrop: []string{"2026-12-03T00:00:00Z", "2026-12-02T00:00:00Z"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			orig := append([]retention.Item(nil), tc.items...)
			keep, drop := retention.Select(tc.items, tc.policy)
			if !reflect.DeepEqual(keys(keep), tc.wantKeep) {
				t.Errorf("keep = %v, want %v", keys(keep), tc.wantKeep)
			}
			if !reflect.DeepEqual(keys(drop), tc.wantDrop) {
				t.Errorf("drop = %v, want %v", keys(drop), tc.wantDrop)
			}
			if !reflect.DeepEqual(orig, append([]retention.Item(nil), tc.items...)) {
				t.Error("input mutated")
			}
		})
	}
}

func TestSelectNeverDropsNewest(t *testing.T) {
	items := []retention.Item{item("2026-12-01T00:00:00Z"), item("2026-12-03T00:00:00Z")}
	for _, p := range []retention.Policy{{KeepLast: 0, KeepDaily: 0}, {KeepLast: 1}, {KeepMonthly: 1}, {KeepWeekly: 1}} {
		keep, _ := retention.Select(items, p)
		if len(keep) == 0 || keep[0].Key != "2026-12-03T00:00:00Z" {
			t.Errorf("policy %+v: newest not kept: %v", p, keys(keep))
		}
	}
}
