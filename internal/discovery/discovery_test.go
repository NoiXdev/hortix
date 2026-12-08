package discovery_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/dockerx/dockerxfake"
)

func ctr(name, job, project, service string, num int, extra map[string]string, mounts ...dockerx.Mount) dockerx.Container {
	l := map[string]string{}
	if job != "" {
		l["hortix.job"] = job
	}
	for k, v := range extra {
		l[k] = v
	}
	return dockerx.Container{ID: "id-" + name, Name: name, Labels: l, Mounts: mounts,
		ComposeProject: project, ComposeService: service, ComposeNumber: num}
}

func problemsOf(j discovery.Job) []string {
	var out []string
	for _, p := range j.Problems {
		out = append(out, p.Container+"|"+p.Label+"|"+p.Message)
	}
	return out
}

func keys(j discovery.Job) []string {
	var out []string
	for _, m := range j.Members {
		out = append(out, m.ServiceKey)
	}
	return out
}

func TestDiscoverGroupsJobs(t *testing.T) {
	eng := dockerxfake.New(
		ctr("shop-web-1", "shop", "shop", "web", 1, nil),
		ctr("shop-db-1", "shop", "shop", "db", 1, nil),
		ctr("blog", "blog", "", "", 0, nil),
		ctr("other", "", "", "", 0, nil),
	)
	jobs, err := discovery.Discover(context.Background(), eng)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 || jobs[0].Name != "blog" || jobs[1].Name != "shop" {
		t.Fatalf("jobs = %+v", jobs)
	}
	if got := keys(jobs[1]); !reflect.DeepEqual(got, []string{"db", "web"}) {
		t.Errorf("shop keys = %v", got)
	}
	if got := keys(jobs[0]); !reflect.DeepEqual(got, []string{"blog"}) {
		t.Errorf("blog keys (container name without compose) = %v", got)
	}
}

func TestDiscoverDuplicateServiceNames(t *testing.T) {
	eng := dockerxfake.New(
		ctr("a-db-1", "shop", "a", "db", 1, nil),
		ctr("b-db-1", "shop", "b", "db", 1, nil),
	)
	jobs, _ := discovery.Discover(context.Background(), eng)
	if got := keys(jobs[0]); !reflect.DeepEqual(got, []string{"a.db", "b.db"}) {
		t.Fatalf("keys = %v", got)
	}
	if len(jobs[0].Problems) != 2 || jobs[0].Problems[0].Message != "duplicate service name in job; using project-qualified names" {
		t.Fatalf("problems = %v", problemsOf(jobs[0]))
	}
}

func TestDiscoverReplicas(t *testing.T) {
	eng := dockerxfake.New(
		ctr("shop-web-2", "shop", "shop", "web", 2, nil),
		ctr("shop-web-1", "shop", "shop", "web", 1, nil),
	)
	jobs, _ := discovery.Discover(context.Background(), eng)
	j := jobs[0]
	if len(j.Members) != 1 || j.Members[0].Container.Name != "shop-web-1" {
		t.Fatalf("members = %+v", j.Members)
	}
	want := []string{"shop-web-1||service has 2 replicas; only replica 1 is backed up"}
	if got := problemsOf(j); !reflect.DeepEqual(got, want) {
		t.Fatalf("problems = %v", got)
	}
}

func TestDiscoverVolumes(t *testing.T) {
	tests := []struct {
		name   string
		mounts []dockerx.Mount
		want   string // matched mount name; "" = problem
	}{
		{"compose prefix", []dockerx.Mount{{Type: "volume", Name: "shop_uploads", Destination: "/u"}}, "shop_uploads"},
		{"exact", []dockerx.Mount{{Type: "volume", Name: "uploads", Destination: "/u"}}, "uploads"},
		{"exact preferred", []dockerx.Mount{
			{Type: "volume", Name: "shop_uploads", Destination: "/a"},
			{Type: "volume", Name: "uploads", Destination: "/b"},
		}, "uploads"},
		{"no match", []dockerx.Mount{{Type: "volume", Name: "other", Destination: "/u"}, {Type: "bind", Source: "/h", Destination: "/b"}}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			eng := dockerxfake.New(ctr("shop-web-1", "shop", "shop", "web", 1,
				map[string]string{"hortix.volumes": "uploads"}, tc.mounts...))
			jobs, _ := discovery.Discover(context.Background(), eng)
			j := jobs[0]
			if tc.want == "" {
				want := []string{`shop-web-1|hortix.volumes|volume "uploads" is not mounted in this container`}
				if got := problemsOf(j); !reflect.DeepEqual(got, want) || len(j.Members[0].Volumes) != 0 {
					t.Fatalf("problems = %v, volumes = %v", got, j.Members[0].Volumes)
				}
				return
			}
			vs := j.Members[0].Volumes
			if len(vs) != 1 || vs[0].Label != "uploads" || vs[0].Mount.Name != tc.want || len(j.Problems) != 0 {
				t.Fatalf("volumes = %+v, problems = %v", vs, problemsOf(j))
			}
		})
	}
}

func TestDiscoverPaths(t *testing.T) {
	eng := dockerxfake.New(ctr("app", "shop", "", "", 0,
		map[string]string{"hortix.paths": "/var/www/storage,/var/www/../www/logs,/var/www,/var/wwwx,/etc/app"},
		dockerx.Mount{Type: "bind", Source: "/h", Destination: "/var/www"}))
	jobs, _ := discovery.Discover(context.Background(), eng)
	j := jobs[0]
	if want := []string{"/var/www/storage", "/var/www/logs", "/var/www"}; !reflect.DeepEqual(j.Members[0].Paths, want) {
		t.Fatalf("paths = %v", j.Members[0].Paths)
	}
	want := []string{
		"app|hortix.paths|path is not on a volume or bind mount",
		"app|hortix.paths|path is not on a volume or bind mount",
	}
	if got := problemsOf(j); !reflect.DeepEqual(got, want) {
		t.Fatalf("problems = %v", got)
	}
}

func TestDiscoverLabelProblems(t *testing.T) {
	eng := dockerxfake.New(
		ctr("app", "shop", "", "", 0, map[string]string{"hortix.bogus": "1"}),
		ctr("bad", "Bad Job!", "", "", 0, nil),
		ctr("plain", "", "", "", 0, nil),
	)
	jobs, orphans, err := discovery.DiscoverAll(context.Background(), eng)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || !reflect.DeepEqual(problemsOf(jobs[0]), []string{"app|hortix.bogus|unknown label"}) {
		t.Fatalf("jobs = %+v", jobs)
	}
	if !reflect.DeepEqual(orphans, []discovery.Problem{{Container: "bad", Label: "hortix.job", Message: "invalid job name"}}) {
		t.Fatalf("orphans = %+v", orphans)
	}
}

func TestDiscoverErrors(t *testing.T) {
	eng := dockerxfake.New()
	eng.EngineInfo.SwarmActive = true
	if _, err := discovery.Discover(context.Background(), eng); !errors.Is(err, discovery.ErrSwarmUnsupported) {
		t.Fatalf("err = %v", err)
	}
	eng = dockerxfake.New()
	eng.Err["list"] = errors.New("boom")
	if _, err := discovery.Discover(context.Background(), eng); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}
