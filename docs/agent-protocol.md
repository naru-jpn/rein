# Device agent protocol (0.10.0)

This is the interface between the Go host and the Android Instrumentation or
iOS XCTest runner. For selectors, waits and device discovery use the
[host HTTP API](http-api.md) on port 7200.

## Transport

The device agent listens on `127.0.0.1:7100` by default. The host reaches it
through ADB, usbmux or simulator loopback. The port is configurable at launch.
Use HTTP/1.1 with UTF-8 JSON and a known `Content-Length` when sending a body.
Both agents support persistent connections, serialize operations, reject transfer
encoding and limit request bodies to 16 MiB.

Successful requests return HTTP 200 with the result directly in the body,
`{}` for actions without a result, or image bytes for screenshots.
Failures use an error envelope.

```json
{"error":{"code":"unsupported","message":"unsupported key on iOS: appSwitch"}}
```

| Status | Code | Meaning |
| --- | --- | --- |
| 400 | `bad_request` | Invalid parameters, framing, range or JSON |
| 404 | `not_found` | Unknown route or unavailable app |
| 501 | `unsupported` | Operation unavailable on this platform or runtime |
| 500 | `internal` | Agent or OS failure |

## Status and coordinates

`GET /status` identifies a running agent. For example, a simulator might return the following.

```json
{
  "ready": true,
  "platform": "ios",
  "agentVersion": "0.10.0",
  "features": ["gesture"],
  "currentApp": "com.apple.Preferences",
  "simulatorUDID": "EXAMPLE-UDID"
}
```

The host checks `agentVersion` against `agent.Version` and uses `simulatorUDID`
to detect a different simulator sharing the same port. Check for `gesture`
before requesting arbitrary pointer paths. Missing features imply no support.

`GET /info` reports the OS, model and current display geometry.

```json
{
  "platform": "ios",
  "osVersion": "18.2",
  "model": "iPhone",
  "screen": {"width": 393, "height": 852, "scale": 3}
}
```

Coordinates start at the upper left of the oriented screen. X increases rightward,
Y downward. Android uses pixels and iOS uses points. Multiply by `screen.scale`
to locate a point in the native image, accounting for any crop or downsampling.
Read `GET /orientation` or send `{"orientation":"landscapeLeft"}` to
`POST /orientation`. Values are `portrait`, `landscapeLeft`, `landscapeRight`
and `portraitUpsideDown`. A foreground app can prevent rotation.

## Screenshot

`GET /screenshot` returns PNG by default. Use `format=jpeg` or `format=jpg`
and optional `quality` (1–100, default 75). To crop, provide `x`, `y`, `w` and `h`
together in protocol units. Use `scale` greater than zero and at most one.
The host adds element annotations and grids after capture.

## Hierarchy

`GET /tree` returns a root node. Request `visible=1` to keep visible nodes
and their ancestors. On iOS, `app` overrides the target bundle ID and
`overlays=0` skips SpringBoard overlays.

```json
{
  "type": "Button",
  "role": "tap",
  "id": "login_button",
  "text": "Login",
  "frame": {"x": 20, "y": 600, "width": 353, "height": 48},
  "enabled": true,
  "visible": true
}
```

| Field | Android | iOS |
| --- | --- | --- |
| `type` | Class name | XCTest type such as Button or Cell |
| `role` | Normalized from class and action flags | Normalized from element type and traits |
| `id` | Resource ID | Accessibility identifier |
| `text` | Text excluding a displayed hint | Input value or label with title fallback |
| `label` | Content description | Accessibility label |
| `value` | State description on API 30+ | String representation of the value |
| `frame` | Bounds in screen pixels | Oriented frame in points |
| `visible` | Visible to user with nonempty bounds | Overlaps screen and enclosing scroll frames |
| `attrs` | Package, hint and platform flags | Placeholder and title when available |

Roles include `tap`, `input`, `toggle`, `scroll` and `text`. Nodes can also carry
`enabled`, `selected`, `focused`, `checked` and recursive `children`.
Empty fields may be omitted. Android includes system windows under a hierarchy
root and limits recursion to depth 128. On iOS the agent prepends SpringBoard
windows for permission alerts and share sheets, rotating their portrait frames
to match the app.

The iOS root carries `attrs.treeSource` (`application` or `springboard`).
When system windows are prepended to an app tree, each prepended root
carries `attrs.treeSource: springboard`. Descendants inherit their nearest
marked ancestor's source. Older agents may omit it. This identifies the
snapshot provider only. It does not establish stacking order, input
delivery or the absence of a system overlay. The compact element list
and child offsets remain unchanged.

