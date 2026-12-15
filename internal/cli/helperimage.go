package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/noixdev/hortix/internal/buildinfo"
	"github.com/noixdev/hortix/internal/dockerx"
)

// helperImage returns the image for restore helper containers: the
// configured HORTIX_HELPER_IMAGE; else, when hortix runs in a container, the
// image of that container (Docker sets the hostname to the container ID
// prefix); else noixdev/hortix:<version> (the published tag has no "v").
func helperImage(ctx context.Context, d Deps, cfg Config, eng dockerx.Engine) (string, error) {
	if cfg.HelperImage != "" {
		return cfg.HelperImage, nil
	}
	fallback := "noixdev/hortix:" + helperImageTag(buildinfo.Version)
	if d.InContainer == nil || !d.InContainer() || d.Hostname == nil {
		return fallback, nil
	}
	host, err := d.Hostname()
	if err != nil || host == "" {
		return fallback, nil // no hostname: no own container to find
	}
	cs, err := eng.ListContainers(ctx)
	if err != nil {
		return "", fmt.Errorf("find own container for the helper image: %w", err)
	}
	for _, c := range cs {
		if strings.HasPrefix(c.ID, host) && c.Image != "" {
			return c.Image, nil
		}
	}
	return fallback, nil
}

// helperImageTag maps a build version to its published image tag. Releases are
// stamped with a leading "v" (v1.0.0), the image tags are not (1.0.0).
func helperImageTag(version string) string {
	if len(version) > 1 && version[0] == 'v' && version[1] >= '0' && version[1] <= '9' {
		return version[1:]
	}
	return version
}
