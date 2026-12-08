package extract

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// readMountinfo is the production mountinfo source. Outside Linux the file
// does not exist, which means there are no mount points to respect.
func readMountinfo() ([]byte, error) {
	return os.ReadFile("/proc/self/mountinfo")
}

// foreignMounts returns the mount points strictly below dest, relative to it.
// They belong to other volumes or bind mounts: clean never removes or enters
// them and nothing is written at or below them.
func foreignMounts(dest string, source func() ([]byte, error)) (map[string]bool, error) {
	out := map[string]bool{}
	if source == nil {
		return out, nil
	}
	data, err := source()
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read mount table: %w", err)
	}
	points, err := parseMountinfo(data)
	if err != nil {
		return nil, err
	}
	// mountinfo lists canonical paths; match dest as given and resolved.
	bases := []string{}
	if abs, err := filepath.Abs(dest); err == nil {
		bases = append(bases, filepath.ToSlash(abs))
	}
	if resolved, err := filepath.EvalSymlinks(dest); err == nil {
		bases = append(bases, filepath.ToSlash(resolved))
	}
	for _, mp := range points {
		mp = path.Clean(mp)
		for _, b := range bases {
			if rel, ok := strings.CutPrefix(mp, strings.TrimSuffix(b, "/")+"/"); ok && rel != "" {
				out[rel] = true
			}
		}
	}
	return out, nil
}

// parseMountinfo returns the mount point (field 5) of every line of a
// /proc/<pid>/mountinfo file, with the kernel's octal escapes decoded.
func parseMountinfo(data []byte) ([]string, error) {
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		mp, err := unescapeOctal(fields[4])
		if err != nil {
			return nil, fmt.Errorf("parse mount table: %w", err)
		}
		out = append(out, mp)
	}
	return out, nil
}

// unescapeOctal decodes \ooo sequences (the kernel escapes space, tab,
// newline and backslash in mount paths this way).
func unescapeOctal(s string) (string, error) {
	if !strings.Contains(s, `\`) {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		if i+4 > len(s) {
			return "", fmt.Errorf("bad escape in %q", s)
		}
		n, err := strconv.ParseUint(s[i+1:i+4], 8, 8)
		if err != nil {
			return "", fmt.Errorf("bad escape in %q", s)
		}
		b.WriteByte(byte(n))
		i += 3
	}
	return b.String(), nil
}
