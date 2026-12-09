package agent

import (
	"fmt"
	"strings"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/discovery"
)

// InventoryFrom builds the inventory the agent reports from a discovery: per
// job its members (service, container, what is backed up and the
// hortix.db.credential value) and problems, plus the orphan problems. It
// carries labels and names only, never an environment value or a secret.
// The Session adds the time zone.
func InventoryFrom(jobs []discovery.Job, orphans []discovery.Problem) *agentpb.Inventory {
	inv := &agentpb.Inventory{Orphans: problemsPB(orphans)}
	for _, j := range jobs {
		ij := &agentpb.InventoryJob{Name: j.Name, Problems: problemsPB(j.Problems)}
		for _, m := range j.Members {
			im := &agentpb.InventoryMember{Service: m.ServiceKey, Container: m.Container.Name, What: memberWhat(m)}
			if m.Spec.DB != nil {
				im.Credential = m.Spec.DB.Credential
			}
			ij.Members = append(ij.Members, im)
		}
		inv.Jobs = append(inv.Jobs, ij)
	}
	return inv
}

// memberWhat lists what a member contributes, as `hortix discover` shows it:
// "db <kind> (<databases>|all)", "volume <label>", "path <path>" and "stop".
func memberWhat(m discovery.Member) []string {
	var w []string
	if db := m.Spec.DB; db != nil {
		dbs := "all"
		if len(db.Databases) > 0 {
			dbs = strings.Join(db.Databases, ",")
		}
		w = append(w, fmt.Sprintf("db %s (%s)", db.Kind, dbs))
	}
	for _, v := range m.Volumes {
		w = append(w, "volume "+v.Label)
	}
	for _, p := range m.Paths {
		w = append(w, "path "+p)
	}
	if m.Spec.Stop {
		w = append(w, "stop")
	}
	return w
}
