package model

import (
	"runtime/debug"
	"strings"
)

var defaultVersion = "0.0.0-dev"

// Version returns the normalized module version without a leading "v" prefix.
func Version() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Path == ModulePath && info.Main.Version != "" && info.Main.Version != "(devel)" {
			return strings.TrimPrefix(info.Main.Version, "v")
		}
		for _, dep := range info.Deps {
			if dep.Path == ModulePath && dep.Version != "" && dep.Version != "(devel)" {
				return strings.TrimPrefix(dep.Version, "v")
			}
		}
	}
	return strings.TrimPrefix(defaultVersion, "v")
}