### Android stacking and cache reset

The `drawingOrder` feature adds an integer of that name on native nodes.
Compare sibling values only. A larger value is drawn later. For separate
branches, compare the first diverging siblings. Ties and missing values
leave the order unresolved. Drawing order alone cannot identify which
control receives a tap.

The `windowLayer` feature adds `window` on matched window roots. It holds
`id`, `type`, `layer`, `active`, `focused` and, on API 30+, `displayId`.
Compare layers within one display and read only. A higher layer is in
front. An unfocused window may still intercept touches. Fallback roots
may lack window data. Preserve zero and false. Missing values are unknown.
Do not infer an iOS window layer from the order of merged child arrays.

Android API 34+ advertises `freshTree`. A raw `GET /tree?fresh=1` calls
`UiAutomation.clearCache()` before traversal and adds `"fresh":true` to
the root only on success. The host checks support and the acknowledgement
for each requested reset. It moves the acknowledgement to the HTTP
response envelope. A failed reset returns 500 and an unsupported reset
returns 501. The default and `fresh=0` do not request a reset.

## Input

Send POST requests with coordinates in screen units. Durations are milliseconds.
On iOS the host may include `appId` to select the target bundle.

| Path | Example body | Behavior |
| --- | --- | --- |
| `/input/tap` | `{"x":100,"y":200}` | Tap once |
| `/input/double-tap` | `{"x":100,"y":200}` | Tap twice |
| `/input/long-press` | `{"x":100,"y":200,"durationMs":1000}` | Hold, default 1000 ms |
| `/input/swipe` | `{"fromX":200,"fromY":400,"toX":200,"toY":100,"durationMs":300}` | Drag, default 300 ms |
| `/input/pinch` | `{"x":100,"y":200,"scale":2,"durationMs":500}` | Zoom in above 1, default 500 ms |
| `/input/gesture` | [Pointer paths](reference.md#gestures) | Play 1–10 paths over at most 60 seconds |
| `/input/text` | `{"text":"hello"}` | Type into the focused field |
| `/input/clear` | `{}` | Empty the focused field |
| `/input/key` | `{"key":"home"}` | Send a [supported key](cli.md#interact) |

A pointer starts at the first timestamp and lifts at the last. Times must be
nondecreasing. Android interpolates motion and allows staggered starts.
iOS rejects different start times with `unsupported` because XCTest can inject
an extra tap. A shared delay and independent lift times are allowed.

Android updates the focused field via accessibility. iOS batches ASCII but
sends non-ASCII characters individually to avoid dropped input on Japanese
keyboards. Clearing moves the cursor to the end before deleting. When a system
alert is present, the agent targets SpringBoard to avoid unintended app activation.

## Apps

| Request | Body or result |
| --- | --- |
| `POST /app/launch` | `{"appId":"com.example","arguments":["-demo"]}` restarts the app. Arguments are optional and iOS-specific. |
| `POST /app/activate` | `{"appId":"com.example"}` brings the app forward or starts it. |
| `POST /app/terminate` | `{"appId":"com.example"}` stops it. |
| `GET /app/state?appId=com.example` | `state` is `notRunning`, `background`, `foreground` or `unknown`. |
| `POST /app/open-url` | `{"url":"myapp://item/1","appId":"com.example"}`. Omit `appId` to let the OS choose. |

The iOS runner remembers the last app selected by launch, activate or an
explicitly targeted URL. If it is no longer foreground, `currentApp` can be
`com.apple.springboard`. Android reads all windows.

## iOS fallbacks

Set `TEST_RUNNER_REIN_DISABLE_PRIVATE_API=1` before starting a fresh agent to
exercise the public XCTest paths. Runtime checks also handle missing private symbols.

| Feature | With private support | Public fallback |
| --- | --- | --- |
| Gesture | Synthesized pointer paths | HTTP 501 |
| Pinch | Center on the requested point | Center on the element under that point |
| Back without a navigation button | Hold near the edge then swipe | Public edge drag |
| Hierarchy | Request selected attributes via the accessibility client | XCTest snapshot |

## Compatibility

Unknown fields may be ignored. Bump the agent version when adding endpoints,
fields or behavior. See [version management](architecture.md#versions-and-artifacts)
for the build files and host mismatch handling.
