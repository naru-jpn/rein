package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/connect"
	"github.com/naru-jpn/rein/device"
)

// command runs against an open device handle.
type command func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error

// Validate names before connecting.
var commands = map[string]command{
	// Open already started the agent. Stop is handled before dispatch.
	"agent": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		st, err := h.Agent.Status(ctx)
		if err != nil {
			return err
		}
		extra := ""
		if st.CurrentApp != "" {
			extra = " currentApp=" + st.CurrentApp
		}
		fmt.Fprintf(env.out, "%s agent %s on %s: ready=%v features=%v%s\n",
			st.Platform, st.AgentVersion, h.Serial, st.Ready, st.Features, extra)
		return nil
	},
	"info": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		info, err := h.Agent.Info(ctx)
		if err != nil {
			return err
		}
		return printJSON(env.out, info)
	},
	"screenshot": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		fs := flag.NewFlagSet("screenshot", flag.ContinueOnError)
		fs.SetOutput(env.errOut)
		out := fs.String("o", "screenshot.png", "Output file")
		selectorStr := fs.String("selector", "", "Crop to a matching element")
		regionStr := fs.String("region", "", "Crop to x,y,width,height")
		scale := fs.Float64("scale", 0, "Scale factor between 0 and 1")
		logical := fs.Bool("logical", false, "Use logical resolution")
		annotate := fs.Bool("annotate", false, "Draw numbered element boxes")
		grid := fs.Bool("grid", false, "Overlay a coordinate grid")
		gridStep := fs.Int("grid-step", 0, "Grid spacing (default 100)")
		format := fs.String("format", "png", "Output format (png or jpeg)")
		quality := fs.Int("quality", 0, "JPEG quality (1–100, default 75)")
		if err := fs.Parse(a); err != nil {
			return err
		}
		opts := device.ScreenshotOptions{
			Scale:    *scale,
			Logical:  *logical,
			Annotate: *annotate,
			Grid:     *grid || *gridStep > 0,
			GridStep: *gridStep,
			Format:   *format,
			Quality:  *quality,
		}
		if *selectorStr != "" {
			sel, err := device.ParseSelector(*selectorStr)
			if err != nil {
				return err
			}
			opts.Selector = &sel
		}
		if *regionStr != "" {
			r, err := parseRegion(*regionStr)
			if err != nil {
				return err
			}
			opts.Region = r
		}
		png, err := h.Screenshot(ctx, opts)
		if err != nil {
			return err
		}
		if err := os.WriteFile(*out, png, 0o644); err != nil {
			return err
		}
		fmt.Fprintln(env.out, *out)
		return nil
	},
	"tree": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		fs := flag.NewFlagSet("tree", flag.ContinueOnError)
		fs.SetOutput(env.errOut)
		asJSON := fs.Bool("json", false, "Print JSON")
		app := fs.String("app", "", "Target iOS bundle ID")
		if err := fs.Parse(a); err != nil {
			return err
		}
		root, err := h.Agent.Tree(ctx, *app)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(env.out, root)
		}
		printTree(env.out, root, 0)
		return nil
	},
	"elements": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		fs := flag.NewFlagSet("elements", flag.ContinueOnError)
		fs.SetOutput(env.errOut)
		asJSON := fs.Bool("json", false, "Print JSON")
		if err := fs.Parse(a); err != nil {
			return err
		}
		list, err := h.Elements(ctx)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(env.out, list)
		}
		printElements(env.out, list)
		return nil
	},
	"wait-stable": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		if len(a) != 0 {
			return errors.New("usage: [-quiet 500ms] [-ignore <selector>]... wait-stable")
		}
		_, err := h.WaitStable(ctx, env.stable)
		return err
	},
	"find": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		fs := flag.NewFlagSet("find", flag.ContinueOnError)
		fs.SetOutput(env.errOut)
		all := fs.Bool("all", false, "Show all matches")
		if err := fs.Parse(a); err != nil {
			return err
		}
		sel, err := oneSelector(fs.Args())
		if err != nil {
			return err
		}
		if !*all {
			n, err := h.Find(ctx, sel)
			if err != nil {
				return err
			}
			fmt.Fprintln(env.out, describe(n))
			return nil
		}
		nodes, err := h.FindAll(ctx, sel)
		if err != nil {
			return err
		}
		for _, n := range nodes {
			fmt.Fprintln(env.out, describe(n))
		}
		return nil
	},
	"wait": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		sel, err := oneSelector(a)
		if err != nil {
			return err
		}
		n, err := h.WaitFor(ctx, sel)
		if err != nil {
			return err
		}
		fmt.Fprintln(env.out, describe(n))
		return nil
	},
	"wait-gone": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		sel, err := oneSelector(a)
		if err != nil {
			return err
		}
		return h.WaitGone(ctx, sel)
	},
	"wait-change": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		switch len(a) {
		case 0:
			return h.WaitChange(ctx, agent.Rect{})
		case 1:
			sel, err := device.ParseSelector(a[0])
			if err != nil {
				return err
			}
			return h.WaitChangeSelector(ctx, sel)
		case 4:
			r, err := parseRectArgs(a)
			if err != nil {
				return err
			}
			return h.WaitChange(ctx, r)
		}
		return errors.New("usage: wait-change [<selector> | <x> <y> <w> <h>]")
	},
	"wait-visual-stable": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		switch len(a) {
		case 0:
			return h.WaitVisualStable(ctx, agent.Rect{}, env.stable.Quiet)
		case 1:
			sel, err := device.ParseSelector(a[0])
			if err != nil {
				return err
			}
			return h.WaitVisualStableSelector(ctx, sel, env.stable.Quiet)
		case 4:
			r, err := parseRectArgs(a)
			if err != nil {
				return err
			}
			return h.WaitVisualStable(ctx, r, env.stable.Quiet)
		}
		return errors.New("usage: [-quiet 500ms] wait-visual-stable [<selector> | <x> <y> <w> <h>]")
	},
	"tap": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		if len(a) == 2 {
			if p, err := point(a[0], a[1]); err == nil {
				return h.Agent.Tap(ctx, p)
			}
		}
		sel, err := oneSelector(a)
		if err != nil {
			return err
		}
		return h.Tap(ctx, sel)
	},
	"double-tap": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		p, err := pointArgs(a, 2)
		if err != nil {
			return err
		}
		return h.Agent.DoubleTap(ctx, p)
	},
	"long-press": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		p, err := pointArgs(a, 2)
		if err != nil {
			return err
		}
		return h.Agent.LongPress(ctx, p, msArg(a, 2))
	},
	"swipe": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		if len(a) < 4 {
			return errors.New("usage: swipe <x1> <y1> <x2> <y2> [ms]")
		}
		from, err1 := point(a[0], a[1])
		to, err2 := point(a[2], a[3])
		if err := errors.Join(err1, err2); err != nil {
			return err
		}
		return h.Agent.Swipe(ctx, from, to, msArg(a, 4))
	},
	"scroll-to": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		fs := flag.NewFlagSet("scroll-to", flag.ContinueOnError)
		fs.SetOutput(env.errOut)
		in := fs.String("in", "", "Scroll within this element")
		if err := fs.Parse(a); err != nil {
			return err
		}
		a = fs.Args()
		if len(a) == 0 || len(a) > 3 {
			return errors.New("usage: scroll-to [-in <selector>] <selector> [down|up|left|right] [max]")
		}
		sel, err := device.ParseSelector(a[0])
		if err != nil {
			return err
		}
		var dir device.Direction
		var max int
		if len(a) > 1 {
			dir = device.Direction(a[1])
		}
		if len(a) > 2 {
			if max, err = strconv.Atoi(a[2]); err != nil {
				return err
			}
		}
		opts, err := device.ParseScroll(dir, max, *in)
		if err != nil {
			return err
		}
		n, err := h.ScrollTo(ctx, sel, opts)
		if err != nil {
			return err
		}
		fmt.Fprintln(env.out, describe(n))
		return nil
	},
	"pinch": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		if len(a) < 3 {
			return errors.New("usage: pinch <x> <y> <scale> [ms]")
		}
		p, err := point(a[0], a[1])
		if err != nil {
			return err
		}
		scale, err := strconv.ParseFloat(a[2], 64)
		if err != nil {
			return err
		}
		return h.Agent.Pinch(ctx, p, scale, msArg(a, 3))
	},
	"gesture": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		pointers, err := parseGesture(a)
		if err != nil {
			return err
		}
		return h.Agent.Gesture(ctx, pointers)
	},
	"type": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		if len(a) != 1 {
			return errors.New("usage: type <text>")
		}
		return h.Agent.TypeText(ctx, a[0])
	},
	"type-into": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		if len(a) != 2 {
			return errors.New("usage: type-into <selector> <text>")
		}
		sel, err := device.ParseSelector(a[0])
		if err != nil {
			return err
		}
		return h.TypeInto(ctx, sel, a[1])
	},
	"clear": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		if len(a) != 1 {
			return errors.New("usage: clear <selector>")
		}
		sel, err := device.ParseSelector(a[0])
		if err != nil {
			return err
		}
		return h.Clear(ctx, sel)
	},
	"key": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		if len(a) != 1 {
			return errors.New("usage: key <name>")
		}
		return h.Agent.PressKey(ctx, agent.Key(a[0]))
	},
	"launch": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		if len(a) == 0 {
			return errors.New("usage: launch <appId> [args...]")
		}
		return h.Agent.Launch(ctx, a[0], a[1:]...)
	},
	"open-url": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		if len(a) != 1 && len(a) != 2 {
			return errors.New("usage: open-url <url> [appId]")
		}
		app := ""
		if len(a) == 2 {
			app = a[1]
		}
		return h.Agent.OpenURL(ctx, a[0], app)
	},
	"activate":  appCommand,
	"terminate": appCommand,
	"state":     appCommand,
	"reset":     appCommand,
	"logs": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		fs := flag.NewFlagSet("logs", flag.ContinueOnError)
		fs.SetOutput(env.errOut)
		lines := fs.Int("n", 200, "Number of lines")
		crash := fs.Bool("crash", false, "Only show crashes and exceptions")
		if err := fs.Parse(a); err != nil {
			return err
		}
		out, err := h.Logs(ctx, *lines, *crash)
		if err != nil {
			return err
		}
		_, err = fmt.Fprint(env.out, out)
		return err
	},
	"orientation": func(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
		switch len(a) {
		case 0:
			o, err := h.Agent.Orientation(ctx)
			if err != nil {
				return err
			}
			fmt.Fprintln(env.out, o)
			return nil
		case 1:
			return h.Agent.SetOrientation(ctx, agent.Orientation(a[0]))
		}
		return errors.New("usage: orientation [portrait|landscapeLeft|landscapeRight|portraitUpsideDown]")
	},
	"shell": shellCommand,
}

