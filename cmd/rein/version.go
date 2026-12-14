package main

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/naru-jpn/rein/internal/version"
)

func cmdVersion(env *cliEnv, args []string) error {
	v := version.Current()
	switch {
	case len(args) == 0:
		fmt.Fprintf(env.out, "rein %s (%s)\n", v.Version, v.Platform)
	case len(args) == 1 && args[0] == "--json":
		return json.NewEncoder(env.out).Encode(v)
	case len(args) == 1 && args[0] == "--verbose":
		fmt.Fprintf(env.out, "rein       %s\nCommit     %s\nGo         %s\nPlatform   %s\nAgent      %s\nBuild      %s\n", v.Version, v.Commit, v.Go, v.Platform, v.Agent, v.Build)
	default:
		return errors.New("usage: rein version [--verbose | --json]")
	}
	return nil
}
