package main

import (
	"fmt"
	"io"
	"strings"
)

type helpEntry struct{ group, syntax, summary, example string }

var topics = []helpEntry{
	{"Getting started", "version [--verbose | --json]", "Show build information (alias --version)", "version --verbose"},
	{"Getting started", "doctor [android | ios] [--json]", "Check the environment without starting agents", "doctor android --json"},
	{"Getting started", "setup ios [--team ID] [--bundle-prefix PREFIX] [--force]", "Build the simulator agent or sign a device build with --team", "setup ios --team ABCDE12345"},
	{"Getting started", "devices", "List devices, emulators and simulators", "devices"},
	{"Getting started", "agent start | stop", "Start the device agent and print its status, or stop it", "agent start"},
	{"Getting started", "info", "Print OS, model and screen information as JSON", "info"},
	{"Getting started", "logs [-n 200] [-crash]", "Read recent Android or iOS Simulator logs", "logs -crash -n 50"},
	{"Getting started", "orientation [portrait|landscapeLeft|landscapeRight|portraitUpsideDown]", "Read or change the screen orientation", "orientation portrait"},
	{"Inspect", "elements [-json]", "List visible controls and text with selectors", "elements -json"},
	{"Inspect", "tree [-json] [-app bundleID]", "Print the UI hierarchy, optionally for a specific iOS app", "tree -json"},
	{"Inspect", "screenshot [-o file] [-selector selector | -region x,y,w,h] [-scale factor] [-logical] [-annotate] [-grid] [-grid-step points] [-format png|jpeg] [-quality 1..100]", "Capture the screen (default screenshot.png)", "screenshot -annotate -o screen.png"},
	{"Inspect", "find [-all] <selector>", "Find matching elements without waiting", "find -all 'role=input'"},
	{"Wait", "wait <selector>", "Wait for an element to appear", "wait 'text=Continue'"},
	{"Wait", "wait-gone <selector>", "Wait for an element to disappear", "wait-gone 'text=Loading'"},
	{"Wait", "wait-stable", "Wait for a quiet UI hierarchy", "-quiet 1s wait-stable"},
	{"Wait", "wait-change [<selector> | <x> <y> <width> <height>]", "Wait for pixels to change in a region or across the screen", "wait-change 0 0 300 200"},
	{"Wait", "wait-visual-stable [<selector> | <x> <y> <width> <height>]", "Wait for pixels to stop changing", "-quiet 1s wait-visual-stable"},
	{"Interact", "tap <selector> | <x> <y>", "Wait for and tap an element, or tap coordinates", "tap 'text=Settings'"},
	{"Interact", "double-tap <x> <y>", "Tap twice at a point", "double-tap 120 340"},
	{"Interact", "long-press <x> <y> [ms]", "Hold a point (default 1000 ms)", "long-press 120 340 800"},
	{"Interact", "swipe <x1> <y1> <x2> <y2> [ms]", "Drag between points (default 300 ms)", "swipe 200 600 200 200 350"},
	{"Interact", "scroll-to [-in selector] <selector> [down|up|left|right] [max]", "Scroll until an element is visible", "scroll-to 'text=Privacy' down 5"},
	{"Interact", "pinch <x> <y> <scale> [ms]", "Pinch at a point (scale above 1 zooms in)", "pinch 120 200 2"},
	{"Interact", "gesture <json> | -f <file>", "Play pointer paths from JSON (see docs/reference.md)", "gesture -f gesture.json"},
	{"Interact", "type <text>", "Enter text in the focused field", "type 'hello world'"},
	{"Interact", "type-into <selector> <text>", "Tap a field and enter text", "type-into 'role=input' 'hello'"},
	{"Interact", "clear <selector>", "Tap a field and clear it", "clear 'role=input'"},
	{"Interact", "key <home|back|enter|delete|volumeUp|volumeDown|appSwitch>", "Send a system key", "key home"},
	{"Apps", "install <file.apk|file.app|file.ipa>", "Install an app on the selected device", "install demo.apk"},
	{"Apps", "launch <appID> [args...]", "Start or restart an app", "launch com.android.settings"},
	{"Apps", "activate <appID>", "Bring an app to the foreground", "activate com.example.app"},
	{"Apps", "terminate <appID>", "Stop an app", "terminate com.example.app"},
	{"Apps", "state <appID>", "Read the running state of an app", "state com.example.app"},
	{"Apps", "reset <appID>", "Erase app data on Android or iOS Simulator", "reset com.example.test"},
	{"Apps", "open-url <url> [appID]", "Open a URL with the system handler or a specific app", "open-url 'https://example.org'"},
	{"Apps", "shell <command>", "Run a shell command on Android", "shell getprop ro.build.version.release"},
	{"Integrations", "serve [-addr host:port] [-allow-remote] [-token secret]", "Start the HTTP API on 127.0.0.1:7200 by default", "serve -addr 127.0.0.1:7200"},
	{"Integrations", "mcp", "Serve Model Context Protocol requests over stdio", "-d emulator-5554 mcp"},
}

