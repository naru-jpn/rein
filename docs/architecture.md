# Architecture and development

The Go host implements selectors, waiting, scrolling, annotations and device
discovery. Native agents capture the UI and inject input through platform APIs.
Keeping the control loop in Go lets all four front ends share the same semantics.

## Package boundaries

The module is `github.com/naru-jpn/rein`. Its host packages use only the Go
standard library. Start with `go doc ./connect` and `go doc ./device`.

```mermaid
flowchart TD
    cli["cmd/rein"] --> server["internal/server"]
    cli --> mcp["internal/mcp"]
    cli --> doctor["internal/doctor"]
    cli --> version["internal/version"]
    cli --> connect
    server --> connect
    mcp --> connect
    connect --> android
    connect --> ios
    connect --> device
    doctor --> android
    doctor --> ios
    android --> adb
    ios --> usbmux
    android --> device
    ios --> device
    device --> agent
    android --> setup["internal/setup"]
    ios --> setup
    setup --> assets["internal/assets"]
    version --> assets
```

The diagram shows the main dependencies. Keep imports acyclic.

- `agent` defines the [wire types and client](agent-protocol.md). A caller-supplied
  dialer lets HTTP reuse connections over ADB, usbmux and TCP. `agent`, `adb`
  and `usbmux` have no dependencies on other rein packages.
- `device` interprets normalized roles and checked state. It has no dependency on
  either platform package. The platform agents decide how native attributes map to roles.
- `android` and `ios` each expose `Devices`, `Connect`, `Install` and `StopAgent`.
  Both device types embed `*device.Device` and add platform operations.
- `connect` resolves serials and UDIDs and exposes a common handle. Its Android
  and iOS options retain public transport types. The doctor checks each platform independently.
- `cmd/rein` handles help before device resolution. Every invocation has its own
  flags and output streams. HTTP and MCP implementations live under `internal/`.
- `scripts/release.py` prepares build inputs and archives. Generated payloads and
  distribution archives stay outside source control.

## Connection lifecycle

```mermaid
sequenceDiagram
    participant Caller
    participant Host as connect
    participant OS as android or ios
    participant Agent as Device agent
    Caller->>Host: Open with serial or UDID
    Host->>OS: Resolve target
    OS->>Agent: GET /status
    alt Compatible running agent
        Agent-->>OS: Ready
    else Missing or outdated
        OS->>OS: Prepare and start agent
        OS->>Agent: Poll /status until ready
    end
    OS-->>Host: Platform device
    Host-->>Caller: Handle
```

Discovery queries both platforms concurrently. Partial results remain usable if
one service fails. With an explicit serial, rein probes ADB and usbmuxd first,
then invokes simctl only if necessary. Simulator UDIDs prevent accidental reuse
of another simulator's port.

Go callers should close every handle. By default this stops agents started for
the handle. The CLI sets `Detach` so later commands can reuse the process.
Use `rein agent stop` to stop it explicitly.

The HTTP server initializes each device connection once. A per-device lock
serializes operations and close. Startup uses the server context so a canceled
request cannot interrupt another request's connection attempt. A transport
failure evicts the broken handle for the next request. Device port proxies use
separate streams so a long-lived WebSocket does not block taps or screenshots.

## Versions and artifacts

`internal/version` reports the CLI build, which defaults to `dev`. The release
script injects a CLI version at link time. The agent protocol has its own version.
A CLI-only change does not require reinstalling the APK.

Keep `agent.Version` in `agent/types.go` aligned with the Android `versionName`
in `agents/android/app/build.gradle.kts` and the iOS `MARKETING_VERSION` in
`agents/ios/tools/generate-project.py`. Regenerate the project using `make ios-project`.
`TestVersionMatchesAgents` checks the definitions and generated project.

An agent with the wrong version is replaced on Android or restarted on iOS.
When changing the agent, rebuild the corresponding artifacts before testing.

| Target | Resolution order |
| --- | --- |
| Android | Explicit Go option, `REIN_ANDROID_AGENT_APK`, then the embedded APK or a development APK |
| iOS | Explicit run file, `REIN_IOS_XCTESTRUN`, matching setup record, then local products in development builds |

Development builds work without generated payloads. With the `embedded` tag,
`internal/assets` includes the Android APK, plus an iOS source ZIP on macOS.
`internal/setup` stores files in the user cache by agent version. Android uses
a SHA-256 filename and checks the bytes before reuse. iOS builds use isolated
directories and publish the active record by rename after Xcode succeeds.
Simulator and device records are independent, as are development and standalone
records. Embedded builds check Xcode, source digest and signing choices before
reusing setup output. See [building archives](setup.md#building-archives-locally).

## Native implementations

Android instrumentation runs an HTTP server inside `AgentInstrumentation.kt`.
`Agent.kt` maps requests to UiAutomation and package operations. `Gesture.kt`
converts paths into MotionEvents. Keep the fixture APK separate from the agent.

The iOS agent runs as a long-lived UI test under `agents/ios/AgentUITests/`.

| File | Responsibility |
| --- | --- |
| `AgentTests.swift` | Start the server and record XCTest failures |
| `HTTPServer.swift` | Parse HTTP and dispatch work on the main thread |
| `Agent.swift` | Route requests and manage app targets and screenshots |
| `Tree.swift` | Normalize snapshots and clip visible nodes |
| `Input.swift` | Map orientation, gestures, text entry and keys |
| `ReinEventSynthesizer.m` and `ReinSnapshot.m` | Resolve optional private APIs dynamically and expose fallbacks to Swift |

When adding native files, update the source lists in the generator and run
`make ios-project`. Keep the release script's source allowlist in sync.

## Extending rein

1. For a new operation built from existing requests, start in `device`. Add the
   relevant CLI, HTTP or MCP interface and tests.
2. For a new device capability, specify the wire contract and version first.
   Implement it in both agents or return `unsupported`. Add a typed client
   method to `agent`, then expose the operation through the host.
3. For a new connection mechanism, supply an `agent.Dialer` or implement
   `ios.Launcher`. Register new platforms through `connect`.

## Tests

```sh
make test
go test -race ./...
make test-android-agent
make test-ios-agent
```

Host tests use `internal/testpipe` and `net.Pipe` to simulate services in memory.
Run JVM tests with the Android toolchain and Swift HTTP tests on macOS.
`make test-agents` runs both. After preparing payloads with `make release`,
run `go test -tags embedded ./...` for standalone behavior.

### End-to-end tests

Use a dedicated test device. These tests launch the fixture, inject gestures,
change orientation and exercise permission prompts. The fixture exposes touch
counts, pinch scale and lift positions through the UI hierarchy.

```sh
make host android-agent
./bin/rein -d emulator-5554 install agents/android/fixture/build/outputs/apk/debug/fixture-debug.apk
make e2e DEVICE=emulator-5554
```

On iOS, the runner installs HostApp. Set `UDID` to the selected target.

```sh
./bin/rein setup ios
make e2e DEVICE="$UDID"
```

For a signed or custom build, set `REIN_E2E_IOS_FIXTURE` to the actual host
bundle ID, for example `com.example.rein.host` when using `com.example.rein`
as the prefix. See [setup](setup.md#physical-device) for signing.
