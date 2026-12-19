# HTTP API reference

Use the host API to drive devices from scripts. It implements selectors and waits
on top of the lower-level [device agent protocol](agent-protocol.md).

```sh
rein serve -addr 127.0.0.1:7200
```

In a second terminal, list the devices and choose a serial or UDID.

```sh
curl -sS http://127.0.0.1:7200/devices
curl -sS 'http://127.0.0.1:7200/devices/emulator-5554/observe?annotate=1&format=jpeg'
```

## Requests and responses

- Loopback is the default. Non-loopback listeners require `-allow-remote`.
  Set `REIN_SERVE_TOKEN` or `-token` to require `Authorization: Bearer <token>`
  on every request. Keep the service local unless you have protected access to it.
- Requests with a browser Origin are rejected. Local listeners also check Host.
  The server writes request logs and connection progress to stderr.
- The server connects on demand. Operations on a device run serially. Independent
  devices can proceed concurrently. A broken connection is discarded.
- On iOS, the server can reconnect once for an interrupted GET on `/info`,
  `/status` or `/observe` under the selected device. After a USB mode change,
  Xcode may briefly lose the destination. rein retries that specific launch
  failure once for the same device. It never replays a tap or other action.
- Use `rein -timeout 20s serve` to change the wait limit. Durations in JSON are
  milliseconds. Request bodies are limited to 16 MiB.
- Successful JSON responses have a `value` field. Actions without a result return
  `{"value":{}}`. Screenshots and proxied responses use their own content types.

## Device routes

`GET /devices` returns entries with `serial`, `platform`, `kind`, `state` and `model`.
Prefix **every path below** with `/devices/{serial}`. Send JSON for POST bodies.

