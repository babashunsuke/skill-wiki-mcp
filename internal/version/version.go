// Package version reports the version of this build.
package version

import (
	"runtime/debug"
	"strings"
)

// version is set at link time by scripts/package.sh:
//
//	-ldflags "-X github.com/babashunsuke/skill-wiki-mcp/internal/version.version=v0.5.0-23-ge3d1aea"
var version = ""

// String returns the build version without a leading "v": the value set at
// link time, else the module version Go recorded (go install, or go build in
// a Git checkout), else "dev".
func String() string {
	v := version
	if v == "" {
		if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
			v = bi.Main.Version
		}
	}
	if v == "" {
		return "dev"
	}
	return strings.TrimPrefix(v, "v")
}
