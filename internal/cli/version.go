package cli

import (
	"runtime/debug"
	"strings"
)

var (
	Version = "dev"
	Commit  = ""
	Date    = ""
)

// go install uses module metadata instead of the release build's linker flags.
func init() {
	if Version != "dev" {
		return
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		Version = strings.TrimPrefix(info.Main.Version, "v")
	}
}

func versionString() string {
	value := "tripsy version " + Version
	if Commit != "" {
		value += " (" + Commit + ")"
	}
	if Date != "" {
		value += " " + Date
	}
	return value
}