| Method and path | Parameters or body | Result |
| --- | --- | --- |
| `GET /status` | — | Agent readiness, version and features |
| `GET /info` | — | OS, model and screen dimensions |
| `GET /orientation` | — | `{"orientation":"portrait"}` |
| `POST /orientation` | `{"orientation":"landscapeLeft"}` | Rotate if supported |
| `GET /logs` | `lines=200&crash=1` | `logs` string on Android or iOS Simulator |
| `GET /screenshot` | Capture query below | Binary PNG or JPEG |
| `GET /observe` | Capture query, optional `include=hierarchy` and `fresh=1` | `elements`, base64 `screenshot`, `mediaType` and optional `currentApp` |
| `GET /tree` | Optional `app` on iOS or `fresh=1` on supported Android devices | Full hierarchy |
| `GET /elements` | Optional `app` on iOS or `fresh=1` on supported Android devices | [Element summaries](reference.md#element-summaries) |
| `POST /find` | `{"selector":"text=OK","all":false}` | Immediate match or an array with `all:true` |
| `POST /wait` | `{"selector":"text=OK"}` | First match before the deadline |
| `POST /wait-gone` | `{"selector":"text=Loading"}` | Wait for disappearance |
| `POST /wait-stable` | `{"quietMs":500,"ignore":["id*=timer"]}` | Settled hierarchy |
| `POST /wait-change` | `{"selector":"id=video"}` or rectangle | Wait for pixel changes |
| `POST /wait-visual-stable` | Same region plus optional `quietMs` | Wait for rendering to settle |
| `POST /tap` | `{"selector":"text=OK"}` or `{"x":100,"y":200}` | Tap by selector or point |
| `POST /double-tap` | `{"x":100,"y":200}` | Tap twice |
| `POST /long-press` | `{"x":100,"y":200,"durationMs":1000}` | Hold |
| `POST /swipe` | `{"fromX":100,"fromY":400,"toX":100,"toY":100,"durationMs":300}` | Drag |
| `POST /scroll-to` | `{"selector":"text=Help","direction":"down","max":10,"in":"role=scroll"}` | Matching node. Only selector is required. |
| `POST /pinch` | `{"x":100,"y":200,"scale":2,"durationMs":500}` | Zoom |
| `POST /gesture` | [Pointer paths](reference.md#gestures) | Play a gesture |
| `POST /type` | `{"text":"hello"}` | Type in the focused field |
| `POST /type-into` | `{"selector":"role=input","text":"hello"}` | Focus and type |
| `POST /clear` | `{"selector":"role=input"}` | Clear the field |
| `POST /key` | `{"key":"home"}` | Send a key |
| `POST /install` | `{"path":"/absolute/path/to/app.apk"}` | Install a host file on the device without starting its agent |
| `POST /apps/{appId}/launch` | Optional `{"arguments":[]}` | Start or restart |
| `POST /apps/{appId}/activate` | — | Bring to foreground |
| `POST /apps/{appId}/terminate` | — | Stop |
| `POST /apps/{appId}/reset` | — | **Erase app data** on Android or iOS Simulator |
| `GET /apps/{appId}/state` | — | `{"state":"foreground"}` |
| `POST /open-url` | `{"url":"myapp://item/1","appId":"com.example"}` | Open a URL. App ID is optional. |
| `POST /shell` | `{"command":"pm list packages"}` | Android only. Returns `stdout`, `stderr` and `exitCode`. |
| `ANY /proxy/{port}/{path...}` | Original HTTP request or WebSocket upgrade | Forward to device loopback outside the operation lock |

For visual waits use `{}` for the full screen or a rectangle such as
`{"x":0,"y":0,"width":400,"height":300}`.

### Capture query

Use `selector` or `x,y,w,h` to crop. Choose `scale=0.5` for downsampling or
`logical=1` to match screen units. Use `annotate=1` to draw element numbers,
`grid=1` for a default grid, or `grid=50` for a custom interval.
PNG is the default. Use `format=jpeg&quality=75` for JPEG. On iOS, `app`
overrides the target. An observation uses the same hierarchy for its summary
and optional annotations. The image itself is captured separately.

### Inspect a control in context

Use `include=hierarchy` on `GET /observe` to trace a numbered element to
its source control. The default response stays compact.

```sh
curl -fsS 'http://127.0.0.1:7200/devices/emulator-5554/observe?include=hierarchy&annotate=1'
```

For example, `value.elements[0].nodePath` equal to `[0,2]` points to
`value.hierarchy.children[0].children[2]`. An empty path denotes the
root. A missing path means there is no mapping. Check offsets against
this response only. Do not store paths or window IDs as selectors.

The hierarchy retains visible nodes and their ancestors, including
containers omitted from the summary. When a control borrows a child's
caption, its path still leads to the control. Use the original parent
for direct-child checks. A nearby retained summary entry may be a more
distant ancestor. The hierarchy may contain sensitive text absent from
the summary. Keep it out of logs.

Each observation uses one tree for paths, summary, crop and annotations.
A popup can still appear before the screenshot or the next input. See
[Android stacking](agent-protocol.md#android-stacking-and-cache-reset)
for optional `drawingOrder` and `window` fields.

### Request a cache reset

Android may return an already removed control from its accessibility
cache. On devices advertising `freshTree` in `GET /status`, add `fresh=1`
to `GET /tree`, `GET /elements` or `GET /observe`. For example,
`GET /observe?include=hierarchy&fresh=1` requests both options.
A successful reset adds `"fresh":true` beside `value`. The shape of
`value` is unchanged by the reset.

Require the acknowledgement when correctness depends on it. Older hosts
may ignore unknown options. Unsupported devices (including iOS and Android
below API 34) return 501. A failed or unconfirmed reset returns 500.
Invalid or repeated read options return 400. A reset affects this read
only. It cannot guarantee that a later input still has the same target.
No input is sent by these reads. Ordinary reads and action responses
keep their existing behavior.

In Go, use `agent.TreeOptions{Fresh: true}` with `TreeWithOptions`,
`device.ElementOptions{Fresh: true}` with `ElementsWithOptions`, or
`device.ObserveOptions` with `ObserveWithOptions`. Given a connected
handle named `phone` and a context named `ctx`, the following reads the
first control's source when available.

```go
obs, err := phone.ObserveWithOptions(ctx, device.ObserveOptions{
    IncludeHierarchy: true,
    Screenshot: device.ScreenshotOptions{Annotate: true},
})
if err != nil {
    return err
}
if node := obs.Source(0); node != nil {
    fmt.Println(node.Type)
}
```

## Get the screen after an action

Append `?after=elements` or `?after=tree` to a connected POST operation.
For example, send `{"selector":"text=Settings"}` to
`POST /devices/emulator-5554/tap?after=elements&quietMs=500`.
A response might look like this.

```json
{
  "value": {},
  "after": {
    "stable": true,
    "changed": true,
    "currentApp": "com.android.settings",
    "elements": [
      {"role":"text","type":"TextView","text":"Apps","frame":{"x":20,"y":80,"width":100,"height":48},"selector":"text=Apps"}
    ]
  }
}
```

Repeat `ignore` in the query to skip changing subtrees. When available,
`changed` compares pre- and post-action fingerprints, and `currentApp` identifies
the foreground app. If the wait deadline passes before stability, the last
view is returned with `stable: false`. Failed actions skip the snapshot.

## Python example

With the server running locally and the Python `requests` package installed,
inspect Android Settings and save an annotated screenshot.

```python
from pathlib import Path

import requests

base = "http://127.0.0.1:7200/devices/emulator-5554"
response = requests.post(
    f"{base}/apps/com.android.settings/launch",
    params={"after": "elements"},
    json={},
    timeout=60,
)
response.raise_for_status()
for element in response.json()["after"].get("elements", []):
    print(element["selector"])

image = requests.get(f"{base}/screenshot", params={"annotate": 1}, timeout=30)
image.raise_for_status()
Path("settings.png").write_bytes(image.content)
```

## Errors

Inspect `error.code` and `error.message`, for example
`{"error":{"code":"not_found","message":"element not found"}}`.

| HTTP | Code | Cause |
| --- | --- | --- |
| 400 | `bad_request` | Invalid selector, parameters, JSON or body size |
| 401 | `unauthorized` | Missing or incorrect bearer token |
| 403 | `forbidden` | Rejected Origin or Host |
| 404 | `not_found` | Missing device, app or element, including a failed appearance wait |
| 408 | `timeout` | Disappearance, change or stability deadline exceeded |
| 500 | `internal` | Agent startup, transport or execution failure |
| 501 | `unsupported` | Operation unavailable on this target |
| 502 | `proxy_error` | Device proxy connection or forwarding failure |
