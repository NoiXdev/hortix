// Package buildinfo carries values stamped into the binary at build time.
package buildinfo

// Version is the release version. It is a variable so the linker can set it:
//
//	-ldflags "-X github.com/noixdev/hortix/internal/buildinfo.Version=1.2.3"
var Version = "dev"