func appCommand(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
	if len(a) != 1 {
		return fmt.Errorf("usage: %s <appId>", cmd)
	}
	switch cmd {
	case "activate":
		return h.Agent.Activate(ctx, a[0])
	case "terminate":
		return h.Agent.Terminate(ctx, a[0])
	case "reset":
		return h.ResetApp(ctx, a[0])
	}
	st, err := h.Agent.AppState(ctx, a[0])
	if err != nil {
		return err
	}
	fmt.Fprintln(env.out, st)
	return nil
}

func shellCommand(ctx context.Context, env *cliEnv, h *connect.Handle, cmd string, a []string) error {
	if h.Android == nil {
		return fmt.Errorf("%s is available only on Android", cmd)
	}
	if len(a) == 0 {
		return fmt.Errorf("usage: %s <command>", cmd)
	}
	res, err := h.Android.Shell(ctx, strings.Join(a, " "))
	if err != nil {
		return err
	}
	fmt.Fprint(env.out, res.Stdout)
	fmt.Fprint(env.errOut, res.Stderr)
	if res.ExitCode != 0 {
		return fmt.Errorf("exit status %d", res.ExitCode)
	}
	return nil
}

// parseGesture accepts a pointers object or a bare pointer array.
func parseGesture(a []string) ([]agent.Pointer, error) {
	var data []byte
	switch {
	case len(a) == 2 && a[0] == "-f":
		b, err := os.ReadFile(a[1])
		if err != nil {
			return nil, err
		}
		data = b
	case len(a) == 1:
		data = []byte(a[0])
	default:
		return nil, errors.New(`usage: gesture '{"pointers":[{"path":[{"x":100,"y":200,"t":0},{"x":100,"y":600,"t":500}]}]}' | gesture -f <file>`)
	}
	var wrapped struct {
		Pointers []agent.Pointer `json:"pointers"`
	}
	if err := json.Unmarshal(data, &wrapped); err == nil && wrapped.Pointers != nil {
		return wrapped.Pointers, nil
	}
	var bare []agent.Pointer
	if err := json.Unmarshal(data, &bare); err != nil {
		return nil, fmt.Errorf("gesture: bad JSON: %w", err)
	}
	return bare, nil
}

