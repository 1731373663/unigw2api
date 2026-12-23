// Package buildinfo exposes the source revision the binary was built from.
package buildinfo

import (
	"runtime/debug"
	"strings"
)

// Commit is injected at build time via:
//
//	-ldflags "-X unigw2api/internal/buildinfo.Commit=<git-sha>"
var Commit string

// SHA returns the full git commit SHA for this build, or "" when unavailable.
func SHA() string {
	if commit := strings.TrimSpace(Commit); commit != "" {
		return commit
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				return strings.TrimSpace(setting.Value)
			}
		}
	}
	return ""
}
