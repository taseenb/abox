// Package buildinfo holds what the build stamps into the binary.
package buildinfo

// Version is set by scripts/build.sh with -ldflags -X; "dev" otherwise.
var Version = "dev"
