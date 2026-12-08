package agent

import (
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/labels"
)

func TestInventoryFrom(t *testing.T) {
	db := discovery.Member{
		Container: dockerx.Container{Name: "shop-db-1"}, ServiceKey: "db",
		Spec: labels.Spec{Job: "shop", DB: &labels.DBSpec{Kind: labels.DBPostgres, Databases: []string{"orders", "users"}, Credential: "pg-main"}},
	}
	files := discovery.Member{
		Container: dockerx.Container{Name: "shop-app-1"}, ServiceKey: "app",
		Spec:    labels.Spec{Job: "shop", Stop: true},
		Volumes: []discovery.ResolvedVolume{{Label: "uploads"}},
		Paths:   []string{"/srv/config"},
	}
	envDB := discovery.Member{
		Container: dockerx.Container{Name: "wiki-db-1"}, ServiceKey: "db",
		Spec: labels.Spec{Job: "wiki", DB: &labels.DBSpec{Kind: labels.DBMySQL, PasswordEnv: "DB_PASS"}},
	}
	tests := []struct {
		name    string
		jobs    []discovery.Job
		orphans []discovery.Problem
		want    *agentpb.Inventory
	}{
		{"nothing discovered", nil, nil, &agentpb.Inventory{}},
		{
			name: "members, problems and orphans",
			jobs: []discovery.Job{
				{Name: "shop", Members: []discovery.Member{files, db}, Problems: []discovery.Problem{{Container: "shop-app-1", Label: "hortix.exclude", Message: "bad glob"}}},
				{Name: "wiki", Members: []discovery.Member{envDB}},
			},
			orphans: []discovery.Problem{{Container: "stray-1", Label: "hortix.job", Message: "invalid job name"}},
			want: &agentpb.Inventory{
				Jobs: []*agentpb.InventoryJob{
					{
						Name: "shop",
						Members: []*agentpb.InventoryMember{
							{Service: "app", Container: "shop-app-1", What: []string{"volume uploads", "path /srv/config", "stop"}},
							{Service: "db", Container: "shop-db-1", What: []string{"db postgres (orders,users)"}, Credential: "pg-main"},
						},
						Problems: []*agentpb.Problem{{Container: "shop-app-1", Label: "hortix.exclude", Message: "bad glob"}},
					},
					{
						Name:    "wiki",
						Members: []*agentpb.InventoryMember{{Service: "db", Container: "wiki-db-1", What: []string{"db mysql (all)"}}},
					},
				},
				Orphans: []*agentpb.Problem{{Container: "stray-1", Label: "hortix.job", Message: "invalid job name"}},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := InventoryFrom(tc.jobs, tc.orphans); !proto.Equal(got, tc.want) {
				t.Errorf("InventoryFrom =\n%v\nwant\n%v", got, tc.want)
			}
		})
	}
}
