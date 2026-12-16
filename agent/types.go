// Package agent implements the device agent protocol described in docs/agent-protocol.md.
//
// Callers supply a Dialer for ADB, usbmux or TCP.
package agent

import (
	"fmt"
	"math"
)

// Version must match both agents. On mismatch the host replaces the Android APK
// or restarts the iOS agent.
const Version = "0.10.0"

// DefaultPort is the agent's listening port.
const DefaultPort = 7100

// Platform identifiers returned by Status and Info.
const (
	PlatformAndroid = "android"
	PlatformIOS     = "ios"
)

// Status describes agent readiness and capabilities.
type Status struct {
	Ready        bool     `json:"ready"`
	Platform     string   `json:"platform"`
	AgentVersion string   `json:"agentVersion"`
	Features     []string `json:"features,omitempty"`
	// CurrentApp is the iOS bundle ID, or com.apple.springboard when
	// the target is in the background. Android leaves this empty.
	CurrentApp string `json:"currentApp,omitempty"`
	// SimulatorUDID distinguishes simulators sharing the host's network ports.
	SimulatorUDID string `json:"simulatorUDID,omitempty"`
}

// Agent capabilities advertised by Status. Individual nodes may omit metadata.
const (
	FeatureGesture      = "gesture"
	FeatureDrawingOrder = "drawingOrder"
	FeatureWindowLayer  = "windowLayer"
	FeatureFreshTree    = "freshTree"
)

// Has reports whether the agent supports feature.
func (s Status) Has(feature string) bool {
	for _, f := range s.Features {
		if f == feature {
			return true
		}
	}
	return false
}

// Screen dimensions use iOS points or Android pixels.
// Scale is the number of image pixels per coordinate unit.
type Screen struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Scale  float64 `json:"scale"`
}

// Info describes the OS, device model and display.
type Info struct {
	Platform  string `json:"platform"`
	OSVersion string `json:"osVersion"`
	Model     string `json:"model"`
	Name      string `json:"name,omitempty"`
	Screen    Screen `json:"screen"`
}

// Rect is a rectangle in screen coordinates.
type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Center returns the midpoint of the rectangle.
func (r Rect) Center() Point { return Point{X: r.X + r.Width/2, Y: r.Y + r.Height/2} }

// Contains reports whether p lies inside the rectangle.
func (r Rect) Contains(p Point) bool {
	return p.X >= r.X && p.X < r.X+r.Width && p.Y >= r.Y && p.Y < r.Y+r.Height
}

// Empty reports whether the rectangle has no area.
func (r Rect) Empty() bool { return r.Width <= 0 || r.Height <= 0 }

// Intersect returns the shared area of r and o, or an empty rectangle.
func (r Rect) Intersect(o Rect) Rect {
	x0 := math.Max(r.X, o.X)
	y0 := math.Max(r.Y, o.Y)
	x1 := math.Min(r.X+r.Width, o.X+o.Width)
	y1 := math.Min(r.Y+r.Height, o.Y+o.Height)
	if x1 <= x0 || y1 <= y0 {
		return Rect{}
	}
	return Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

// Point is a location on the screen.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

func (p Point) String() string { return fmt.Sprintf("(%g, %g)", p.X, p.Y) }

// Role describes an element's function across platforms.
type Role string

const (
	RoleTap    Role = "tap" // Buttons, links, tappable cells and images.
	RoleInput  Role = "input"
	RoleToggle Role = "toggle"
	RoleScroll Role = "scroll"
	RoleText   Role = "text"
)

// WindowInfo describes one window root. Compare layers only within the
// same display and observation. A focused window need not receive a tap.
type WindowInfo struct {
	ID        *int  `json:"id,omitempty"`
	Layer     *int  `json:"layer,omitempty"`
	Type      *int  `json:"type,omitempty"`
	DisplayID *int  `json:"displayId,omitempty"`
	Active    *bool `json:"active,omitempty"`
	Focused   *bool `json:"focused,omitempty"`
}

// Node represents an element in the UI hierarchy. See docs/agent-protocol.md.
type Node struct {
	// DrawingOrder is local to siblings under the original parent.
	DrawingOrder *int              `json:"drawingOrder,omitempty"`
	Window       *WindowInfo       `json:"window,omitempty"`
	Type         string            `json:"type"`
	Role         Role              `json:"role,omitempty"`
	ID           string            `json:"id,omitempty"`
	Text         string            `json:"text,omitempty"`
	Label        string            `json:"label,omitempty"`
	Value        string            `json:"value,omitempty"`
	Frame        Rect              `json:"frame"`
	Enabled      bool              `json:"enabled"`
	Visible      bool              `json:"visible"`
	Selected     bool              `json:"selected,omitempty"`
	Focused      bool              `json:"focused,omitempty"`
	Checked      bool              `json:"checked,omitempty"`
	Attrs        map[string]string `json:"attrs,omitempty"`
	Children     []*Node           `json:"children,omitempty"`
}

// Walk visits n and its descendants depth first until fn returns false.
func (n *Node) Walk(fn func(*Node) bool) bool {
	if n == nil {
		return true
	}
	if !fn(n) {
		return false
	}
	for _, c := range n.Children {
		if !c.Walk(fn) {
			return false
		}
	}
	return true
}

// TimedPoint specifies a position T milliseconds after the gesture starts.
type TimedPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	T int64   `json:"t"`
}

// Pointer describes one finger from touch-down to lift-off.
// The agent validates pointer counts and timing.
type Pointer struct {
	Path []TimedPoint `json:"path"`
}

// Key identifies a system key.
type Key string

const (
	KeyHome       Key = "home"
	KeyBack       Key = "back"
	KeyEnter      Key = "enter"
	KeyVolumeUp   Key = "volumeUp"
	KeyVolumeDown Key = "volumeDown"
	KeyAppSwitch  Key = "appSwitch"
	KeyDelete     Key = "delete"
)

// AppState describes the lifecycle state returned by /app/state.
type AppState string

const (
	AppNotRunning AppState = "notRunning"
	AppBackground AppState = "background"
	AppForeground AppState = "foreground"
	AppUnknown    AppState = "unknown"
)

// Orientation describes how the device is rotated. Landscape left means
// a 90-degree counterclockwise turn from portrait.
type Orientation string

const (
	Portrait           Orientation = "portrait"
	LandscapeLeft      Orientation = "landscapeLeft"
	LandscapeRight     Orientation = "landscapeRight"
	PortraitUpsideDown Orientation = "portraitUpsideDown"
)

// Error is an error response from the device agent.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("agent: %s: %s (HTTP %d)", e.Code, e.Message, e.Status)
}

// Protocol error codes.
const (
	CodeBadRequest  = "bad_request"
	CodeNotFound    = "not_found"
	CodeUnsupported = "unsupported"
	CodeInternal    = "internal"
)

// ConnError indicates a connection or read failure.
// A protocol error returned by the agent has type *Error instead.
type ConnError struct {
	Method string
	Path   string
	Err    error
}

func (e *ConnError) Error() string {
	return fmt.Sprintf("agent: %s %s: %v", e.Method, e.Path, e.Err)
}

func (e *ConnError) Unwrap() error { return e.Err }
