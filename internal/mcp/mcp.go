// Package mcp serves rein tools over newline-delimited JSON-RPC on stdio.
package mcp

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/connect"
	"github.com/naru-jpn/rein/device"
)

const protocolVersion = "2024-11-05"

// Server handles MCP requests and reuses device connections.
type Server struct {
	opts          connect.Options
	defaultSerial string

	mu   sync.Mutex
	open map[string]*connect.Handle

	openFn func(ctx context.Context, serial string, opts connect.Options) (*connect.Handle, error)
	listFn func(ctx context.Context, opts connect.Options) ([]connect.Entry, error)
}

// New creates a server with an optional default device serial.
func New(opts connect.Options, defaultSerial string) *Server {
	return &Server{
		opts:          opts,
		defaultSerial: defaultSerial,
		open:          map[string]*connect.Handle{},
	}
}

// Serve reads requests from r and writes JSON-RPC responses.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	defer s.closeAll()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	enc := json.NewEncoder(w)
	for sc.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(rpcErrorResp(nil, -32700, "parse error: "+err.Error()))
			continue
		}
		resp := s.handle(ctx, req)
		if resp == nil {
			continue // notification
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return sc.Err()
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func rpcOK(id json.RawMessage, result any) *rpcResponse {
	return &rpcResponse{JSONRPC: "2.0", ID: id, Result: result}
}

func rpcErrorResp(id json.RawMessage, code int, msg string) *rpcResponse {
	return &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}}
}

func (s *Server) handle(ctx context.Context, req rpcRequest) *rpcResponse {
	// Notifications receive no response.
	if len(req.ID) == 0 || string(req.ID) == "null" {
		return nil
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		ver := protocolVersion
		if p.ProtocolVersion != "" {
			ver = p.ProtocolVersion
		}
		return rpcOK(req.ID, map[string]any{
			"protocolVersion": ver,
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "rein",
				"version": agent.Version,
			},
		})
	case "ping":
		return rpcOK(req.ID, map[string]any{})
	case "tools/list":
		return rpcOK(req.ID, map[string]any{"tools": toolDefinitions()})
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return rpcErrorResp(req.ID, -32602, "invalid params: "+err.Error())
		}
		res := s.callTool(ctx, p.Name, p.Arguments)
		return rpcOK(req.ID, res)
	default:
		return rpcErrorResp(req.ID, -32601, "method not found: "+req.Method)
	}
}

type toolResult struct {
	Content []contentBlock `json:"content"`
	IsError bool           `json:"isError,omitempty"`
}

type contentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

func textResult(text string) toolResult {
	return toolResult{Content: []contentBlock{{Type: "text", Text: text}}}
}

func jsonResult(v any) toolResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return errResult(err)
	}
	return textResult(string(b))
}

func errResult(err error) toolResult {
	return toolResult{
		Content: []contentBlock{{Type: "text", Text: err.Error()}},
		IsError: true,
	}
}

func (s *Server) listDevices(ctx context.Context) ([]connect.Entry, error) {
	if s.listFn != nil {
		return s.listFn(ctx, s.opts)
	}
	return connect.List(ctx, s.opts)
}

func (s *Server) deviceHandle(ctx context.Context, serial string) (*connect.Handle, error) {
	if serial == "" {
		serial = s.defaultSerial
	}
	s.mu.Lock()
	if h, ok := s.open[serial]; ok && serial != "" {
		s.mu.Unlock()
		return h, nil
	}
	s.mu.Unlock()

	var (
		h   *connect.Handle
		err error
	)
	if s.openFn != nil {
		h, err = s.openFn(ctx, serial, s.opts)
	} else {
		h, err = connect.Open(ctx, serial, s.opts)
	}
	if err != nil {
		return nil, err
	}
	key := serial
	if key == "" {
		key = h.Serial
	}
	s.mu.Lock()
	s.open[key] = h
	s.mu.Unlock()
	return h, nil
}

func (s *Server) closeAll() {
	s.mu.Lock()
	handles := make([]*connect.Handle, 0, len(s.open))
	for _, h := range s.open {
		handles = append(handles, h)
	}
	s.open = map[string]*connect.Handle{}
	s.mu.Unlock()
	for _, h := range handles {
		_ = h.Close()
	}
}

