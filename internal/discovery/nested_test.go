package discovery_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
)

func nestedJob(t *testing.T, labels map[string]string) discovery.Job {
	t.Helper()
	eng := dockerxfake.New(ctr("app", "shop", "", "", 0, labels,
		dockerx.Mount{Type: "volume", Name: "outer", Destination: "/data"},
		dockerx.Mount{Type: "volume", Name: "inner", Destination: "/data/cache"},
		dockerx.Mount{Type: "bind", Source: "/srv/logs", Destination: "/data/logs"},
		dockerx.Mount{Type: "bind", Source: "/srv/deep", Destination: "/data/logs/deep"},
		dockerx.Mount{Type: "volume", Name: "conf", Destination: "/etc/app"},
		dockerx.Mount{Type: "volume", Name: "sibling", Destination: "/database"},
	))
	jobs, err := discovery.Discover(context.Background(), eng)
	if err != nil {
		t.Fatal(err)
	}
	return jobs[0]
}

func TestNestedMountsBelowDeclaredEntries(t *testing.T) {
	tests := []struct {
		name   string
		labels map[string]string
		want   []string
	}{
		{
			name:   "undeclared nested mounts are problems",
			labels: map[string]string{"hortix.volumes": "outer"},
			want: []string{
				"app||mount /data/cache is inside /data and is not backed up; declare it to back it up",
				"app||mount /data/logs is inside /data and is not backed up; declare it to back it up",
				"app||mount /data/logs/deep is inside /data and is not backed up; declare it to back it up",
			},
		},
		{
			name:   "declared as volume or path",
			labels: map[string]string{"hortix.volumes": "outer,inner", "hortix.paths": "/data/logs"},
			want: []string{
				"app||mount /data/logs/deep is inside /data/logs and is not backed up; declare it to back it up",
			},
		},
		{
			name:   "nothing nested below the declared entries",
			labels: map[string]string{"hortix.volumes": "conf,sibling", "hortix.paths": "/data/logs/deep"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := problemsOf(nestedJob(t, tt.labels)); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("problems = %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestMemberNestedMounts(t *testing.T) {
	m := nestedJob(t, map[string]string{"hortix.volumes": "outer"}).Members[0]
	tests := []struct {
		dir  string
		want []string
	}{
		{"/data", []string{"/data/cache", "/data/logs", "/data/logs/deep"}},
		{"/data/", []string{"/data/cache", "/data/logs", "/data/logs/deep"}},
		{"/data/logs", []string{"/data/logs/deep"}},
		{"/data/cache", nil},
		{"/", []string{"/data", "/data/cache", "/data/logs", "/data/logs/deep", "/database", "/etc/app"}},
	}
	for _, tt := range tests {
		if got := m.NestedMounts(tt.dir); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("NestedMounts(%q) = %q, want %q", tt.dir, got, tt.want)
		}
	}
}

func TestNestedIgnoresTmpfs(t *testing.T) {
	eng := dockerxfake.New(ctr("app", "shop", "", "", 0, map[string]string{"hortix.volumes": "outer"},
		dockerx.Mount{Type: "volume", Name: "outer", Destination: "/data"},
		dockerx.Mount{Type: "tmpfs", Destination: "/data/tmp"},
	))
	jobs, err := discovery.Discover(context.Background(), eng)
	if err != nil {
		t.Fatal(err)
	}
	if got := problemsOf(jobs[0]); got != nil {
		t.Errorf("problems = %q, want none", got)
	}
	if got := jobs[0].Members[0].NestedMounts("/data"); got != nil {
		t.Errorf("NestedMounts = %q, want none", got)
	}
}
