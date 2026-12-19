// Package version holds the build version, set at link time.
package version

// Version is overwritten by the build:
// -ldflags "-X github.com/petebeegle-lab/orthanc/internal/version.Version=<v>".
var Version = "dev"