func (s *Server) callTool(ctx context.Context, name string, rawArgs json.RawMessage) toolResult {
	if len(rawArgs) == 0 {
		rawArgs = []byte("{}")
	}
	switch name {
	case "rein_devices":
		list, err := s.listDevices(ctx)
		if err != nil && len(list) == 0 {
			return errResult(err)
		}
		return jsonResult(list)

	case "rein_elements":
		var a struct {
			Serial string `json:"serial"`
			App    string `json:"app"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errResult(err)
		}
		h, err := s.deviceHandle(ctx, a.Serial)
		if err != nil {
			return errResult(err)
		}
		elems, err := h.WithApp(a.App).Elements(ctx)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(elems)

	case "rein_screenshot":
		var a struct {
			Serial   string  `json:"serial"`
			App      string  `json:"app"`
			Selector string  `json:"selector"`
			Scale    float64 `json:"scale"`
			Logical  *bool   `json:"logical"`
			Annotate bool    `json:"annotate"`
			Grid     bool    `json:"grid"`
			GridStep int     `json:"gridStep"`
			Format   string  `json:"format"`
			Quality  int     `json:"quality"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errResult(err)
		}
		h, err := s.deviceHandle(ctx, a.Serial)
		if err != nil {
			return errResult(err)
		}
		logical := true
		if a.Logical != nil {
			logical = *a.Logical
		}
		format := a.Format
		if format == "" {
			format = "jpeg"
		}
		opts := device.ScreenshotOptions{
			Scale:    a.Scale,
			Logical:  logical,
			Annotate: a.Annotate,
			Grid:     a.Grid || a.GridStep > 0,
			GridStep: a.GridStep,
			Format:   format,
			Quality:  a.Quality,
		}
		if a.Selector != "" {
			sel, err := device.ParseSelector(a.Selector)
			if err != nil {
				return errResult(err)
			}
			opts.Selector = &sel
		}
		img, err := h.WithApp(a.App).Screenshot(ctx, opts)
		if err != nil {
			return errResult(err)
		}
		mime := "image/png"
		if len(img) >= 2 && img[0] == 0xff && img[1] == 0xd8 {
			mime = "image/jpeg"
		}
		return toolResult{
			Content: []contentBlock{{
				Type:     "image",
				Data:     base64.StdEncoding.EncodeToString(img),
				MimeType: mime,
			}},
		}

	case "rein_tap":
		var a struct {
			Serial   string   `json:"serial"`
			Selector string   `json:"selector"`
			X        *float64 `json:"x"`
			Y        *float64 `json:"y"`
			After    string   `json:"after"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errResult(err)
		}
		h, err := s.deviceHandle(ctx, a.Serial)
		if err != nil {
			return errResult(err)
		}
		if a.X != nil && a.Y != nil {
			if err := h.Agent.Tap(ctx, agent.Point{X: *a.X, Y: *a.Y}); err != nil {
				return errResult(err)
			}
		} else {
			sel, err := device.ParseSelector(a.Selector)
			if err != nil {
				return errResult(err)
			}
			if err := h.Tap(ctx, sel); err != nil {
				return errResult(err)
			}
		}
		if a.After == "elements" || a.After == "tree" {
			snap, err := h.Settle(ctx, device.View(a.After), device.Stable{})
			if err != nil {
				return errResult(err)
			}
			return jsonResult(snap)
		}
		return textResult("ok")

	case "rein_type_into":
		var a struct {
			Serial   string `json:"serial"`
			Selector string `json:"selector"`
			Text     string `json:"text"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errResult(err)
		}
		sel, err := device.ParseSelector(a.Selector)
		if err != nil {
			return errResult(err)
		}
		h, err := s.deviceHandle(ctx, a.Serial)
		if err != nil {
			return errResult(err)
		}
		if err := h.TypeInto(ctx, sel, a.Text); err != nil {
			return errResult(err)
		}
		return textResult("ok")

	case "rein_swipe":
		var a struct {
			Serial     string  `json:"serial"`
			FromX      float64 `json:"fromX"`
			FromY      float64 `json:"fromY"`
			ToX        float64 `json:"toX"`
			ToY        float64 `json:"toY"`
			DurationMs int64   `json:"durationMs"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errResult(err)
		}
		h, err := s.deviceHandle(ctx, a.Serial)
		if err != nil {
			return errResult(err)
		}
		if err := h.Agent.Swipe(ctx, agent.Point{X: a.FromX, Y: a.FromY}, agent.Point{X: a.ToX, Y: a.ToY}, time.Duration(a.DurationMs)*time.Millisecond); err != nil {
			return errResult(err)
		}
		return textResult("ok")

	case "rein_scroll_to":
		var a struct {
			Serial    string `json:"serial"`
			Selector  string `json:"selector"`
			In        string `json:"in"`
			Direction string `json:"direction"`
			Max       int    `json:"max"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errResult(err)
		}
		sel, err := device.ParseSelector(a.Selector)
		if err != nil {
			return errResult(err)
		}
		opts, err := device.ParseScroll(device.Direction(a.Direction), a.Max, a.In)
		if err != nil {
			return errResult(err)
		}
		h, err := s.deviceHandle(ctx, a.Serial)
		if err != nil {
			return errResult(err)
		}
		n, err := h.ScrollTo(ctx, sel, opts)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(n)

	case "rein_key":
		var a struct {
			Serial string `json:"serial"`
			Key    string `json:"key"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errResult(err)
		}
		h, err := s.deviceHandle(ctx, a.Serial)
		if err != nil {
			return errResult(err)
		}
		if err := h.Agent.PressKey(ctx, agent.Key(a.Key)); err != nil {
			return errResult(err)
		}
		return textResult("ok")

	case "rein_wait":
		var a struct {
			Serial   string `json:"serial"`
			Selector string `json:"selector"`
			Gone     bool   `json:"gone"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errResult(err)
		}
		sel, err := device.ParseSelector(a.Selector)
		if err != nil {
			return errResult(err)
		}
		h, err := s.deviceHandle(ctx, a.Serial)
		if err != nil {
			return errResult(err)
		}
		if a.Gone {
			if err := h.WaitGone(ctx, sel); err != nil {
				return errResult(err)
			}
			return textResult("ok")
		}
		n, err := h.WaitFor(ctx, sel)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(n)

	case "rein_wait_visual_stable":
		var a struct {
			Serial   string `json:"serial"`
			Selector string `json:"selector"`
			QuietMs  int64  `json:"quietMs"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errResult(err)
		}
		h, err := s.deviceHandle(ctx, a.Serial)
		if err != nil {
			return errResult(err)
		}
		quiet := time.Duration(a.QuietMs) * time.Millisecond
		if a.Selector != "" {
			sel, err := device.ParseSelector(a.Selector)
			if err != nil {
				return errResult(err)
			}
			if err := h.WaitVisualStableSelector(ctx, sel, quiet); err != nil {
				return errResult(err)
			}
			return textResult("ok")
		}
		if err := h.WaitVisualStable(ctx, agent.Rect{}, quiet); err != nil {
			return errResult(err)
		}
		return textResult("ok")

	case "rein_app":
		var a struct {
			Serial string   `json:"serial"`
			Action string   `json:"action"`
			AppID  string   `json:"appId"`
			Args   []string `json:"arguments"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errResult(err)
		}
		if a.AppID == "" {
			return errResult(errors.New("appId is required"))
		}
		h, err := s.deviceHandle(ctx, a.Serial)
		if err != nil {
			return errResult(err)
		}
		switch a.Action {
		case "launch":
			err = h.Agent.Launch(ctx, a.AppID, a.Args...)
		case "activate":
			err = h.Agent.Activate(ctx, a.AppID)
		case "terminate":
			err = h.Agent.Terminate(ctx, a.AppID)
		case "reset":
			err = h.ResetApp(ctx, a.AppID)
		case "state":
			st, serr := h.Agent.AppState(ctx, a.AppID)
			if serr != nil {
				return errResult(serr)
			}
			return jsonResult(map[string]agent.AppState{"state": st})
		default:
			return errResult(fmt.Errorf("unknown action %q (use launch, activate, terminate, reset, or state)", a.Action))
		}
		if err != nil {
			return errResult(err)
		}
		return textResult("ok")

	case "rein_logs":
		var a struct {
			Serial string `json:"serial"`
			Lines  int    `json:"lines"`
			Crash  bool   `json:"crash"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errResult(err)
		}
		h, err := s.deviceHandle(ctx, a.Serial)
		if err != nil {
			return errResult(err)
		}
		logs, err := h.Logs(ctx, a.Lines, a.Crash)
		if err != nil {
			return errResult(err)
		}
		return textResult(logs)

	default:
		return errResult(fmt.Errorf("unknown tool %q", name))
	}
}

type toolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func schema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}
func numProp(desc string) map[string]any {
	return map[string]any{"type": "number", "description": desc}
}
func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func toolDefinitions() []toolDef {
	serial := strProp("Target device serial or UDID (optional if only one device is connected)")
	return []toolDef{
		{
			Name:        "rein_devices",
			Description: "List connected iOS and Android devices/simulators/emulators.",
			InputSchema: schema(map[string]any{}),
		},
		{
			Name:        "rein_elements",
			Description: "List visible interactive UI elements and texts with unique selectors.",
			InputSchema: schema(map[string]any{
				"serial": serial,
				"app":    strProp("iOS target app bundle ID (optional)"),
			}),
		},
		{
			Name:        "rein_screenshot",
			Description: "Capture a device screenshot (defaults to logical coordinates and JPEG). Supports element annotation boxes and coordinate grid.",
			InputSchema: schema(map[string]any{
				"serial":   serial,
				"app":      strProp("iOS target app bundle ID (optional)"),
				"selector": strProp("Crop to the frame of the matched element (optional)"),
				"scale":    numProp("Downscale factor in (0, 1] (optional)"),
				"logical":  boolProp("Match image pixels 1:1 with logical tap coordinates (default true)"),
				"annotate": boolProp("Overlay numbered bounding boxes from rein_elements"),
				"grid":     boolProp("Overlay logical coordinate grid lines and labels"),
				"gridStep": intProp("Grid interval in logical units (default 100)"),
				"format":   strProp("Image format: jpeg (default) or png"),
				"quality":  intProp("JPEG quality 1-100 (default 75)"),
			}),
		},
		{
			Name:        "rein_tap",
			Description: "Tap a UI element by selector or by logical (x, y) coordinates.",
			InputSchema: schema(map[string]any{
				"serial":   serial,
				"selector": strProp("Element selector (e.g. 'text=OK', 'role=input')"),
				"x":        numProp("Logical X coordinate (use with y instead of selector)"),
				"y":        numProp("Logical Y coordinate (use with x instead of selector)"),
				"after":    strProp("Wait for UI to settle after tap and return 'elements' or 'tree'"),
			}),
		},
		{
			Name:        "rein_type_into",
			Description: "Tap an input element matched by selector and type text into it.",
			InputSchema: schema(map[string]any{
				"serial":   serial,
				"selector": strProp("Input element selector"),
				"text":     strProp("Text to type"),
			}, "selector", "text"),
		},
		{
			Name:        "rein_swipe",
			Description: "Swipe between two logical coordinates.",
			InputSchema: schema(map[string]any{
				"serial":     serial,
				"fromX":      numProp("Start X"),
				"fromY":      numProp("Start Y"),
				"toX":        numProp("End X"),
				"toY":        numProp("End Y"),
				"durationMs": intProp("Swipe duration in ms (optional)"),
			}, "fromX", "fromY", "toX", "toY"),
		},
		{
			Name:        "rein_scroll_to",
			Description: "Scroll until an element matching selector becomes visible.",
			InputSchema: schema(map[string]any{
				"serial":    serial,
				"selector":  strProp("Target element selector"),
				"in":        strProp("Scroll container selector (optional)"),
				"direction": strProp("Scroll direction: down, up, left, or right"),
				"max":       intProp("Maximum scroll attempts"),
			}, "selector"),
		},
		{
			Name:        "rein_key",
			Description: "Press a system key (home, back, enter, delete, volumeUp, volumeDown, appSwitch).",
			InputSchema: schema(map[string]any{
				"serial": serial,
				"key":    strProp("Key name"),
			}, "key"),
		},
		{
			Name:        "rein_wait",
			Description: "Wait for an element to appear (or disappear when gone=true).",
			InputSchema: schema(map[string]any{
				"serial":   serial,
				"selector": strProp("Element selector"),
				"gone":     boolProp("Wait until the element disappears instead of appears"),
			}, "selector"),
		},
		{
			Name:        "rein_wait_visual_stable",
			Description: "Wait until rendered pixels stop changing (useful for animations, Canvas, and games).",
			InputSchema: schema(map[string]any{
				"serial":   serial,
				"selector": strProp("Optional element selector to monitor only its region"),
				"quietMs":  intProp("Required quiet duration in ms (default 500)"),
			}),
		},
		{
			Name:        "rein_app",
			Description: "Manage app lifecycle: launch, activate, terminate, reset (clear app data), or state.",
			InputSchema: schema(map[string]any{
				"serial":    serial,
				"action":    strProp("One of: launch, activate, terminate, reset, state"),
				"appId":     strProp("Package name (Android) or bundle ID (iOS)"),
				"arguments": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional launch arguments"},
			}, "action", "appId"),
		},
		{
			Name:        "rein_logs",
			Description: "Fetch recent device logs (Android logcat or iOS Simulator system log).",
			InputSchema: schema(map[string]any{
				"serial": serial,
				"lines":  intProp("Number of trailing lines to return (default 200)"),
				"crash":  boolProp("Filter to crash/exception logs only"),
			}),
		},
	}
}
