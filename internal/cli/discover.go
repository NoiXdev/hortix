package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/noixdev/hortix/internal/discovery"
)

func discoverCommand(d Deps) Command {
	return Command{
		Summary: "list the backup jobs defined by container labels",
		Run: func(ctx context.Context, args []string, out, errOut io.Writer) error {
			fs := newFlagSet("discover", errOut, d.Getenv)
			if err := fs.parseNoArgs(args); err != nil {
				return helpOrErr(err)
			}
			eng, err := d.Engine(ctx)
			if err != nil {
				return fmt.Errorf("connect to docker: %w", err)
			}
			jobs, orphans, err := discovery.DiscoverAll(ctx, eng)
			if err != nil {
				return fmt.Errorf("discover jobs: %w", err)
			}
			return printJobs(out, jobs, orphans)
		},
	}
}

func printJobs(out io.Writer, jobs []discovery.Job, orphans []discovery.Problem) error {
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "JOB\tSERVICE\tCONTAINER\tWHAT")
	var problems []string
	for _, j := range jobs {
		for _, m := range j.Members {
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", j.Name, m.ServiceKey, m.Container.Name, memberWhat(m))
		}
		for _, p := range j.Problems {
			problems = append(problems, problemLine(p))
		}
	}
	for _, p := range orphans {
		problems = append(problems, problemLine(p))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, p := range problems {
		if _, err := fmt.Fprintln(out, p); err != nil {
			return err
		}
	}
	return nil
}

func problemLine(p discovery.Problem) string {
	s := "problem: " + p.Container
	if p.Label != "" {
		s += " (" + p.Label + ")"
	}
	return s + ": " + p.Message
}

func memberWhat(m discovery.Member) string {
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
	return strings.Join(w, ", ")
}
