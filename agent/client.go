package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Dialer opens a connection to the device agent.
type Dialer func(ctx context.Context) (net.Conn, error)

// TCPDialer connects to addr over TCP, for example through a forwarded port.
func TCPDialer(addr string) Dialer {
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	}
}

// Client calls the agent HTTP API and is safe for concurrent use.
type Client struct {
	http  *http.Client
	appID string
}

// AppID returns the iOS bundle ID override. Empty selects the current app.
func (c *Client) AppID() string { return c.appID }

// WithApp returns a client targeting appID and sharing the same transport.
// It leaves the original client unchanged for concurrent requests.
func (c *Client) WithApp(appID string) *Client {
	if appID == c.appID {
		return c
	}
	cp := *c
	cp.appID = appID
	return &cp
}

// NewClient opens connections with dial.
func NewClient(dial Dialer) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dial(ctx)
		},
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       25 * time.Second,
		ResponseHeaderTimeout: 2 * time.Minute,
	}
	return &Client{http: &http.Client{Transport: tr}}
}

// CloseIdleConnections drops idle connections after an agent restart.
func (c *Client) CloseIdleConnections() {
	c.http.CloseIdleConnections()
}

// The dialer determines the destination regardless of this hostname.
const baseURL = "http://agent"

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return &ConnError{Method: method, Path: path, Err: err}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return &ConnError{Method: method, Path: path, Err: fmt.Errorf("reading response: %w", err)}
	}
	if resp.StatusCode != http.StatusOK {
		return decodeError(resp.StatusCode, data)
	}
	switch v := out.(type) {
	case nil:
		return nil
	case *[]byte:
		*v = data
		return nil
	default:
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("agent: %s %s: decoding response: %w", method, path, err)
		}
		return nil
	}
}

func decodeError(status int, data []byte) error {
	var env struct {
		Error *Error `json:"error"`
	}
	if json.Unmarshal(data, &env) == nil && env.Error != nil {
		env.Error.Status = status
		return env.Error
	}
	return &Error{Status: status, Code: CodeInternal, Message: strings.TrimSpace(string(data))}
}

// IsCode reports whether err wraps an agent error with the given code.
func IsCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

// IsConnError reports transport failures excluding caller cancellation and deadlines.
func IsConnError(err error) bool {
	var ce *ConnError
	return errors.As(err, &ce) && !errors.Is(ce.Err, context.Canceled) && !errors.Is(ce.Err, context.DeadlineExceeded)
}

// Status queries the agent's readiness and capabilities.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var s Status
	err := c.do(ctx, http.MethodGet, "/status", nil, &s)
	return s, err
}

// Running probes the agent. A busy agent may take a full gesture to respond.
func (c *Client) Running(ctx context.Context) (Status, bool) {
	ctx, cancel := context.WithTimeout(ctx, 70*time.Second)
	defer cancel()
	st, err := c.Status(ctx)
	return st, err == nil && st.Ready
}

// WaitReady polls /status at interval until the agent is ready.
func (c *Client) WaitReady(ctx context.Context, interval time.Duration) (Status, error) {
	for {
		st, err := c.Status(ctx)
		if err == nil && st.Ready {
			return st, nil
		}
		select {
		case <-ctx.Done():
			if err == nil {
				err = errors.New("agent is not ready")
			}
			return Status{}, fmt.Errorf("%w (last error: %v)", ctx.Err(), err)
		case <-time.After(interval):
		}
	}
}

// Info returns device and screen information.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var i Info
	err := c.do(ctx, http.MethodGet, "/info", nil, &i)
	return i, err
}

// ScreenshotOptions defaults to a full-screen PNG.
type ScreenshotOptions struct {
	// Region crops in protocol coordinates when nonempty.
	Region Rect
	// Scale downsamples by a factor in (0, 1]. Zero keeps the original size.
	Scale float64
	// Format accepts png (default) or jpeg.
	Format string
	// Quality ranges from 1 to 100 for JPEG. Zero selects 75.
	Quality int
}

