package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	archivepkg "github.com/noixdev/hortix/internal/archive"
	"github.com/noixdev/hortix/internal/target"
)

const archiveUsage = "usage: hortix archive list --job <name> | hortix archive inspect <key|file> --identity <file> [--json]"

func archiveCommand(d Deps) Command {
	return Command{
		Summary: "list and inspect archives (archive list|inspect)",
		Run: func(ctx context.Context, args []string, out, errOut io.Writer) error {
			if len(args) == 0 {
				return usagef("%s", archiveUsage)
			}
			switch args[0] {
			case "list":
				return archiveList(ctx, d, args[1:], out, errOut)
			case "inspect":
				return archiveInspect(ctx, d, args[1:], out, errOut)
			default:
				return usagef("unknown archive subcommand %q\n%s", args[0], archiveUsage)
			}
		},
	}
}

type listedArchive struct {
	target, kind, key string
	size              int64
	time              time.Time
}

func archiveList(ctx context.Context, d Deps, args []string, out, errOut io.Writer) error {
	fs := newFlagSet("archive list", errOut, d.Getenv)
	job := fs.String("job", "", "job whose archives to list")
	if err := fs.parseNoArgs(args); err != nil {
		return helpOrErr(err)
	}
	if *job == "" {
		return usagef("--job is required")
	}
	s, err := openSession(ctx, d, false, agentIDRequired)
	if err != nil {
		return err
	}
	if len(s.targets) == 0 {
		_, err := fmt.Fprintln(out, "no targets configured")
		return err
	}
	var rows []listedArchive
	for _, t := range s.targets {
		objs, err := t.List(ctx, s.cfg.AgentID+"/"+*job+"/")
		if err != nil {
			return fmt.Errorf("list target %q: %w", t.Name(), err)
		}
		for _, o := range objs {
			r := listedArchive{target: t.Name(), kind: "backup", key: o.Key, size: o.Size, time: o.ModTime}
			if strings.Contains(o.Key, "/pre-restore/") {
				r.kind = "pre-restore"
			}
			if _, ts, ok := archivepkg.ParseName(path.Base(o.Key)); ok {
				r.time = ts
			}
			rows = append(rows, r)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].time.After(rows[j].time) })
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "TARGET\tKIND\tKEY\tSIZE\tTIME")
	for _, r := range rows {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.target, r.kind, r.key, formatSize(r.size), r.time.UTC().Format(time.RFC3339))
	}
	return tw.Flush()
}

func archiveInspect(ctx context.Context, d Deps, args []string, out, errOut io.Writer) error {
	fs := newFlagSet("archive inspect", errOut, d.Getenv)
	identity := fs.String("identity", "", "age identity file that opens the archive")
	asJSON := fs.Bool("json", false, "print the manifest as JSON")
	pos, err := fs.parse(args)
	if err != nil {
		return helpOrErr(err)
	}
	if len(pos) != 1 {
		return usagef("exactly one <key|file> argument is required\n%s", archiveUsage)
	}
	if *identity == "" {
		return usagef("--identity is required")
	}
	ids, err := loadIdentities(*identity)
	if err != nil {
		return err
	}
	// A local file never needs the configuration; only keys do.
	var targets []target.Target
	scratch := ""
	if fi, statErr := os.Stat(pos[0]); statErr != nil || !fi.Mode().IsRegular() {
		s, err := openSession(ctx, d, false, agentIDOptional)
		if err != nil {
			return err
		}
		targets, scratch = s.targets, s.cfg.ScratchDir()
	}
	local, cleanup, err := resolveArchive(ctx, pos[0], targets, scratch)
	if err != nil {
		return err
	}
	defer cleanup()
	f, err := os.Open(local) //nolint:gosec // resolved archive path
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer func() { _ = f.Close() }()
	m, err := archivepkg.ReadManifest(f, ids)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(m)
	}
	_, _ = fmt.Fprintf(out, "Job:      %s\nCreated:  %s\nAgent:    %s (%s)\nVersion:  %s\nFormat:   %d\n\n",
		m.Job, m.CreatedAt.UTC().Format(time.RFC3339), m.AgentName, m.AgentID, m.HortixVersion, m.Format)
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "KIND\tSERVICE\tNAME\tPATH\tSIZE")
	for _, e := range m.Entries {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", e.Kind, e.Service, e.Name, e.Path, formatSize(e.Size))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if len(m.Recipients) == 0 {
		_, err = fmt.Fprintln(out, "\nRecipients: not recorded")
		return err
	}
	_, _ = fmt.Fprintln(out, "\nRecipients:")
	for _, r := range m.Recipients {
		_, _ = fmt.Fprintf(out, "  %s\n", r)
	}
	return nil
}
