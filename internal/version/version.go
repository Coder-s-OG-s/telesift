// Package version holds build information, set at build time with -ldflags.
package version

import "fmt"

// Set with -ldflags "-X github.com/Coder-s-OG-s/telesift/internal/version.Version=..." and so on.
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

// String returns a one-line description of the build.
func String() string {
	return fmt.Sprintf("telesift %s (commit %s, built %s)", Version, Commit, Date)
}
