package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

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
			s, err := openSession(ctx, d, true, agentIDCreate)
			if err != nil {
				return err
			}
			jobs, orphans, err := discovery.DiscoverAll(ctx, s.eng)
			if err != nil {
				return fmt.Errorf("discover jobs: %w", err)
			}
			if *job != "" {
				j, err := findJob(jobs, *job)
				if err != nil {
					return err
				}
				jobs, orphans = []discovery.Job{j}, nil
			}
			for _, p := range orphans {
				_, _ = fmt.Fprintln(out, problemLine(p))
			}
			if len(jobs) == 0 {
				return errors.New("no jobs found")
			}
			runner, err := s.runner(rcpts, nil)
			if err != nil {
				return err
			}
			policy := retention.Policy{KeepLast: *keepLast, KeepDaily: *keepDaily, KeepWeekly: *keepWeekly, KeepMonthly: *keepMonthly}
			failed, withProblems := 0, 0
			for _, j := range jobs {
				for _, p := range j.Problems {
					_, _ = fmt.Fprintf(out, "%s: %s\n", j.Name, problemLine(p))
				}
				// A job with problems is still backed up (partial data beats
				// none), but must not rotate out complete archives.
				o, err := jobrun.Execute(ctx, runner, j, s.targets, policy, jobrun.ExecOptions{
					AgentID: s.cfg.AgentID, KeepLocal: *keepLocal, Now: d.Now, SkipRetention: len(j.Problems) > 0,
				})
				switch {
				case reportOutcome(out, j.Name, o, len(s.targets), err):
					failed++
				case len(j.Problems) > 0:
					withProblems++
					_, _ = fmt.Fprintf(out, "%s: completed with %d problem(s); retention skipped\n", j.Name, len(j.Problems))
				}
			}
			return backupSummary(len(jobs), failed, withProblems, len(orphans))
		},
	}
}

// backupSummary is the command's error: nil only when every job succeeded
// without problems and no container had unusable labels.
func backupSummary(jobs, failed, withProblems, orphans int) error {
	var msgs []string
	if failed > 0 {
		msgs = append(msgs, fmt.Sprintf("%d of %d job(s) failed", failed, jobs))
	}
	if withProblems > 0 {
		msgs = append(msgs, fmt.Sprintf("%d of %d job(s) completed with problems", withProblems, jobs))
	}
	if orphans > 0 {
		msgs = append(msgs, fmt.Sprintf("%d container(s) with unusable labels", orphans))
	}
	if len(msgs) == 0 {
		return nil
	}
	return errors.New(strings.Join(msgs, "; "))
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
