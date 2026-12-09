package hub

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/store"
)

func newDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st.DB()
}

func addAgent(t *testing.T, db *sql.DB) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := db.Exec(`INSERT INTO agents (id, name, enrolled_at) VALUES (?, 'a', 1)`, id.String()); err != nil {
		t.Fatal(err)
	}
	return id
}

func job(name string, members ...*agentpb.InventoryMember) *agentpb.InventoryJob {
	return &agentpb.InventoryJob{Name: name, Members: members}
}

func member(service, container, cred string) *agentpb.InventoryMember {
	return &agentpb.InventoryMember{Service: service, Container: container, Credential: cred, What: []string{"volumes"}}
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type changes struct {
	mu  sync.Mutex
	ids []uuid.UUID
}

func (c *changes) fire(_ context.Context, id uuid.UUID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ids = append(c.ids, id)
}

func (c *changes) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.ids)
}

type jobRow struct {
	inv, problems string
	first, last   int64
}

func rows(t *testing.T, db *sql.DB, id uuid.UUID) map[string]jobRow {
	t.Helper()
	r, err := db.Query(`SELECT name, inventory_json, problems_json, first_seen, last_seen FROM jobs WHERE agent_id = ?`, id.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	out := map[string]jobRow{}
	for r.Next() {
		var n string
		var jr jobRow
		if err := r.Scan(&n, &jr.inv, &jr.problems, &jr.first, &jr.last); err != nil {
			t.Fatal(err)
		}
		out[n] = jr
	}
	return out
}

func TestSeenUpdatesAgent(t *testing.T) {
	db := newDB(t)
	id := addAgent(t, db)
	inv := &Inventory{DB: db, Now: time.Now}
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	if err := inv.Seen(context.Background(), id, "v1.2.3", at); err != nil {
		t.Fatal(err)
	}
	var last int64
	var version string
	if err := db.QueryRow(`SELECT last_seen_at, version FROM agents WHERE id = ?`, id.String()).Scan(&last, &version); err != nil {
		t.Fatal(err)
	}
	if last != at.UnixMilli() || version != "v1.2.3" {
		t.Fatalf("last_seen_at=%d version=%q", last, version)
	}
}

func TestInventoryUpsertsJobs(t *testing.T) {
	db := newDB(t)
	id := addAgent(t, db)
	clk := &clock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	inv := &Inventory{DB: db, Now: clk.now}
	ctx := context.Background()

	first := &agentpb.Inventory{
		Jobs: []*agentpb.InventoryJob{
			job("blog", member("db", "blog-db-1", "pw")),
			{Name: "shop", Members: []*agentpb.InventoryMember{member("web", "shop-web-1", "")}, Problems: []*agentpb.Problem{{Container: "shop-web-1", Label: "x", Message: "bad"}}},
		},
		Orphans: []*agentpb.Problem{{Container: "stray", Label: "hortix.job", Message: "no job"}},
	}
	if err := inv.Inventory(ctx, id, first); err != nil {
		t.Fatal(err)
	}
	t0 := clk.t.UnixMilli()
	got := rows(t, db, id)
	if len(got) != 2 || got["blog"].first != t0 || got["blog"].last != t0 {
		t.Fatalf("rows after first = %+v", got)
	}
	var shopInv agentpb.InventoryJob
	if err := protojson.Unmarshal([]byte(got["shop"].inv), &shopInv); err != nil || len(shopInv.GetMembers()) != 1 || shopInv.GetMembers()[0].GetContainer() != "shop-web-1" {
		t.Fatalf("shop inventory_json = %s (%v)", got["shop"].inv, err)
	}
	if got["blog"].problems != "[]" {
		t.Fatalf("blog problems_json = %s", got["blog"].problems)
	}
	var orphans string
	var at int64
	if err := db.QueryRow(`SELECT problems_json, updated_at FROM orphans WHERE agent_id = ?`, id.String()).Scan(&orphans, &at); err != nil || at != t0 {
		t.Fatalf("orphans row: %v at=%d", err, at)
	}

	// Second inventory: "shop" is gone, "blog" stays, "mail" is new.
	clk.t = clk.t.Add(time.Hour)
	second := &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{job("blog", member("db", "blog-db-1", "pw")), job("mail")}}
	if err := inv.Inventory(ctx, id, second); err != nil {
		t.Fatal(err)
	}
	t1 := clk.t.UnixMilli()
	got = rows(t, db, id)
	if len(got) != 3 {
		t.Fatalf("rows after second = %+v", got)
	}
	if got["shop"].last != t0 {
		t.Errorf("gone job last_seen = %d, want frozen %d", got["shop"].last, t0)
	}
	if got["blog"].first != t0 || got["blog"].last != t1 {
		t.Errorf("blog first/last = %d/%d, want %d/%d", got["blog"].first, got["blog"].last, t0, t1)
	}
	if got["mail"].first != t1 {
		t.Errorf("mail first_seen = %d", got["mail"].first)
	}
	// An empty orphan list is stored as [], one row per agent.
	if err := db.QueryRow(`SELECT problems_json FROM orphans WHERE agent_id = ?`, id.String()).Scan(&orphans); err != nil || orphans != "[]" {
		t.Fatalf("orphans after second = %q (%v)", orphans, err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM orphans`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("orphan rows = %d (%v)", n, err)
	}
}

func TestInventoryOnChange(t *testing.T) {
	steps := []struct {
		name string
		inv  *agentpb.Inventory
		fire bool
	}{
		{"first inventory with a job", &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{job("blog", member("db", "c1", "pw"))}}, true},
		{"identical inventory", &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{job("blog", member("db", "c1", "pw"))}}, false},
		{"orphans and problems only", &agentpb.Inventory{
			Jobs:    []*agentpb.InventoryJob{{Name: "blog", Members: []*agentpb.InventoryMember{member("db", "c1", "pw")}, Problems: []*agentpb.Problem{{Message: "p"}}}},
			Orphans: []*agentpb.Problem{{Container: "x"}},
		}, false},
		{"changed credential reference", &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{job("blog", member("db", "c1", "other"))}}, true},
		{"new job", &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{job("blog", member("db", "c1", "other")), job("shop")}}, true},
		{"job order is irrelevant", &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{
			job("shop"), job("blog", member("db", "c1", "other")),
		}}, false},
		{"job disappears", &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{job("blog", member("db", "c1", "other"))}}, true},
		{"same set after disappearance", &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{job("blog", member("db", "c1", "other"))}}, false},
		{"all jobs disappear", &agentpb.Inventory{}, true},
		{"job reappears after an empty inventory", &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{job("blog", member("db", "c1", "other"))}}, true},
	}
	db := newDB(t)
	id := addAgent(t, db)
	clk := &clock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	ch := &changes{}
	inv := &Inventory{DB: db, Now: clk.now, OnChange: ch.fire}
	for _, s := range steps {
		before := ch.count()
		clk.t = clk.t.Add(time.Minute)
		if err := inv.Inventory(context.Background(), id, s.inv); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if fired := ch.count() - before; (fired == 1) != s.fire || fired > 1 {
			t.Errorf("%s: OnChange fired %d times, want fire=%v", s.name, fired, s.fire)
		}
	}
	for _, got := range ch.ids {
		if got != id {
			t.Fatalf("OnChange agent = %s", got)
		}
	}
}

func TestInventoryStoresTimezone(t *testing.T) {
	steps := []struct {
		name string
		zone string
		want string
	}{
		{"first report", "Europe/Berlin", "Europe/Berlin"},
		{"changed zone", "America/New_York", "America/New_York"},
		{"an agent without a zone clears it", "", ""},
	}
	db := newDB(t)
	id := addAgent(t, db)
	clk := &clock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	inv := &Inventory{DB: db, Now: clk.now}
	for _, s := range steps {
		t.Run(s.name, func(t *testing.T) {
			clk.t = clk.t.Add(time.Minute)
			if err := inv.Inventory(context.Background(), id, &agentpb.Inventory{Jobs: []*agentpb.InventoryJob{job("blog")}, Timezone: s.zone}); err != nil {
				t.Fatal(err)
			}
			var got string
			if err := db.QueryRow(`SELECT timezone FROM agents WHERE id = ?`, id.String()).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != s.want {
				t.Errorf("agents.timezone = %q, want %q", got, s.want)
			}
		})
	}
}