func oneSelector(a []string) (device.Selector, error) {
	if len(a) != 1 {
		return device.Selector{}, errors.New("expected one selector (quote it, e.g. 'text=OK')")
	}
	return device.ParseSelector(a[0])
}

func point(xs, ys string) (agent.Point, error) {
	x, err1 := strconv.ParseFloat(xs, 64)
	y, err2 := strconv.ParseFloat(ys, 64)
	if err := errors.Join(err1, err2); err != nil {
		return agent.Point{}, fmt.Errorf("bad coordinates %q %q", xs, ys)
	}
	return agent.Point{X: x, Y: y}, nil
}

func pointArgs(a []string, n int) (agent.Point, error) {
	if len(a) < n {
		return agent.Point{}, errors.New("expected <x> <y>")
	}
	return point(a[0], a[1])
}

// msArg returns zero for an omitted duration to select the agent default.
func msArg(a []string, i int) time.Duration {
	if len(a) > i {
		if v, err := strconv.Atoi(a[i]); err == nil {
			return time.Duration(v) * time.Millisecond
		}
	}
	return 0
}

func parseRectArgs(a []string) (agent.Rect, error) {
	var v [4]float64
	for i := range v {
		f, err := strconv.ParseFloat(strings.TrimSpace(a[i]), 64)
		if err != nil {
			return agent.Rect{}, err
		}
		v[i] = f
	}
	return agent.Rect{X: v[0], Y: v[1], Width: v[2], Height: v[3]}, nil
}

func parseRegion(s string) (agent.Rect, error) {
	parts := strings.Split(s, ",")
	if len(parts) != 4 {
		return agent.Rect{}, fmt.Errorf("region must be x,y,w,h, got %q", s)
	}
	r, err := parseRectArgs(parts)
	if err != nil {
		return agent.Rect{}, fmt.Errorf("region %q: %w", s, err)
	}
	if r.Width <= 0 || r.Height <= 0 {
		return agent.Rect{}, fmt.Errorf("region width and height must be positive: %q", s)
	}
	return r, nil
}
