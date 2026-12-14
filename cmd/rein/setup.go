package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"regexp"

	"github.com/naru-jpn/rein/internal/setup"
)

func cmdSetup(ctx context.Context, env *cliEnv, args []string) error {
	usage := errors.New("usage: rein setup ios [--team TEAM_ID [--bundle-prefix PREFIX]] [--force]")
	if len(args) == 0 || args[0] != "ios" {
		return usage
	}
	fs := flag.NewFlagSet("setup ios", flag.ContinueOnError)
	fs.SetOutput(env.errOut)
	var opt setup.IOSOptions
	fs.StringVar(&opt.Team, "team", "", "Apple development team ID")
	fs.StringVar(&opt.Prefix, "bundle-prefix", "", "Bundle ID prefix for physical devices")
	fs.BoolVar(&opt.Force, "force", false, "Rebuild even when cached")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 || opt.Team == "" && opt.Prefix != "" {
		return usage
	}
	if opt.Team != "" {
		if !regexp.MustCompile("^[A-Za-z0-9]{10}$").MatchString(opt.Team) {
			return errors.New("expected a 10-character Apple team ID")
		}
		if opt.Prefix == "" {
			opt.Prefix = "io.rein.agent." + opt.Team
		}
		if !regexp.MustCompile("^[A-Za-z0-9-]+([.][A-Za-z0-9-]+)*$").MatchString(opt.Prefix) {
			return errors.New("invalid bundle prefix")
		}
	}
	path, err := setup.BuildIOS(ctx, opt, env.errOut)
	if err != nil {
		return err
	}
	fmt.Fprintf(env.out, "iOS agent ready: %s\n", path)
	return nil
}