// Screenshot captures the whole screen as PNG.
func (c *Client) Screenshot(ctx context.Context) ([]byte, error) {
	return c.ScreenshotWithOptions(ctx, ScreenshotOptions{})
}

// ScreenshotWithOptions captures an image with optional cropping and scaling.
func (c *Client) ScreenshotWithOptions(ctx context.Context, opts ScreenshotOptions) ([]byte, error) {
	q := url.Values{}
	if !opts.Region.Empty() {
		q.Set("x", strconv.FormatFloat(opts.Region.X, 'f', -1, 64))
		q.Set("y", strconv.FormatFloat(opts.Region.Y, 'f', -1, 64))
		q.Set("w", strconv.FormatFloat(opts.Region.Width, 'f', -1, 64))
		q.Set("h", strconv.FormatFloat(opts.Region.Height, 'f', -1, 64))
	}
	if opts.Scale > 0 && opts.Scale < 1 {
		q.Set("scale", strconv.FormatFloat(opts.Scale, 'f', 4, 64))
	}
	if opts.Format != "" && opts.Format != "png" {
		q.Set("format", opts.Format)
	}
	if opts.Quality > 0 {
		q.Set("quality", strconv.Itoa(opts.Quality))
	}
	path := "/screenshot"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var b []byte
	err := c.do(ctx, http.MethodGet, path, nil, &b)
	return b, err
}

// TreeOptions controls which nodes the agent returns.
type TreeOptions struct {
	// Fresh requires a confirmed cache reset immediately before traversal.
	Fresh bool
	// App overrides the iOS target for this request.
	App string
	// VisibleOnly keeps visible nodes and their ancestors.
	VisibleOnly bool
	// NoOverlays skips iOS SpringBoard snapshots, including system dialogs.
	NoOverlays bool
}

// Tree returns the UI hierarchy. Empty app selects the current target.
func (c *Client) Tree(ctx context.Context, app string) (*Node, error) {
	return c.TreeWithOptions(ctx, TreeOptions{App: app})
}

