package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"filippo.io/age"

	archivepkg "github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/backup"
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
			job := fs.String("job", "", "job to restore into")
			arch := fs.String("archive", "", "archive key or local file")
			identity := fs.String("identity", "", "age identity file that opens the archive")
			only := fs.list("only", "restore only this archive entry path (repeatable)")
			recipients := fs.list("recipient", "extra age recipient for the safety backup (repeatable)")
			fromJob := fs.String("from-job", "", "job name recorded in the archive, to restore it into a differently named --job")
			globals := fs.Bool("include-globals", false, "also restore database globals (roles)")
			skipUnmapped := fs.Bool("skip-unmapped", false, "skip entries without a matching container")
			noSafety := fs.Bool("no-safety-backup", false, "do not back up the current state first")
			yes := fs.Bool("yes", false, "do not ask for confirmation")
			fs.noEnv("yes", "no-safety-backup", "skip-unmapped", "include-globals", "only", "from-job")
			fs.Usage = func() {
				_, _ = fmt.Fprintln(errOut, "usage: hortix restore --job <name> --archive <key|file> --identity <file> [flags]")
				fs.PrintDefaults()
				_, _ = fmt.Fprintln(errOut, "\nThe safety switches --yes, --no-safety-backup, --skip-unmapped, --include-globals,\n--only and --from-job are never read from the environment; all other flags fall\nback to HORTIX_<FLAG>.")
			}
			if err := fs.parseNoArgs(args); err != nil {
				return helpOrErr(err)
			}
			for _, req := range []struct{ name, val string }{{"--job", *job}, {"--archive", *arch}, {"--identity", *identity}} {
				if req.val == "" {
					return usagef("%s is required", req.name)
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
			s, err := openSession(ctx, d, true, agentIDCreate)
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
			_, _ = fmt.Fprintf(out, "Archive: job %s, created %s, agent %s (%s)\n",
				m.Job, m.CreatedAt.UTC().Format(time.RFC3339), m.AgentName, m.AgentID)
			if m.Job != *job && *fromJob == "" || *fromJob != "" && *fromJob != m.Job {
				return fmt.Errorf("archive belongs to job %q, not %q; pass --from-job %s to restore it into %q", m.Job, *job, m.Job, *job)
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
			// Everything that can fail without touching containers happens
			// before the confirmation prompt.
			image, err := helperImage(ctx, d, s.cfg, s.eng)
			if err != nil {
				return err
			}
			safety := func(*backup.Lock) restore.SafetyBackup {
				return func(context.Context, discovery.Job) error { return nil }
			}
			if *noSafety {
				_, _ = fmt.Fprintln(out, "warning: no safety backup will be taken")
			} else if safety, err = safetyBackup(s, ids, extra, out); err != nil {
				return err
			}
			if !*yes {
				ok, err := confirm(ctx, d.Stdin, out, j.Name)
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("confirmation did not match; nothing was changed")
				}
			}
			// The job lock keeps backups of this job out from the safety
			// backup to the start of the containers.
			lock, err := backup.LockJob(s.cfg.ScratchDir(), j.Name)
			if errors.Is(err, backup.ErrJobBusy) {
				return fmt.Errorf("job %s is busy (a backup or restore is running); nothing was changed", j.Name)
			}
			if err != nil {
				return err
			}
			defer func() { _ = lock.Unlock() }()
			r := restore.NewRestorer(s.eng, image, nil, safety(lock))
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

// confirm asks for the job name. The read runs in a goroutine so that a
// cancelled ctx (Ctrl-C) ends the prompt even though stdin keeps blocking.
func confirm(ctx context.Context, stdin io.Reader, out io.Writer, job string) (bool, error) {
	_, _ = fmt.Fprint(out, "Type the job name to confirm: ")
	type answer struct {
		line string
		err  error
	}
	ch := make(chan answer, 1)
	go func() {
		line, err := bufio.NewReader(stdin).ReadString('\n')
		ch <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		return false, errors.New("interrupted at the confirmation prompt; nothing was changed")
	case a := <-ch:
		if a.err != nil && !errors.Is(a.err, io.EOF) {
			return false, fmt.Errorf("read confirmation: %w", a.err)
		}
		return strings.TrimSpace(a.line) == job, nil
	}
}

// safetyBackup prepares the pre-restore backup, encrypted to the recipients
// of the restore identity (so the same key opens it) plus any extra ones. The
// recipients are checked now; the returned func binds the backup to the job
// lock the restore holds by then.
func safetyBackup(s *session, ids []age.Identity, extra []age.Recipient, out io.Writer) (func(*backup.Lock) restore.SafetyBackup, error) {
	rcpts, err := identityRecipients(ids)
	if err != nil {
		return nil, err
	}
	all := append(rcpts, extra...)
	if err := checkRecipientKinds(all); err != nil {
		return nil, err
	}
	return func(held *backup.Lock) restore.SafetyBackup {
		return safetyRun(s, all, held, out)
	}, nil
}

func safetyRun(s *session, rcpts []age.Recipient, held *backup.Lock, out io.Writer) restore.SafetyBackup {
	return func(ctx context.Context, j discovery.Job) error {
		runner, err := s.runner(rcpts, held)
		if err != nil {
			return err
		}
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
	}
}
