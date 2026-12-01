// Package version holds the build version, overridable via -ldflags.
package version

// Version is set at build time: -ldflags "-X github.com/hanhan258/group-ping/internal/version.Version=v0.1.0"
var Version = "dev"
