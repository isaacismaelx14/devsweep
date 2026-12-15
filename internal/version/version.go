// Package version holds the build version. Release builds inject it:
//
//	go build -ldflags "-X github.com/isaacismaelx14/devsweep/internal/version.Version=1.2.3"
package version

// Version is the release version without a leading "v", or "dev" for a build
// that was not given one.
var Version = "dev"
