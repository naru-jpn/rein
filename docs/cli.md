# CLI reference

```text
rein [global options] <command> [arguments]
```

Run `rein help` for an overview. Both `rein help tap` and `rein tap --help`
show usage and examples without connecting to a device. Use `rein setup ios --help`
for a nested command. Help and normal results go to stdout. Diagnostics go to stderr.
Pass a literal help flag with `rein type -- --help`. The CLI exits with 0 on success and 1 on failure.

## Global options

Place global flags before the command and command-specific flags before its positional arguments.

| Flag | Default | Behavior |
| --- | --- | --- |
| `-d serial` | `REIN_DEVICE` | Select a serial or UDID. Omit only when one device is available. |
| `-timeout duration` | `15s` | Limit waits. Use Go durations such as `750ms` or `1m`. |
| `-port number` | `7100` | Select the device agent port. Use a different port per simulator. |
| `-app bundleID` | Current target | Override the iOS target. |
| `-after elements` or `-after tree` | Off | After a connected action, wait for stability and print the resulting view. |
| `-quiet duration` | `500ms` | Set the quiet interval for hierarchy and visual stability. |
| `-ignore selector` | None | Exclude a subtree from hierarchy stability comparisons. Repeat as needed. |

```sh
rein -d emulator-5554 -timeout 20s -after elements tap 'text=Settings'
rein -quiet 1s -ignore 'id*=timer' wait-stable
rein -app com.apple.Preferences elements -json
```

## Environment and setup

| Command | Purpose |
| --- | --- |
| `version [--verbose \| --json]` | Show build information (alias --version) |
| `doctor [android \| ios] [--json]` | Check the environment without starting agents |
| `setup ios [--team ID] [--bundle-prefix PREFIX] [--force]` | Build the simulator agent or sign a device build with --team |
| `devices` | List devices, emulators and simulators |
| `agent start \| stop` | Start the device agent and print its status, or stop it |
| `info` | Print OS, model and screen information as JSON |
| `logs [-n 200] [-crash]` | Read recent Android or iOS Simulator logs |
| `orientation [portrait\|landscapeLeft\|landscapeRight\|portraitUpsideDown]` | Read or change the screen orientation |

## Inspect

| Command | Purpose |
| --- | --- |
| `elements [-json]` | List visible controls and text with selectors |
| `tree [-json] [-app bundleID]` | Print the UI hierarchy, optionally for a specific iOS app |
| `screenshot [-o file] [-selector selector \| -region x,y,w,h] [-scale factor] [-logical] [-annotate] [-grid] [-grid-step points] [-format png\|jpeg] [-quality 1..100]` | Capture the screen (default screenshot.png) |
| `find [-all] <selector>` | Find matching elements without waiting |

## Wait

| Command | Purpose |
| --- | --- |
| `wait <selector>` | Wait for an element to appear |
| `wait-gone <selector>` | Wait for an element to disappear |
| `wait-stable` | Wait for a quiet UI hierarchy |
| `wait-change [<selector> \| <x> <y> <width> <height>]` | Wait for pixels to change in a region or across the screen |
| `wait-visual-stable [<selector> \| <x> <y> <width> <height>]` | Wait for pixels to stop changing |

## Interact

| Command | Purpose |
| --- | --- |
| `tap <selector> \| <x> <y>` | Wait for and tap an element, or tap coordinates |
| `double-tap <x> <y>` | Tap twice at a point |
| `long-press <x> <y> [ms]` | Hold a point (default 1000 ms) |
| `swipe <x1> <y1> <x2> <y2> [ms]` | Drag between points (default 300 ms) |
| `scroll-to [-in selector] <selector> [down\|up\|left\|right] [max]` | Scroll until an element is visible |
| `pinch <x> <y> <scale> [ms]` | Pinch at a point (scale above 1 zooms in) |
| `gesture <json> \| -f <file>` | Play pointer paths from JSON (see docs/reference.md) |
| `type <text>` | Enter text in the focused field |
| `type-into <selector> <text>` | Tap a field and enter text |
| `clear <selector>` | Tap a field and clear it |
| `key <home\|back\|enter\|delete\|volumeUp\|volumeDown\|appSwitch>` | Send a system key |

## Apps

| Command | Purpose |
| --- | --- |
| `install <file.apk\|file.app\|file.ipa>` | Install an app on the selected device |
| `launch <appID> [args...]` | Start or restart an app |
| `activate <appID>` | Bring an app to the foreground |
| `terminate <appID>` | Stop an app |
| `state <appID>` | Read the running state of an app |
| `reset <appID>` | Erase app data on Android or iOS Simulator |
| `open-url <url> [appID]` | Open a URL with the system handler or a specific app |
| `shell <command>` | Run a shell command on Android |

## Integrations

| Command | Purpose |
| --- | --- |
| `serve [-addr host:port] [-allow-remote] [-token secret]` | Start the HTTP API on 127.0.0.1:7200 by default |
| `mcp` | Serve Model Context Protocol requests over stdio |

## Usage notes

- `rein --version` is an alias for `rein version`. JSON reports `version`, `commit`, `go`, `platform`, `agent` and `build`.
- `doctor` succeeds when at least one requested environment is ready. Disconnected devices produce warnings. Linux checks Android by default. JSON includes `ready` and a `platforms` array of checks.
- `setup ios` targets Simulator unless given a ten-character team ID. See [installation](setup.md#ios) for signing, rebuilding and cache behavior.
- Connected commands reuse the agent after exit. Use `rein agent stop` to stop it. Installation bypasses the agent.
- `screenshot` accepts a crop selector or a rectangle. Use `-logical` for one pixel per screen unit or `-scale 0.5` to halve the image dimensions. `-grid-step` sets spacing in screen units (default 100). JPEG quality defaults to 75.
- `logs` and `reset` require Android or iOS Simulator. **Reset removes app data.** `launch` supports startup arguments on iOS. `shell` runs with Android shell permissions.
- [Selectors and waits](reference.md) explains coordinates, gestures and platform limits. [HTTP](http-api.md) and [MCP](mcp.md) describe the two servers.

## Environment variables

| Variable | Purpose |
| --- | --- |
| `REIN_DEVICE` | Default serial or UDID |
| `REIN_SERVE_TOKEN` | Bearer token for `serve` unless overridden by `-token` |
| `REIN_ANDROID_AGENT_APK` | Explicit path to the Android agent APK |
| `REIN_IOS_XCTESTRUN` | Explicit path to an iOS agent run file |
| `DEVELOPER_DIR` | Xcode developer directory |
| `ADB_SERVER_SOCKET` | ADB server address in `tcp:host:port` form |
| `USBMUXD_SOCKET_ADDRESS` | usbmuxd socket path or TCP address |
| `TEST_RUNNER_REIN_DISABLE_PRIVATE_API` | Set to `1` before launching an iOS agent to use public XCTest APIs only |
