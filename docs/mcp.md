# MCP integration

rein serves Model Context Protocol tools over stdio. Your client launches
`rein mcp` and sends newline-delimited JSON-RPC messages. It does not need
a running HTTP server.

## Connect a client

First run `rein doctor` and `rein devices` from the [setup guide](setup.md).
For clients using `mcpServers`, substitute the absolute path from `command -v rein`.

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

To pin a device and adjust the timeout, change the arguments to
`["-d","emulator-5554","-timeout","20s","mcp"]`.
The default serial comes from `-d` or `REIN_DEVICE`. Device tools also accept
an explicit `serial` string. Without a default, automatic selection requires
exactly one device. The server reuses connections by serial.

Review client permissions before granting access. Use a test device, since
screenshots, visible text and logs can contain private information.
The client determines which content is sent to its model.

## First session

> List devices. If exactly one is connected, inspect its visible controls.
> Report their labels and selectors. Do not change the screen.

Start with `rein_elements` for compact text. When several controls have similar
labels, request `rein_screenshot` with `annotate: true` to see the layout.
For an approved interaction, reuse a selector from the current hierarchy.

```json
{"selector":"text=Settings","after":"elements"}
```

Pass that object to `rein_tap`. The returned view lets the client choose its next
action without a separate inspection request. Refresh selectors after navigation.

## Tools

The MCP `tools/list` response contains the input schemas. All coordinates use
[screen units](reference.md#gestures). Times are in milliseconds.

| Tool | Required arguments | Optional arguments and result |
| --- | --- | --- |
| `rein_devices` | None | List devices, emulators and simulators. |
| `rein_elements` | None | Set `app` for an iOS bundle ID. Returns controls, text and selectors. |
| `rein_screenshot` | None | Returns an image. See capture options below. |
| `rein_logs` | None | `lines` defaults to 200. Set `crash` to filter Android or iOS Simulator logs. |
| `rein_tap` | `selector` or both `x` and `y` | A selector waits for a match. Set `after` to `elements` or `tree` for a settled view. |
| `rein_type_into` | `selector`, `text` | Focus an input and enter the string. |
| `rein_swipe` | `fromX`, `fromY`, `toX`, `toY` | Optional `durationMs`. |
| `rein_scroll_to` | `selector` | Optional `in` container selector, `direction` (down, up, left, right) and `max` swipe count. Returns the match. |
| `rein_key` | `key` | Send `home`, `back`, `enter`, `delete`, `volumeUp`, `volumeDown` or `appSwitch` where supported. |
| `rein_wait` | `selector` | Return the matching node or set `gone: true` to wait for disappearance. |
| `rein_wait_visual_stable` | None | Optional `selector` and `quietMs` (default 500). Wait for rendering to settle. |
| `rein_app` | `action`, `appId` | Use `launch`, `activate`, `terminate`, `state` or `reset`. Launch accepts an iOS `arguments` string array. **Reset erases app data.** |

### Capture options

| Field | Type | Meaning |
| --- | --- | --- |
| `app` | string | Target iOS bundle ID |
| `selector` | string | Crop to the matching element |
| `logical` | boolean | Match one image pixel to one screen unit by default |
| `scale` | number | Downsample the image |
| `format` | string | `jpeg` by default, or `png` |
| `quality` | integer | JPEG quality from 1 to 100, default 75 |
| `annotate` | boolean | Draw numbered element boxes |
| `grid` | boolean | Overlay a coordinate grid |
| `gridStep` | integer | Grid spacing, default 100 |

For a cropped or scaled image, account for the crop origin and scale before
using coordinates. Prefer a selector when one is available.
See [platform differences](reference.md#platform-differences) for device limits.
