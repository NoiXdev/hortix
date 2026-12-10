package restore

import (
	"fmt"
	"os"

	"filippo.io/age"

	"github.com/noixdev/hortix/internal/archive"
)

// ReadManifestFile decrypts the archive at path and returns its manifest.
func ReadManifestFile(path string, ids []age.Identity) (archive.Manifest, error) {
	f, err := os.Open(path) //nolint:gosec // resolved archive path
	if err != nil {
		return archive.Manifest{}, fmt.Errorf("open archive: %w", err)
	}
	defer func() { _ = f.Close() }()
	m, err := archive.ReadManifest(f, ids)
	if err != nil {
		return archive.Manifest{}, fmt.Errorf("read manifest: %w", err)
	}
	return m, nil
}
