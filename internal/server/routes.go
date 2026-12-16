package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/connect"
	"github.com/naru-jpn/rein/device"
)

func registerDeviceRoutes(dev routeRegister) {
	dev("GET /devices/{serial}/status", func(r *http.Request, h *connect.Handle) (any, error) {
		return h.Agent.Status(r.Context())
	})
	dev("GET /devices/{serial}/info", func(r *http.Request, h *connect.Handle) (any, error) {
		return h.Agent.Info(r.Context())
	})
	dev("GET /devices/{serial}/orientation", func(r *http.Request, h *connect.Handle) (any, error) {
		o, err := h.Agent.Orientation(r.Context())
		return map[string]agent.Orientation{"orientation": o}, err
	})
	dev("POST /devices/{serial}/orientation", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			Orientation agent.Orientation `json:"orientation"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		return ok, h.Agent.SetOrientation(r.Context(), b.Orientation)
	})
	dev("GET /devices/{serial}/logs", func(r *http.Request, h *connect.Handle) (any, error) {
		q := r.URL.Query()
		lines := 200
		if s := q.Get("lines"); s != "" {
			v, err := strconv.Atoi(s)
			if err != nil || v <= 0 {
				return nil, badRequest("lines must be a positive integer")
			}
			lines = v
		}
		crashOnly := false
		if s := q.Get("crash"); s != "" {
			v, err := strconv.ParseBool(s)
			if err != nil {
				return nil, badRequest("crash: %v", err)
			}
			crashOnly = v
		}
		logs, err := h.Logs(r.Context(), lines, crashOnly)
		if err != nil {
			return nil, err
		}
		return map[string]string{"logs": logs}, nil
	})
}

// freshValue is created only after the agent confirms a cache reset.
type freshValue struct{ value any }

func treeRead(view string) func(*http.Request, *connect.Handle) (any, error) {
	return func(r *http.Request, h *connect.Handle) (any, error) {
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			return nil, badRequest("invalid query")
		}
		if v, ok := q["fresh"]; ok && (len(v) != 1 || (v[0] != "0" && v[0] != "1")) {
			return nil, badRequest("fresh must be 0 or 1")
		}
		if v, ok := q["include"]; ok && (view != "observe" || len(v) != 1 || v[0] != "hierarchy") {
			return nil, badRequest("only observe supports include=hierarchy")
		}
		fresh := q.Get("fresh") == "1"
		d := h.WithApp(q.Get("app"))
		var value any
		switch view {
		case "observe":
			opts, parseErr := parseScreenshotQuery(q)
			if parseErr != nil {
				return nil, badRequest("%v", parseErr)
			}
			value, err = d.ObserveWithOptions(r.Context(), device.ObserveOptions{
				Screenshot: opts, IncludeHierarchy: q.Has("include"), Fresh: fresh,
			})
		case "tree":
			value, err = d.Agent.TreeWithOptions(r.Context(), agent.TreeOptions{Fresh: fresh})
		case "elements":
			value, err = d.ElementsWithOptions(r.Context(), device.ElementOptions{Fresh: fresh})
		default:
			return nil, badRequest("invalid tree view")
		}
		if fresh && err == nil {
			return freshValue{value}, nil
		}
		return value, err
	}
}

func registerScreenRoutes(dev routeRegister) {
	dev("GET /devices/{serial}/screenshot", func(r *http.Request, h *connect.Handle) (any, error) {
		opts, err := parseScreenshotQuery(r.URL.Query())
		if err != nil {
			return nil, badRequest("%v", err)
		}
		return h.WithApp(r.URL.Query().Get("app")).Screenshot(r.Context(), opts)
	})
	dev("GET /devices/{serial}/observe", treeRead("observe"))
	dev("GET /devices/{serial}/tree", treeRead("tree"))
	dev("GET /devices/{serial}/elements", treeRead("elements"))
	dev("POST /devices/{serial}/wait-stable", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			QuietMs int64    `json:"quietMs"`
			Ignore  []string `json:"ignore"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		opts, err := stableOptions(b.QuietMs, b.Ignore)
		if err != nil {
			return nil, err
		}
		return h.WaitStable(r.Context(), opts)
	})
	dev("POST /devices/{serial}/find", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			Selector string `json:"selector"`
			All      bool   `json:"all"`
		}
		sel, err := decodeSelector(r, &b, &b.Selector)
		if err != nil {
			return nil, err
		}
		if b.All {
			return h.FindAll(r.Context(), sel)
		}
		return h.Find(r.Context(), sel)
	})
	dev("POST /devices/{serial}/wait", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			Selector string `json:"selector"`
		}
		sel, err := decodeSelector(r, &b, &b.Selector)
		if err != nil {
			return nil, err
		}
		return h.WaitFor(r.Context(), sel)
	})
	dev("POST /devices/{serial}/wait-gone", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			Selector string `json:"selector"`
		}
		sel, err := decodeSelector(r, &b, &b.Selector)
		if err != nil {
			return nil, err
		}
		return ok, h.WaitGone(r.Context(), sel)
	})
	dev("POST /devices/{serial}/wait-change", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			Selector string `json:"selector"`
			agent.Rect
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		if b.Selector != "" {
			sel, err := device.ParseSelector(b.Selector)
			if err != nil {
				return nil, badRequest("%v", err)
			}
			return ok, h.WaitChangeSelector(r.Context(), sel)
		}
		return ok, h.WaitChange(r.Context(), b.Rect)
	})
	dev("POST /devices/{serial}/wait-visual-stable", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			Selector string `json:"selector"`
			agent.Rect
			QuietMs int64 `json:"quietMs"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		if b.QuietMs < 0 {
			return nil, badRequest("quietMs must be non-negative")
		}
		quiet := ms(b.QuietMs)
		if b.Selector != "" {
			sel, err := device.ParseSelector(b.Selector)
			if err != nil {
				return nil, badRequest("%v", err)
			}
			return ok, h.WaitVisualStableSelector(r.Context(), sel, quiet)
		}
		return ok, h.WaitVisualStable(r.Context(), b.Rect, quiet)
	})
}

func registerInputRoutes(dev routeRegister) {
	dev("POST /devices/{serial}/tap", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			Selector string   `json:"selector"`
			X        *float64 `json:"x"`
			Y        *float64 `json:"y"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		if b.X != nil && b.Y != nil {
			return ok, h.Agent.Tap(r.Context(), agent.Point{X: *b.X, Y: *b.Y})
		}
		sel, err := device.ParseSelector(b.Selector)
		if err != nil {
			return nil, badRequest("%v", err)
		}
		return ok, h.Tap(r.Context(), sel)
	})
	dev("POST /devices/{serial}/double-tap", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			X float64 `json:"x"`
			Y float64 `json:"y"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		return ok, h.Agent.DoubleTap(r.Context(), agent.Point{X: b.X, Y: b.Y})
	})
	dev("POST /devices/{serial}/swipe", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			FromX      float64 `json:"fromX"`
			FromY      float64 `json:"fromY"`
			ToX        float64 `json:"toX"`
			ToY        float64 `json:"toY"`
			DurationMs int64   `json:"durationMs"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		return ok, h.Agent.Swipe(r.Context(), agent.Point{X: b.FromX, Y: b.FromY}, agent.Point{X: b.ToX, Y: b.ToY},
			ms(b.DurationMs))
	})
	dev("POST /devices/{serial}/long-press", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			X          float64 `json:"x"`
			Y          float64 `json:"y"`
			DurationMs int64   `json:"durationMs"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		return ok, h.Agent.LongPress(r.Context(), agent.Point{X: b.X, Y: b.Y}, ms(b.DurationMs))
	})
	dev("POST /devices/{serial}/gesture", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			Pointers []agent.Pointer `json:"pointers"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		return ok, h.Agent.Gesture(r.Context(), b.Pointers)
	})
	dev("POST /devices/{serial}/pinch", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			X          float64 `json:"x"`
			Y          float64 `json:"y"`
			Scale      float64 `json:"scale"`
			DurationMs int64   `json:"durationMs"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		return ok, h.Agent.Pinch(r.Context(), agent.Point{X: b.X, Y: b.Y}, b.Scale, ms(b.DurationMs))
	})
	dev("POST /devices/{serial}/scroll-to", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			Selector  string           `json:"selector"`
			Direction device.Direction `json:"direction"`
			Max       int              `json:"max"`
			In        string           `json:"in"`
		}
		sel, err := decodeSelector(r, &b, &b.Selector)
		if err != nil {
			return nil, err
		}
		opts, err := device.ParseScroll(b.Direction, b.Max, b.In)
		if err != nil {
			return nil, badRequest("%v", err)
		}
		return h.ScrollTo(r.Context(), sel, opts)
	})
	dev("POST /devices/{serial}/type", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			Text string `json:"text"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		return ok, h.Agent.TypeText(r.Context(), b.Text)
	})
	dev("POST /devices/{serial}/type-into", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			Selector string `json:"selector"`
			Text     string `json:"text"`
		}
		sel, err := decodeSelector(r, &b, &b.Selector)
		if err != nil {
			return nil, err
		}
		return ok, h.TypeInto(r.Context(), sel, b.Text)
	})
	dev("POST /devices/{serial}/clear", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			Selector string `json:"selector"`
		}
		sel, err := decodeSelector(r, &b, &b.Selector)
		if err != nil {
			return nil, err
		}
		return ok, h.Clear(r.Context(), sel)
	})
	dev("POST /devices/{serial}/key", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			Key agent.Key `json:"key"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		return ok, h.Agent.PressKey(r.Context(), b.Key)
	})
}

func registerAppRoutes(dev routeRegister) {
	dev("POST /devices/{serial}/apps/{appId}/{action}", func(r *http.Request, h *connect.Handle) (any, error) {
		id := r.PathValue("appId")
		switch r.PathValue("action") {
		case "launch":
			var b struct {
				Arguments []string `json:"arguments"`
			}
			if err := decode(r, &b); err != nil {
				return nil, err
			}
			return ok, h.Agent.Launch(r.Context(), id, b.Arguments...)
		case "activate":
			return ok, h.Agent.Activate(r.Context(), id)
		case "terminate":
			return ok, h.Agent.Terminate(r.Context(), id)
		case "reset":
			return ok, h.ResetApp(r.Context(), id)
		}
		return nil, apiError{http.StatusNotFound, agent.CodeNotFound, errors.New("unknown action")}
	})
	dev("GET /devices/{serial}/apps/{appId}/state", func(r *http.Request, h *connect.Handle) (any, error) {
		st, err := h.Agent.AppState(r.Context(), r.PathValue("appId"))
		return map[string]agent.AppState{"state": st}, err
	})
	dev("POST /devices/{serial}/open-url", func(r *http.Request, h *connect.Handle) (any, error) {
		var b struct {
			URL   string `json:"url"`
			AppID string `json:"appId"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		return ok, h.Agent.OpenURL(r.Context(), b.URL, b.AppID)
	})
	dev("POST /devices/{serial}/shell", func(r *http.Request, h *connect.Handle) (any, error) {
		if h.Android == nil {
			return nil, apiError{http.StatusNotImplemented, agent.CodeUnsupported, errors.New("shell is available only on Android")}
		}
		var b struct {
			Command string `json:"command"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		return h.Android.Shell(r.Context(), b.Command)
	})
}

func parseScreenshotQuery(q url.Values) (device.ScreenshotOptions, error) {
	var opts device.ScreenshotOptions
	if s := q.Get("selector"); s != "" {
		sel, err := device.ParseSelector(s)
		if err != nil {
			return opts, err
		}
		opts.Selector = &sel
	}
	hasRegion := q.Has("x") || q.Has("y") || q.Has("w") || q.Has("h")
	if hasRegion {
		var err error
		if opts.Region.X, err = parseOptionalFloat(q, "x"); err != nil {
			return opts, err
		}
		if opts.Region.Y, err = parseOptionalFloat(q, "y"); err != nil {
			return opts, err
		}
		if opts.Region.Width, err = parseOptionalFloat(q, "w"); err != nil {
			return opts, err
		}
		if opts.Region.Height, err = parseOptionalFloat(q, "h"); err != nil {
			return opts, err
		}
		if opts.Region.Width <= 0 || opts.Region.Height <= 0 {
			return opts, errors.New("w and h must be positive when specifying a region")
		}
	}
	if s := q.Get("scale"); s != "" {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return opts, fmt.Errorf("scale: %w", err)
		}
		opts.Scale = v
	}
	if s := q.Get("logical"); s != "" {
		v, err := strconv.ParseBool(s)
		if err != nil {
			return opts, fmt.Errorf("logical: %w", err)
		}
		opts.Logical = v
	}
	if s := q.Get("annotate"); s != "" {
		v, err := strconv.ParseBool(s)
		if err != nil {
			return opts, fmt.Errorf("annotate: %w", err)
		}
		opts.Annotate = v
	}
	if s := q.Get("grid"); s != "" {
		switch s {
		case "1", "true", "TRUE", "True":
			opts.Grid = true
		case "0", "false", "FALSE", "False":
			opts.Grid = false
		default:
			step, err := strconv.Atoi(s)
			if err != nil || step <= 0 {
				return opts, fmt.Errorf("grid must be a boolean or positive integer, got %q", s)
			}
			opts.Grid = true
			opts.GridStep = step
		}
	}
	if s := q.Get("format"); s != "" {
		opts.Format = s
	}
	if s := q.Get("quality"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil {
			return opts, fmt.Errorf("quality: %w", err)
		}
		opts.Quality = v
	}
	return opts, nil
}

func parseOptionalFloat(q url.Values, key string) (float64, error) {
	s := q.Get(key)
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return v, nil
}