func (h helpEntry) name() string { name, _, _ := strings.Cut(h.syntax, " "); return name }

const globalOptions = `Global options (before the command):
  -d serial       Select a device by serial or UDID (REIN_DEVICE)
  -app bundleID   Target an iOS app
  -port number    Set the device agent port (7100)
  -timeout 15s    Set the wait timeout
  -after view     Wait for the UI to settle and print elements or tree
  -quiet 500ms    Set the stability interval
  -ignore query   Ignore matching elements during UI stability checks (repeatable)`

func showHelp(w io.Writer, args []string) error {
	if len(args) == 0 {
		fmt.Fprintln(w, "rein — Mobile automation for developers and AI agents\n\nUsage: rein [options] <command> [arguments]")
		group := ""
		for _, h := range topics {
			if h.group != group {
				group = h.group
				fmt.Fprintf(w, "\n%s:\n", group)
			}
			fmt.Fprintf(w, "  %-21s %s\n", h.name(), h.summary)
		}
		fmt.Fprintln(w, "\n"+globalOptions+"\n\nExamples:\n  rein devices\n  rein elements\n  rein -after elements tap 'text=Settings'\n\nRun 'rein help <command>' or 'rein <command> --help' for details.")
		return nil
	}
	for _, h := range topics {
		if args[0] != h.name() {
			continue
		}
		if len(args) > 1 && !(len(args) == 2 && nested(args[0], args[1])) {
			break
		}
		fmt.Fprintf(w, "%s.\n\nUsage: rein [options] %s\n\nExamples:\n  rein %s\n", h.summary, h.syntax, h.example)
		switch h.name() {
		case "tap":
			fmt.Fprintln(w, "  rein tap 120 340\n  rein -after elements tap 'role=toggle,checked=false'\n\nCopy a selector from 'rein elements'. See also: find, wait, long-press.")
		case "setup":
			fmt.Fprintln(w, "  rein setup ios\n\nUse --force to rebuild. Device signing requires Xcode and a 10-character team ID.")
		case "doctor":
			fmt.Fprintln(w, "\nA missing device is a warning. Exit status 0 means at least one requested platform is ready.")
		case "serve":
			fmt.Fprintln(w, "\nSet REIN_SERVE_TOKEN to require bearer authentication. Use -allow-remote for non-loopback addresses.")
		case "screenshot":
			fmt.Fprintln(w, "\nUse -logical for one pixel per logical unit, -annotate for numbered boxes or -grid for coordinates.")
		}
		fmt.Fprintln(w, "\n"+globalOptions)
		return nil
	}
	return fmt.Errorf("unknown help topic %q (run 'rein help')", strings.Join(args, " "))
}

func nested(cmd, sub string) bool {
	return cmd == "setup" && sub == "ios" || cmd == "agent" && (sub == "start" || sub == "stop") || cmd == "doctor" && (sub == "ios" || sub == "android")
}

// Only intercept help at the command boundary. An app argument may itself be --help.
func helpRequest(args []string) ([]string, bool) {
	n := len(args)
	if n == 0 {
		return nil, true
	}
	if args[0] == "help" {
		return args[1:], true
	}
	if n == 2 || n == 3 && nested(args[0], args[1]) {
		if args[n-1] == "--help" || args[n-1] == "-h" {
			return args[:n-1], true
		}
	}
	return nil, false
}
