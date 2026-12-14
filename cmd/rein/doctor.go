package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/naru-jpn/rein/internal/doctor"
	"github.com/naru-jpn/rein/internal/version"
)

func cmdDoctor(ctx context.Context, env *cliEnv, args []string) error {
	target := ""
	asJSON := false
	for _, a := range args {
		switch {
		case a == "--json" && !asJSON:
			asJSON = true
		case (a == "android" || a == "ios") && target == "":
			target = a
		default:
			return errors.New("usage: rein doctor [android | ios] [--json]")
		}
	}
	return writeDiagnosis(env, doctor.Run(ctx, target), asJSON)
}

func writeDiagnosis(env *cliEnv, platforms []doctor.Platform, asJSON bool) error {
	v := version.Current()
	ready := false
	for _, p := range platforms {
		ready = ready || p.Ready
	}
	if asJSON {
		if err := json.NewEncoder(env.out).Encode(map[string]any{"version": v, "ready": ready, "platforms": platforms}); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(env.out, "rein %s (%s)\n", v.Version, v.Platform)
		for _, p := range platforms {
			fmt.Fprintf(env.out, "\n%s\n", p.Name)
			for _, c := range p.Checks {
				fmt.Fprintf(env.out, "  [%s] %s\n", c.Status, c.Message)
				if c.Hint != "" {
					fmt.Fprintf(env.out, "    %s\n", c.Hint)
				}
			}
		}
	}
	if !ready {
		return errors.New("no requested platform is ready")
	}
	return nil
}
