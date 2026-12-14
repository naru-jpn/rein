// Package version describes the CLI build independently of the agent protocol.
package version

import (
	"runtime"
	"runtime/debug"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/internal/assets"
)

var CLI = "dev"

type Info struct {
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	Go       string `json:"go"`
	Platform string `json:"platform"`
	Agent    string `json:"agent"`
	Build    string `json:"build"`
}

func Current() Info {
	info := Info{CLI, "unknown", runtime.Version(), runtime.GOOS + "/" + runtime.GOARCH, agent.Version, "development"}
	if b, ok := debug.ReadBuildInfo(); ok {
		for _, s := range b.Settings {
			if s.Key == "vcs.revision" {
				info.Commit = s.Value
			}
		}
	}
	if assets.Embedded {
		info.Build = "embedded"
	}
	return info
}
