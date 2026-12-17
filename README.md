# <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/trace-dark.svg"><img align="absmiddle" src="docs/assets/trace.svg" width="44" height="44" alt=""></picture> rein

**Mobile automation for developers and AI agents.**

Inspect and control iOS and Android apps from a terminal, a script, or an AI agent.
Use the same selectors to tap a button, wait for a screen to settle, and see what you can do next.

![Mooring — A red rope wraps around a blue cleat and curls into a loop.](docs/assets/mooring.svg)

```sh
rein elements
rein -after elements tap 'text="Settings"'
```

On a screen with a **Settings** button, the second command waits for the button, taps it,
then prints the new screen's controls and text once the UI tree settles.

[Install](#installation) · [Quick start](#quick-start) · [MCP](#ai-agents) · [HTTP API](#http-api) · [Go library](#go-library)

## Why rein?

- **Copy a selector from the screen.** Each row in `rein elements` ends with a selector you can pass directly to the next command.
- **Wait for what matters.** Wait for a control to appear, a loading indicator to disappear, or a region of the screen to stop changing.
- **Give agents a compact view.** Start with visible controls and text. Request a numbered screenshot when layout matters.
- **Run locally.** The CLI talks to native device agents. It needs no Appium server or Node.js runtime.

## Installation

Build from a checkout or use a [standalone archive](#standalone-archives), then set up your target device.

### Build from source

With Go 1.22 or later and Make installed, run these commands from the repository root.

```sh
make host
export PATH="$PWD/bin:$PATH"
rein version
```

### Standalone archives

If you have a rein archive, extract it and put the `rein` executable on your `PATH`.
Run `rein version --verbose` and check that the build type is `embedded`.
The binary includes the Android APK and, on macOS, the iOS agent sources.
Continue with [Android](#android) or [iOS](#ios).

To build local archives for all supported hosts, see [Building archives locally](docs/setup.md#building-archives-locally).

### Android

Install Android SDK Platform-Tools. To build the agent from source, also install
JDK 17 and Android SDK Platform 35. Set `JAVA_HOME` and `ANDROID_HOME` to your local installations.

```sh
make android-agent  # Source builds only
adb start-server
```

Start an emulator or connect a device with USB debugging enabled. Accept the
debugging prompt on the device, then run `rein doctor android`. The first command
that needs the agent installs the APK if the required version is missing.

### iOS

On a Mac with Xcode, choose one of the following.

```sh
# Simulator
rein setup ios

# Physical device — replace the example with your Apple development team ID
rein setup ios --team ABCDE12345
```

Boot a simulator or connect a trusted device over USB. Run `rein doctor ios`
to check the setup. See the [setup guide](docs/setup.md) for signing,
Developer Mode, and troubleshooting.

## Quick start

Unlock your device and open an app you want to inspect.

```sh
rein devices
rein elements
```

With one connected device, rein selects it automatically. With several, use
`rein -d emulator-5554 elements` or set `REIN_DEVICE` to a serial or UDID from `rein devices`.

For example, a screen with two buttons might show the following rows.

```text
0 tap Button "Settings" [16,100 160x48]  text="Settings"
1 tap Button "Help"     [16,160 160x48]  text="Help"
```

Copy the last column from a row on your screen. Quote the selector so your shell
passes it through unchanged.

```sh
rein -after elements tap 'text="Settings"'
```

The output is another list of elements. Repeat with a selector from that list,
or save a screenshot with boxes and numbers that correspond to the elements.

```sh
rein screenshot -annotate -o screen.png
```

The device agent stays running between commands. Run `rein agent stop` when you're done.

## Usage

Run `rein help` for the full list or `rein tap --help` for examples. Help works offline.

Use selectors that match your app. Global flags such as `-timeout` and `-after`
go before the command.

```sh
# Find all visible text inputs, then type into the first one
rein find -all 'role=input'
rein type-into 'role=input#0' 'coffee'

# Wait up to 20 seconds for a loading indicator to disappear
rein -timeout 20s wait-gone 'text=Loading'

# Scroll until a label is visible
rein scroll-to 'text=Privacy'

# Wait for a 300 × 200 region to stop changing for one second
rein -quiet 1s wait-visual-stable 0 0 300 200
```

For a script, use `rein elements -json`. For the full accessibility hierarchy,
use `rein tree -json`. See the [selector and wait reference](docs/reference.md)
for matching rules and platform differences.

## AI agents

The built-in [Model Context Protocol server](docs/mcp.md) runs over stdio.
For clients that use `mcpServers`, replace the path below with the absolute path
printed by `command -v rein`. The client starts the server for you.

```json
{
  "mcpServers": {
    "rein": {
      "command": "/absolute/path/to/rein",
      "args": ["mcp"]
    }
  }
}
```

Try this prompt with a test device connected.

> List the connected devices. If there is only one, inspect the current screen
> and tell me which controls are available. Take an annotated screenshot if
> the labels are ambiguous. Don't tap anything.

The server can also interact with apps. Use a test device and review your
client's tool permissions before granting access.

## HTTP API

Start the local server in one terminal.

```sh
rein serve
```

In another terminal, list devices and substitute a returned serial or UDID
for the example below.

```sh
curl -sS http://127.0.0.1:7200/devices
curl -sS http://127.0.0.1:7200/devices/emulator-5554/elements
```

Use `GET /devices/{serial}/observe?annotate=1` for elements and an annotated screenshot
in one response. Add `&include=hierarchy` to trace each result back to its
original control, even when its caption comes from a child. See
[Inspect a control in context](docs/http-api.md#inspect-a-control-in-context)
for drawing order, window information and optional Android cache resets.

The server listens on loopback by default. See the
[HTTP API reference](docs/http-api.md) for authentication and request formats.

## Go library

Save this example as `main.go` in a new subdirectory of the checkout.
Run `go run .` there with one device connected and the agent prepared as above.
For Android, build the local APK or set `REIN_ANDROID_AGENT_APK` to its path.

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/naru-jpn/rein/connect"
)

func main() {
	ctx := context.Background()
	phone, err := connect.Open(ctx, "", connect.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer phone.Close()

	elements, err := phone.Elements(ctx)
	if err != nil {
		log.Print(err)
		return
	}
	for _, element := range elements {
		fmt.Println(element.Selector)
	}
}
```

## Platform support

| Target | Host | Runtime requirements |
|---|---|---|
| Android device or emulator | macOS, Linux | Running ADB server and an authorized device or emulator |
| iOS Simulator | macOS | Xcode and a simulator runtime |
| iOS device | macOS | Xcode, USB connection, and a signing team |

The archive build targets ARM64 and x86-64 on both hosts. The macOS ARM64 archive has been tested with iOS Simulator setup. The other targets have been cross-compiled.

## How it works

```mermaid
flowchart TD
    CLI[CLI] --> Core[Go library]
    HTTP[HTTP API] --> Core
    MCP[MCP server] --> Core
    Core -->|ADB| Android[Android Instrumentation]
    Core -->|USB or Simulator| iOS[iOS XCUITest]
```

The host matches selectors and handles waits. The on-device agents read the UI
tree, capture screenshots, and perform gestures.

## Documentation

- [Quick start](docs/quickstart.md) and [setup and troubleshooting](docs/setup.md)
- [CLI commands](docs/cli.md) and [selectors, waits, and gestures](docs/reference.md)
- [MCP tools](docs/mcp.md) and [HTTP endpoints](docs/http-api.md)
- [Architecture](docs/architecture.md) and [device agent protocol](docs/agent-protocol.md)

## Contributing

Run `make test` to check the host without a device. The [contributing guide](CONTRIBUTING.md)
covers setup, agent tests and pull requests.

See the [changelog](CHANGELOG.md) for recent changes. To report a vulnerability
privately, follow the [security policy](SECURITY.md).

## License

Licensed under the [MIT License](LICENSE).
See [third-party notices](THIRD_PARTY_NOTICES.md) for bundled components.
