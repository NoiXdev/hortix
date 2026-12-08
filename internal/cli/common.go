package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"filippo.io/age"
	"golang.org/x/sys/unix"

	"github.com/noixdev/hortix/internal/backup"
	"github.com/noixdev/hortix/internal/buildinfo"
	"github.com/noixdev/hortix/internal/discovery"
	"github.com/noixdev/hortix/internal/dockerx"
	"github.com/noixdev/hortix/internal/target"
)

// session is the resolved configuration and connections of one invocation.
type session struct {
	d       Deps
	cfg     Config
	eng     dockerx.Engine
	targets []target.Target
}

// openSession loads the configuration and targets; with needEngine it also
// connects to Docker, with createAgentID it may create the agent id.
func openSession(ctx context.Context, d Deps, needEngine, createAgentID bool) (*session, error) {
	cfg, err := loadConfig(d, createAgentID)
	if err != nil {
		return nil, err
	}
	s := &session{d: d, cfg: cfg}
	if s.targets, err = d.Targets(cfg); err != nil {
		return nil, fmt.Errorf("configure targets: %w", err)
	}
	if needEngine {
		if s.eng, err = d.Engine(ctx); err != nil {
			return nil, fmt.Errorf("connect to docker: %w", err)
		}
	}
	return s, nil
}

// runner returns a backup runner; held is the caller's job lock, if any.
func (s *session) runner(recipients []age.Recipient, held *backup.Lock) (*backup.Runner, error) {
	if err := os.MkdirAll(s.cfg.ScratchDir(), 0o700); err != nil {
		return nil, fmt.Errorf("create scratch dir: %w", err)
	}
	return backup.NewRunner(s.eng, backup.Options{
		AgentID: s.cfg.AgentID, AgentName: s.cfg.AgentName, HortixVersion: buildinfo.Version,
		ScratchDir: s.cfg.ScratchDir(), Recipients: recipients, Now: s.d.Now, HeldLock: held,
	}), nil
}

func findJob(jobs []discovery.Job, name string) (discovery.Job, error) {
	for _, j := range jobs {
		if j.Name == name {
			return j, nil
		}
	}
	return discovery.Job{}, fmt.Errorf("no job %q found on this host", name)
}

// parseAgeRecipients accepts any age recipient, X25519 included: archives
// made for existing keys must stay possible even though keygen only creates
// post-quantum hybrid keys.
func parseAgeRecipients(r io.Reader) ([]age.Recipient, error) {
	return age.ParseRecipients(r) //nolint:staticcheck // deliberate: also accept classic X25519 recipients
}

// parseRecipients reads recipients from literal values and recipient files.
func parseRecipients(values, files []string) ([]age.Recipient, error) {
	var out []age.Recipient
	for _, v := range values {
		rs, err := parseAgeRecipients(strings.NewReader(v))
		if err != nil {
			return nil, fmt.Errorf("parse --recipient: %w", err)
		}
		out = append(out, rs...)
	}
	for _, path := range files {
		f, err := os.Open(path) //nolint:gosec // user-supplied path
		if err != nil {
			return nil, fmt.Errorf("open recipient file: %w", err)
		}
		rs, err := parseAgeRecipients(f)
		_ = f.Close()
		if err != nil {
			return nil, fmt.Errorf("parse recipient file %s: %w", path, err)
		}
		out = append(out, rs...)
	}
	return out, nil
}

func loadIdentities(path string) ([]age.Identity, error) {
	f, err := os.Open(path) //nolint:gosec // user-supplied path
	if err != nil {
		return nil, fmt.Errorf("open identity file: %w", err)
	}
	defer func() { _ = f.Close() }()
	ids, err := age.ParseIdentities(f)
	if err != nil {
		return nil, fmt.Errorf("parse identity file %s: %w", path, err)
	}
	return ids, nil
}

// identityRecipients derives the public recipients of identities.
func identityRecipients(ids []age.Identity) ([]age.Recipient, error) {
	var out []age.Recipient
	for _, id := range ids {
		switch v := id.(type) {
		case *age.HybridIdentity:
			out = append(out, v.Recipient())
		case *age.X25519Identity:
			out = append(out, v.Recipient())
		default:
			return nil, errors.New("cannot derive a recipient from this identity; pass --recipient for the safety backup")
		}
	}
	return out, nil
}

// checkRecipientKinds rejects a mix of post-quantum and X25519 recipients,
// which age refuses to encrypt to; failing here is early and understandable.
func checkRecipientKinds(rs []age.Recipient) error {
	var pq, classic bool
	for _, r := range rs {
		switch r.(type) {
		case *age.HybridRecipient:
			pq = true
		case *age.X25519Recipient:
			classic = true
		}
	}
	if pq && classic {
		return errors.New("cannot mix post-quantum (age1pq…) and X25519 recipients; use one kind")
	}
	return nil
}

// resolveArchive returns a local path for spec: an existing file wins,
// otherwise the key is downloaded from the first target holding it into
// scratch. cleanup removes a downloaded copy.
func resolveArchive(ctx context.Context, spec string, targets []target.Target, scratch string) (path string, cleanup func(), err error) {
	noop := func() {}
	if fi, statErr := os.Stat(spec); statErr == nil && fi.Mode().IsRegular() {
		return spec, noop, nil
	}
	if len(targets) == 0 {
		return "", noop, fmt.Errorf("%q is not a local file and no targets are configured", spec)
	}
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		return "", noop, fmt.Errorf("create scratch dir: %w", err)
	}
	var errs []error
	for _, t := range targets {
		rc, gerr := t.Get(ctx, spec)
		if gerr != nil {
			if !errors.Is(gerr, target.ErrNotFound) {
				errs = append(errs, gerr)
			}
			continue
		}
		path, release, derr := download(rc, scratch)
		if derr != nil {
			return "", noop, derr
		}
		return path, release, nil
	}
	if len(errs) > 0 {
		return "", noop, fmt.Errorf("fetch archive %q: %w", spec, errors.Join(errs...))
	}
	return "", noop, fmt.Errorf("archive %q not found on any target", spec)
}

// download stores rc in scratch. The file is held with a shared flock until
// release, which also removes it, so stale cleanup of a concurrent backup
// (backup.DownloadPrefix) leaves it alone.
func download(rc io.ReadCloser, scratch string) (path string, release func(), err error) {
	defer func() { _ = rc.Close() }()
	f, err := os.CreateTemp(scratch, backup.DownloadPrefix+"*.age")
	if err != nil {
		return "", nil, fmt.Errorf("create download file: %w", err)
	}
	drop := func() {
		_ = os.Remove(f.Name())
		_ = f.Close() // also releases the lock
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_SH); err != nil { //nolint:gosec // file descriptors fit in an int
		drop()
		return "", nil, fmt.Errorf("lock download file: %w", err)
	}
	if _, err := io.Copy(f, rc); err != nil {
		drop()
		return "", nil, fmt.Errorf("download archive: %w", err)
	}
	if err := f.Sync(); err != nil {
		drop()
		return "", nil, fmt.Errorf("download archive: %w", err)
	}
	return f.Name(), drop, nil
}

func formatSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
