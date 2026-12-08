package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/jobrun"
	"github.com/noixdev/hortix/internal/retention"
)

func backupCommand(d Deps) Command {
	return Command{
		Summary: "back up one job (--job) or all jobs (--all)",
		Run: func(ctx context.Context, args []string, out, errOut io.Writer) error {
			fs := newFlagSet("backup", errOut, d.Getenv)
			job := fs.String("job", "", "job to back up")
			all := fs.Bool("all", false, "back up every discovered job")
			recipients := fs.list("recipient", "age recipient to encrypt to (repeatable)")
			recipientFile := fs.String("recipient-file", "", "file with age recipients, one per line")
			keepLast := fs.Int("keep-last", 0, "keep the last N archives")
			keepDaily := fs.Int("keep-daily", 0, "keep one archive per day for N days")
			keepWeekly := fs.Int("keep-weekly", 0, "keep one archive per week for N weeks")
			keepMonthly := fs.Int("keep-monthly", 0, "keep one archive per month for N months")
			keepLocal := fs.Bool("keep-local", false, "keep the local archive after uploading")
			if err := fs.parseNoArgs(args); err != nil {
				return helpOrErr(err)
			}
			if (*job == "") == !*all {
				return usagef("exactly one of --job or --all is required")
			}
			if len(*recipients) == 0 && *recipientFile == "" {
				return usagef("at least one --recipient or --recipient-file is required")
			}
			var files []string
			if *recipientFile != "" {
				files = []string{*recipientFile}
			}
			rcpts, err := parseRecipients(*recipients, files)
			if err != nil {
				return err
			}
			if err := checkRecipientKinds(rcpts); err != nil {
				return err
			}
			s, err := openSession(ctx, d, true, true)
			if err != nil {
				return err
			}
			jobs, err := discovery.Discover(ctx, s.eng)
			if err != nil {
				return fmt.Errorf("discover jobs: %w", err)
			}
			if *job != "" {
				j, err := findJob(jobs, *job)
				if err != nil {
					return err
				}
				jobs = []discovery.Job{j}
			}
			if len(jobs) == 0 {
				return errors.New("no jobs found")
			}
			runner, err := s.runner(rcpts, nil)
			if err != nil {
				return err
			}
			policy := retention.Policy{KeepLast: *keepLast, KeepDaily: *keepDaily, KeepWeekly: *keepWeekly, KeepMonthly: *keepMonthly}
			failed := 0
			for _, j := range jobs {
				o, err := jobrun.Execute(ctx, runner, j, s.targets, policy, jobrun.ExecOptions{
					AgentID: s.cfg.AgentID, KeepLocal: *keepLocal, Now: d.Now,
				})
				if reportOutcome(out, j.Name, o, len(s.targets), err) {
					failed++
				}
			}
			if failed > 0 {
				return fmt.Errorf("%d of %d job(s) failed", failed, len(jobs))
			}
			return nil
		},
	}
}

// reportOutcome prints the result of one job and reports whether it failed.
func reportOutcome(out io.Writer, job string, o jobrun.Outcome, nTargets int, err error) bool {
	uploaded := 0
	for _, t := range o.Targets {
		if t.Uploaded {
			uploaded++
		}
	}
	switch {
	case err != nil:
		_, _ = fmt.Fprintf(out, "%s: failed: %v\n", job, err)
		if o.Backup.ArchivePath != "" {
			_, _ = fmt.Fprintf(out, "%s: archive kept at %s\n", job, o.Backup.ArchivePath)
		}
	case nTargets == 0:
		_, _ = fmt.Fprintf(out, "%s: no targets configured; archive kept at %s\n", job, o.Backup.ArchivePath)
	default:
		_, _ = fmt.Fprintf(out, "%s: ok %s (%s) -> %d target(s)\n", job, o.Backup.ArchiveName, formatSize(o.Backup.Size), uploaded)
	}
	for _, w := range o.Warnings {
		_, _ = fmt.Fprintf(out, "warning: %s\n", w)
	}
	return err != nil
}
