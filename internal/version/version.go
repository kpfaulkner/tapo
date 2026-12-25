// Package version tells which version of the programs this is.
package version

import "runtime/debug"

// release is the version of a release, such as v1.2.0. The Makefile sets it when
// building.
var release string

// String returns the version of a release. For other builds it returns the commit,
// with a + if there were changes since.
func String() string {
	info, _ := debug.ReadBuildInfo()
	return describe(release, info)
}

func describe(release string, info *debug.BuildInfo) string {
	if release != "" {
		return release
	}
	commit, changed := "", ""
	if info != nil {
		for _, s := range info.Settings {
			switch {
			case s.Key == "vcs.revision":
				commit = s.Value[:min(7, len(s.Value))]
			case s.Key == "vcs.modified" && s.Value == "true":
				changed = "+"
			}
		}
	}
	if commit == "" { // as with go run
		return "dev"
	}
	return commit + changed
}
