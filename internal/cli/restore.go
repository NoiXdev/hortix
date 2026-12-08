package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"filippo.io/age"

	archivepkg "github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/jobrun"
	"github.com/noixdev/hortix/internal/restore"
	"github.com/noixdev/hortix/internal/retention"
)

func restoreCommand(d Deps) Command {
	return Command{
		Summary: "restore a job from an archive",
		Run: func(ctx context.Context, args []string, out, errOut io.Writer) error {
			fs := newFlagSet("restore", errOut, d.Getenv)
			job := fs.String("job", "", "job to restore")
			arch := fs.String("archive", "", "archive key or local file")
			identity := fs.String("identity", "", "age identity file that opens the archive")
			only := fs.list("only", "restore only this archive entry path (repeatable)")
			recipients := fs.list("recipient", "extra age recipient for the safety backup (repeatable)")
			globals := fs.Bool("include-globals", false, "also restore database globals (roles)")
			skipUnmapped := fs.Bool("skip-unmapped", false, "skip entries without a matching container")
			noSafety := fs.Bool("no-safety-backup", false, "do not back up the current state first")
			yes := fs.Bool("yes", false, "do not ask for confirmation")
			if _, err := fs.parse(args); err != nil {
				return helpOrErr(err)
			}
			for name, v := range map[string]string{"--job": *job, "--archive": *arch, "--identity": *identity} {
				if v == "" {
					return usagef("%s is required", name)
				}
			}
			ids, err := loadIdentities(*identity)
			if err != nil {
				return err
			}
			extra, err := parseRecipients(*recipients, nil)
			if err != nil {
				return err
			}
			s, err := openSession(ctx, d, true)
			if err != nil {
				return err
			}
			local, cleanup, err := resolveArchive(ctx, *arch, s.targets, s.cfg.ScratchDir())
			if err != nil {
				return err
			}
			defer cleanup()

			jobs, err := discovery.Discover(ctx, s.eng)
			if err != nil {
				return fmt.Errorf("discover jobs: %w", err)
			}
			j, err := findJob(jobs, *job)
			if err != nil {
				return err
			}
			m, err := readManifestFile(local, ids)
			if err != nil {
				return err
			}
			sel := restore.Selection{All: len(*only) == 0, Paths: *only, IncludeGlobals: *globals}
			plan, err := restore.BuildPlan(m, j, sel)
			if err != nil {
				return err
			}
			for _, line := range restore.Describe(plan) {
				_, _ = fmt.Fprintln(out, line)
			}
			if len(plan.Unmapped) > 0 && !*skipUnmapped {
				paths := make([]string, len(plan.Unmapped))
				for i, e := range plan.Unmapped {
					paths[i] = e.Path
				}
				return fmt.Errorf("%d archive entries have no matching container: %s; restore them elsewhere or pass --skip-unmapped",
					len(paths), strings.Join(paths, ", "))
			}
			if !*yes {
				ok, err := confirm(d.Stdin, out, j.Name)
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("confirmation did not match; nothing was changed")
				}
			}
			safety := func(context.Context, discovery.Job) error { return nil }
			if *noSafety {
				_, _ = fmt.Fprintln(out, "warning: no safety backup will be taken")
			} else {
				if safety, err = safetyBackup(s, ids, extra, out); err != nil {
					return err
				}
			}
			r := restore.NewRestorer(s.eng, s.cfg.HelperImage, nil, safety)
			if err := r.Execute(ctx, plan, j, local, ids, m); err != nil {
				return err
			}
			_, err = fmt.Fprintf(out, "%s: restore complete\n", j.Name)
			return err
		},
	}
}

func readManifestFile(path string, ids []age.Identity) (archivepkg.Manifest, error) {
	f, err := os.Open(path) //nolint:gosec // resolved archive path
	if err != nil {
		return archivepkg.Manifest{}, fmt.Errorf("open archive: %w", err)
	}
	defer func() { _ = f.Close() }()
	m, err := archivepkg.ReadManifest(f, ids)
	if err != nil {
		return archivepkg.Manifest{}, fmt.Errorf("read manifest: %w", err)
	}
	return m, nil
}

func confirm(stdin io.Reader, out io.Writer, job string) (bool, error) {
	_, _ = fmt.Fprint(out, "Type the job name to confirm: ")
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read confirmation: %w", err)
	}
	return strings.TrimSpace(line) == job, nil
}

// safetyBackup builds the pre-restore backup, encrypted to the recipients of
// the restore identity (so the same key opens it) plus any extra ones.
func safetyBackup(s *session, ids []age.Identity, extra []age.Recipient, out io.Writer) (restore.SafetyBackup, error) {
	rcpts, err := identityRecipients(ids)
	if err != nil {
		return nil, err
	}
	runner, err := s.runner(append(rcpts, extra...))
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, j discovery.Job) error {
		o, err := jobrun.Execute(ctx, runner, j, s.targets, retention.Policy{}, jobrun.ExecOptions{
			AgentID: s.cfg.AgentID, PreRestore: true, Now: s.d.Now,
		})
		if err != nil {
			return fmt.Errorf("safety backup: %w", err)
		}
		if len(s.targets) == 0 {
			_, _ = fmt.Fprintf(out, "safety backup kept at %s\n", o.Backup.ArchivePath)
		} else {
			_, _ = fmt.Fprintf(out, "safety backup: %s uploaded as pre-restore archive\n", o.Backup.ArchiveName)
		}
		return nil
	}, nil
}
