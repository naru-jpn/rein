// Command rein automates Android and iOS devices. Run rein help for usage.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/connect"
	"github.com/naru-jpn/rein/device"
	"github.com/naru-jpn/rein/internal/mcp"
	"github.com/naru-jpn/rein/internal/server"
)

// cliEnv isolates output and options for each invocation.
type cliEnv struct {
	out    io.Writer
	errOut io.Writer
	stable device.Stable
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "rein:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	return runWithIO(args, os.Stdout, os.Stderr)
}

func runWithIO(args []string, out, errOut io.Writer) error {
	if len(args) > 0 && args[0] == "--version" {
		return cmdVersion(&cliEnv{out: out, errOut: errOut}, args[1:])
	}
	fs := flag.NewFlagSet("rein", flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() { showHelp(errOut, nil) }
	serial := fs.String("d", os.Getenv("REIN_DEVICE"), "Device serial or UDID (REIN_DEVICE)")
	timeout := fs.Duration("timeout", 15*time.Second, "Element wait timeout")
	port := fs.Int("port", agent.DefaultPort, "Device agent port")
	targetApp := fs.String("app", "", "Target iOS bundle ID")
	after := fs.String("after", "", "Print elements or tree after the UI settles")
	quiet := fs.Duration("quiet", device.DefaultQuiet, "Required quiet interval")
	var ignore stringList
	fs.Var(&ignore, "ignore", "Ignore matching elements during stability checks (repeatable)")
	var help bool
	fs.BoolVar(&help, "help", false, "Show help")
	fs.BoolVar(&help, "h", false, "Show help")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if help {
		return showHelp(out, fs.Args())
	}
	stableOpts, err := device.ParseStable(*quiet, ignore)
	if err != nil {
		return err
	}
	if *after != "" && *after != string(device.ViewElements) && *after != string(device.ViewTree) {
		return fmt.Errorf("-after must be elements or tree, not %q", *after)
	}
	if topic, ok := helpRequest(fs.Args()); ok {
		return showHelp(out, topic)
	}
	env := &cliEnv{out: out, errOut: errOut, stable: stableOpts}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	// Keep the agent running for the next invocation.
	opts := connect.Options{
		Port:    *port,
		Detach:  true,
		Timeout: *timeout,
		AppID:   *targetApp,
		Logf:    func(format string, args ...any) { fmt.Fprintf(env.errOut, "rein: "+format+"\n", args...) },
	}

	cmd, rest := fs.Arg(0), fs.Args()[1:]
	// Allow literal help text as input, e.g. rein type -- --help.
	if len(rest) == 2 && rest[0] == "--" && (cmd == "type" || cmd == "tap" || cmd == "wait" || cmd == "wait-gone" || cmd == "clear") {
		rest = rest[1:]
	}
	switch cmd {
	case "doctor":
		return cmdDoctor(ctx, env, rest)
	case "setup":
		return cmdSetup(ctx, env, rest)
	case "version":
		return cmdVersion(env, rest)
	case "devices":
		return cmdDevices(ctx, env, opts)
	case "serve":
		return cmdServe(ctx, env, rest, opts)
	case "mcp":
		if len(rest) != 0 {
			return errors.New("usage: rein [-d serial] [-timeout 15s] [-port 7100] [-app bundleId] mcp")
		}
		return mcp.New(opts, *serial).Serve(ctx, os.Stdin, out)
	case "agent":
		if len(rest) != 1 || (rest[0] != "start" && rest[0] != "stop") {
			return errors.New("usage: agent start | stop")
		}
		if rest[0] == "stop" {
			return connect.StopAgent(ctx, *serial, opts)
		}
	case "install":
		// Installation does not require a running agent.
		if len(rest) != 1 {
			return errors.New("usage: install <file.apk|file.app|file.ipa>")
		}
		return connect.Install(ctx, *serial, rest[0], opts)
	default:
		// Validate the command before potentially starting Xcode.
		if commands[cmd] == nil {
			return fmt.Errorf("unknown command %q (see `rein help`)", cmd)
		}
	}

	h, err := connect.Open(ctx, *serial, opts)
	if err != nil {
		return err
	}
	defer h.Close()
	if err := commands[cmd](ctx, env, h, cmd, rest); err != nil || *after == "" {
		return err
	}
	snap, err := h.Settle(ctx, device.View(*after), env.stable)
	if err != nil {
		return err
	}
	if !snap.Stable {
		fmt.Fprintln(env.errOut, "warning: the screen did not settle; showing the last one")
	}
	if snap.Tree != nil {
		printTree(env.out, snap.Tree, 0)
	} else {
		printElements(env.out, snap.Elements)
	}
	return nil
}

// stringList collects repeatable flag values.
type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ",") }

func (l *stringList) Set(v string) error {
	*l = append(*l, v)
	return nil
}

func cmdDevices(ctx context.Context, env *cliEnv, opts connect.Options) error {
	list, err := connect.List(ctx, opts)
	if err != nil {
		fmt.Fprintln(env.errOut, "warning:", err)
	}
	w := tabwriter.NewWriter(env.out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "SERIAL\tPLATFORM\tKIND\tSTATE\tMODEL")
	for _, e := range list {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", e.Serial, e.Platform, e.Kind, dash(e.State), dash(e.Model))
	}
	return w.Flush()
}

func cmdServe(ctx context.Context, env *cliEnv, a []string, opts connect.Options) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(env.errOut)
	addr := fs.String("addr", "127.0.0.1:7200", "Listen address")
	allowRemote := fs.Bool("allow-remote", false, "Allow non-loopback listeners")
	token := fs.String("token", os.Getenv("REIN_SERVE_TOKEN"), "Bearer token (REIN_SERVE_TOKEN)")
	if err := fs.Parse(a); err != nil {
		return err
	}
	srv := server.New(opts)
	srv.AllowRemote = *allowRemote
	srv.Token = *token
	return srv.ListenAndServe(ctx, *addr)
}