// TreeWithOptions requests a filtered UI hierarchy.
func (c *Client) TreeWithOptions(ctx context.Context, opts TreeOptions) (*Node, error) {
	q := url.Values{}
	app := opts.App
	if app == "" {
		app = c.appID
	}
	if app != "" {
		q.Set("app", app)
	}
	if opts.VisibleOnly {
		q.Set("visible", "1")
	}
	if opts.NoOverlays {
		q.Set("overlays", "0")
	}
	if opts.Fresh {
		st, err := c.Status(ctx)
		if err != nil {
			return nil, err
		}
		if !st.Has(FeatureFreshTree) {
			return nil, &Error{Status: http.StatusNotImplemented, Code: CodeUnsupported, Message: "fresh trees unavailable on this agent"}
		}
		q.Set("fresh", "1")
	}
	path := "/tree"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var result struct {
		Node
		Fresh bool `json:"fresh"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &result); err != nil {
		return nil, err
	}
	if opts.Fresh && !result.Fresh {
		return nil, &Error{Status: http.StatusInternalServerError, Code: CodeInternal, Message: "agent did not confirm cache reset"}
	}
	return &result.Node, nil
}

func (c *Client) withInputOpts(body map[string]any, d time.Duration) map[string]any {
	if body == nil {
		body = map[string]any{}
	}
	if d > 0 {
		body["durationMs"] = d.Milliseconds()
	}
	if c.appID != "" {
		body["appId"] = c.appID
	}
	return body
}

// Tap taps p.
func (c *Client) Tap(ctx context.Context, p Point) error {
	return c.do(ctx, http.MethodPost, "/input/tap", c.withInputOpts(map[string]any{"x": p.X, "y": p.Y}, 0), nil)
}

// DoubleTap taps p twice.
func (c *Client) DoubleTap(ctx context.Context, p Point) error {
	return c.do(ctx, http.MethodPost, "/input/double-tap", c.withInputOpts(map[string]any{"x": p.X, "y": p.Y}, 0), nil)
}

// LongPress holds p for d. Zero selects one second.
func (c *Client) LongPress(ctx context.Context, p Point, d time.Duration) error {
	return c.do(ctx, http.MethodPost, "/input/long-press", c.withInputOpts(map[string]any{"x": p.X, "y": p.Y}, d), nil)
}

// Swipe drags one finger over d (default 300 ms).
func (c *Client) Swipe(ctx context.Context, from, to Point, d time.Duration) error {
	return c.do(ctx, http.MethodPost, "/input/swipe",
		c.withInputOpts(map[string]any{"fromX": from.X, "fromY": from.Y, "toX": to.X, "toY": to.Y}, d), nil)
}

// Pinch zooms around center over d (default 500 ms). Scale above one zooms in.
func (c *Client) Pinch(ctx context.Context, center Point, scale float64, d time.Duration) error {
	return c.do(ctx, http.MethodPost, "/input/pinch",
		c.withInputOpts(map[string]any{"x": center.X, "y": center.Y, "scale": scale}, d), nil)
}

// Gesture plays simultaneous pointer paths. Check for CodeUnsupported on iOS
// when the private event synthesis API is unavailable.
func (c *Client) Gesture(ctx context.Context, pointers []Pointer) error {
	return c.do(ctx, http.MethodPost, "/input/gesture", map[string]any{"pointers": pointers}, nil)
}

// TypeText enters text in the focused field.
func (c *Client) TypeText(ctx context.Context, text string) error {
	return c.do(ctx, http.MethodPost, "/input/text", c.withInputOpts(map[string]any{"text": text}, 0), nil)
}

// ClearText clears the focused field.
func (c *Client) ClearText(ctx context.Context) error {
	var body any
	if c.appID != "" {
		body = map[string]any{"appId": c.appID}
	}
	return c.do(ctx, http.MethodPost, "/input/clear", body, nil)
}

// PressKey sends a system key.
func (c *Client) PressKey(ctx context.Context, k Key) error {
	return c.do(ctx, http.MethodPost, "/input/key", c.withInputOpts(map[string]any{"key": string(k)}, 0), nil)
}

// Launch starts or restarts the app.
func (c *Client) Launch(ctx context.Context, appID string, args ...string) error {
	body := map[string]any{"appId": appID}
	if len(args) > 0 {
		body["arguments"] = args
	}
	return c.do(ctx, http.MethodPost, "/app/launch", body, nil)
}

// Activate brings the app to the foreground, starting it if necessary.
func (c *Client) Activate(ctx context.Context, appID string) error {
	return c.do(ctx, http.MethodPost, "/app/activate", map[string]string{"appId": appID}, nil)
}

// Terminate stops the app.
func (c *Client) Terminate(ctx context.Context, appID string) error {
	return c.do(ctx, http.MethodPost, "/app/terminate", map[string]string{"appId": appID}, nil)
}

// OpenURL opens link in appID or lets the OS choose when appID is empty.
func (c *Client) OpenURL(ctx context.Context, link, appID string) error {
	body := map[string]string{"url": link}
	if appID != "" {
		body["appId"] = appID
	}
	return c.do(ctx, http.MethodPost, "/app/open-url", body, nil)
}

// AppState reports the running state of an app.
func (c *Client) AppState(ctx context.Context, appID string) (AppState, error) {
	var r struct {
		State AppState `json:"state"`
	}
	err := c.do(ctx, http.MethodGet, "/app/state?appId="+url.QueryEscape(appID), nil, &r)
	return r.State, err
}

// Orientation returns the screen orientation.
func (c *Client) Orientation(ctx context.Context) (Orientation, error) {
	var r struct {
		Orientation Orientation `json:"orientation"`
	}
	err := c.do(ctx, http.MethodGet, "/orientation", nil, &r)
	return r.Orientation, err
}

// SetOrientation requests a rotation. The foreground app may prevent it.
func (c *Client) SetOrientation(ctx context.Context, o Orientation) error {
	return c.do(ctx, http.MethodPost, "/orientation", map[string]string{"orientation": string(o)}, nil)
}
