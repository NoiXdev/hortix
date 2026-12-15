// Package archive implements the Hortix backup archive format.
//
// One backup run produces one archive. The file is a tar stream, compressed
// with zstd, encrypted with age. It can always be restored by hand:
//
//	age -d -i key.txt run.tar.zst.age | zstd -d | tar x
//
// Layout of the tar stream:
//
//   - one member per database dump (db/<service>/<db><ext>, see DBPath and
//     GlobalsPath),
//   - one directory tree per volume or path entry, rooted at the entry path
//     (volumes/<service>/<label>/..., paths/<service>/<escaped path>/...),
//   - manifest.json as the LAST member.
//
// Every entry path consists of exactly three slash-separated components.
// Members belonging to one entry are contiguous in the stream.
//
// The format only changes additively; Manifest.Format stays 1 until a
// breaking change is unavoidable.
package archive

import (
	"strings"
	"time"
)

// FormatVersion is the value of Manifest.Format written by this package.
const FormatVersion = 1

// manifestName is the name of the manifest member, always the last one.
const manifestName = "manifest.json"

// EntryKind says what an archive entry contains.
type EntryKind string

// Entry kinds.
const (
	KindDB        EntryKind = "db"
	KindDBGlobals EntryKind = "db-globals"
	KindVolume    EntryKind = "volume"
	KindPath      EntryKind = "path"
)

// isFile reports whether the kind is stored as a single tar member
// (database dumps) rather than as a directory tree.
func (k EntryKind) isFile() bool { return k == KindDB || k == KindDBGlobals }

// Entry describes one backed-up item inside an archive.
//
// Path is the location in the tar stream: the member name for db entries, the
// directory prefix for volume and path entries.
//
// SHA256 is a lower-case hex digest, Size the number of content bytes
// (the sum of regular-file sizes for trees):
//
//   - db and db-globals entries: SHA-256 over the member's content, i.e. the
//     same value `sha256sum` prints for the extracted dump.
//   - volume and path entries: SHA-256 over the concatenation of the tar
//     member bytes of the entry exactly as they appear in the archive's tar
//     stream, in order. Per member that is the tar header block(s) (including
//     any PAX extended header), the content, and the zero padding up to the
//     next 512-byte boundary. The tar end-of-archive trailer and the manifest
//     member are not part of any entry.
type Entry struct {
	Kind             EntryKind `json:"kind"`
	Service          string    `json:"service"`
	Name             string    `json:"name"`
	Path             string    `json:"path"`
	Image            string    `json:"image,omitempty"`
	DBKind           string    `json:"db_kind,omitempty"`
	VolumeName       string    `json:"volume_name,omitempty"`
	MountDestination string    `json:"mount_destination,omitempty"`
	SHA256           string    `json:"sha256"`
	Size             int64     `json:"size"`
}

// Manifest is the content of manifest.json.
type Manifest struct {
	Format        int       `json:"format"`
	HortixVersion string    `json:"hortix_version"`
	AgentID       string    `json:"agent_id"`
	AgentName     string    `json:"agent_name"`
	Job           string    `json:"job"`
	CreatedAt     time.Time `json:"created_at"`
	Entries       []Entry   `json:"entries"`
	// Recipients are the public age recipients the archive is encrypted to,
	// as given to the backup. Archives made before this field existed have
	// none recorded.
	Recipients []string `json:"recipients,omitempty"`
}

// DBPath returns the archive path of a database dump.
func DBPath(service, db, ext string) string { return "db/" + service + "/" + db + ext }

// GlobalsPath returns the archive path of a database server's globals dump.
func GlobalsPath(service string) string { return "db/" + service + "/_globals.sql" }

// VolumePath returns the archive path prefix of a volume entry.
func VolumePath(service, volumeLabel string) string {
	return "volumes/" + service + "/" + volumeLabel
}

// PathPath returns the archive path prefix of a container path entry: the
// leading "/" is removed and every "/" becomes "__".
func PathPath(service, p string) string {
	return "paths/" + service + "/" + strings.ReplaceAll(strings.TrimLeft(p, "/"), "/", "__")
}
