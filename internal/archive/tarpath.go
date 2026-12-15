package archive

import (
	"archive/tar"
	"errors"
	"strings"
)

var errUnsafePath = errors.New("unsafe path in archive")

// components splits a tar member name into clean components. It rejects
// absolute names and names containing "..".
func components(name string) ([]string, error) {
	if strings.HasPrefix(name, "/") {
		return nil, errUnsafePath
	}
	var out []string
	for _, c := range strings.Split(name, "/") {
		switch c {
		case "", ".":
		case "..":
			return nil, errUnsafePath
		default:
			out = append(out, c)
		}
	}
	return out, nil
}

// entryKey returns the first three components of a member name (the entry
// path it belongs to), or "" if the member is not part of an entry.
func entryKey(name string) string {
	comps, err := components(name)
	if err != nil || len(comps) < 3 {
		return ""
	}
	return strings.Join(comps[:3], "/")
}

func validEntryPath(p string) bool {
	comps, err := components(p)
	return err == nil && len(comps) == 3 && strings.Join(comps, "/") == p
}

func isHeaderOnly(t byte) bool {
	switch t {
	case tar.TypeLink, tar.TypeSymlink, tar.TypeChar, tar.TypeBlock, tar.TypeDir, tar.TypeFifo:
		return true
	}
	return false
}

// contentSize is the number of content bytes following the header.
func contentSize(h *tar.Header) int64 {
	if isHeaderOnly(h.Typeflag) {
		return 0
	}
	return h.Size
}

// isSparse reports whether h is a GNU sparse member, old or PAX format.
func isSparse(h *tar.Header) bool {
	if h.Typeflag == tar.TypeGNUSparse {
		return true
	}
	for k := range h.PAXRecords {
		if strings.HasPrefix(k, "GNU.sparse.") {
			return true
		}
	}
	return false
}

func blockPadding(n int64) int { return int((512 - n%512) % 512) }

// portable returns a copy of h that tar.Writer can serialise under a new
// name: the format is re-chosen and path-like PAX records are dropped, while
// extended attributes survive.
func portable(h *tar.Header, name, linkname string) *tar.Header {
	nh := *h
	nh.Name = name
	nh.Linkname = linkname
	nh.Format = tar.FormatUnknown
	nh.Xattrs = nil //nolint:staticcheck // superseded by PAXRecords below
	nh.PAXRecords = nil
	for k, v := range h.PAXRecords {
		if strings.HasPrefix(k, "SCHILY.xattr.") {
			if nh.PAXRecords == nil {
				nh.PAXRecords = map[string]string{}
			}
			nh.PAXRecords[k] = v
		}
	}
	return &nh
}

func dirName(p string) string { return strings.TrimSuffix(p, "/") + "/" }
