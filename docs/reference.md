# Selectors, waits, and gestures

The [CLI](cli.md), [HTTP API](http-api.md), [MCP tools](mcp.md) and Go library
share the same selector engine. Start with `rein elements` and copy a selector
from the last column.

## Selectors

Combine conditions with commas. All conditions must match one node.
Quote selectors in the shell, especially when they contain spaces or metacharacters.

| Selector | Matches |
| --- | --- |
| `text=Login` | Exact text |
| `label*=Sign` | Label containing Sign |
| `id~=^com\.example:id/item_\d+$` | ID matching a Go regular expression |
| `type=Button,enabled=true` | Enabled buttons, including `android.widget.Button` |
| `role=input` | A text input on either OS |
| `role=toggle,checked=false` | A toggle that is off |
| `text="a, b"` | Text containing a comma and space |
| `Login` | Exact text, label or ID, equivalent to `any=Login` |
| `type=Cell#2` | Third matching cell, using a zero-based index |
| `text=OK,visible=any` | Include hidden and offscreen matches |

String keys are `id`, `text`, `label`, `value`, `type`, `role` and `any`.
Use `=`, `*=` or `~=` for exact, substring or regex matching.
Boolean keys are `enabled`, `selected`, `focused`, `checked` and `visible`.
Only `visible` accepts `any`. Visibility defaults to true.
Prefer stable identifiers to position when recording a workflow. For example,
`id*=login_button` can match both a short identifier and an Android resource ID.

## Element summaries

`rein elements -json` returns an array. An entry might look like this.

```json
{
  "role": "tap",
  "type": "Button",
  "text": "Save",
  "frame": {"x": 20, "y": 600, "width": 353, "height": 48},
  "selector": "type=Button,text=\"Save\""
}
```

- `role` is `tap`, `input`, `toggle`, `scroll` or `text`. A scroll container can be used with `scroll-to -in`.
- `type`, `id` and `frame` come from the underlying [node](agent-protocol.md#hierarchy).
  The displayed caption uses text, label or value, then descendant labels.
- `disabled`, `selected`, `focused` and `checked` are emitted when true.
- A selector identifies the element in this hierarchy. rein tries ID, text and label,
  optionally with type, then a nested caption or a positional suffix.
- The summary folds labels into controls and suppresses redundant wrappers.
  A visible frame can still be obscured by a sheet. Use an annotated screenshot to check.

## Choosing a wait

| Operation | Completion condition |
| --- | --- |
| `find` | Inspect the current hierarchy immediately. |
| `wait` | A matching element appears. |
| `wait-gone` | No matching element remains. |
| `wait-stable` | The visible hierarchy stays unchanged for the quiet interval. |
| `wait-change` | At least 1% of pixels differ from the initial frame after noise filtering. |
| `wait-visual-stable` | Pixel changes remain below the threshold throughout the quiet interval. |

Use an explicit result selector for network requests. A loading screen may settle
before data arrives. Use pixel checks for video, games and canvas animation.
Watch the full screen, an element or a rectangle in screen units.

```sh
rein -timeout 30s wait 'id*=results'
rein -ignore 'id*=clock' -after elements tap 'text=Save'
rein wait-change 0 0 240 160
rein -quiet 1s wait-visual-stable 'type=WebView'
```

The default quiet interval is 500 ms. A standalone stability wait fails on
timeout. An after-action snapshot instead returns the last view with a CLI warning
or `stable: false` in the API. Ignored subtrees only affect hierarchy comparisons.

## Gestures

Use `rein info` to check screen bounds. Coordinates are Android pixels or iOS
points in the current orientation. Times are milliseconds from gesture start.
Save this two-finger swipe as `gesture.json` and run `rein gesture -f gesture.json`.

```json
{
  "pointers": [
    {"path": [{"x": 100, "y": 400, "t": 0}, {"x": 100, "y": 200, "t": 400}]},
    {"path": [{"x": 200, "y": 400, "t": 0}, {"x": 200, "y": 200, "t": 400}]}
  ]
}
```

The CLI accepts inline JSON and also accepts the bare pointer array.
Use 1–10 fingers with nonempty paths and nondecreasing times from 0 to 60000.
One point taps. Repeat coordinates at different times to hold. Add points for a
multi-segment drag. Each path ends when its finger lifts.

## Platform differences

| Operation | Android | iOS |
| --- | --- | --- |
| Multi-touch | Staggered contacts allowed | Requires private XCTest support and simultaneous starts. End times can differ. |
| Pinch | Centered on the requested point | Public fallback uses the center of the containing element. |
| Back | System key | Navigation button, then an edge swipe if absent |
| App switch | Supported | Unsupported |
| Volume | System keys | Physical devices only |
| Install | APK via ADB, granting runtime permissions | Simulator app via simctl or signed device app via devicectl |
| Rotation | Locks display rotation | Requests orientation through XCTest |
| Window selection | All windows | Last targeted app plus SpringBoard overlays. Override with `-app`. |
| Text entry | Direct accessibility text update | Keyboard input, sending non-ASCII characters individually |
| Logs and app reset | Supported | Simulator only |

Neither agent streams video or verifies audio output. See [private API fallbacks](agent-protocol.md#ios-fallbacks)
for the behavior when private XCTest support is disabled.
