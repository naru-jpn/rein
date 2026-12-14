// Package device provides cross-platform selectors, waits and screen operations
// on top of a device agent client.
package device

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync/atomic"
	"time"

	"github.com/naru-jpn/rein/agent"
)

// ErrNotFound indicates that no matching element was found before the deadline.
var ErrNotFound = errors.New("element not found")

// ErrStillPresent indicates that an element remained visible at the deadline.
var ErrStillPresent = errors.New("element still present")

// Device represents a connected device and is safe for concurrent use.
type Device struct {
	Serial string
	Agent  *agent.Client

	// Timeout limits element waits.
	Timeout time.Duration
	// PollInterval controls how often to fetch a fresh hierarchy.
	PollInterval time.Duration

	closeFn     func() error
	cachedScale *atomic.Uint64 // Shared by app-specific views.
}

// New creates a device. Close calls closeFn to release the underlying connection.
func New(serial string, c *agent.Client, closeFn func() error) *Device {
	return &Device{
		Serial: serial, Agent: c,
		Timeout: 15 * time.Second, PollInterval: 300 * time.Millisecond,
		closeFn:     closeFn,
		cachedScale: new(atomic.Uint64),
	}
}

// Cache the scale to avoid repeated calls to /info.
func (d *Device) screenScale() float64 {
	if d.cachedScale == nil {
		return 0
	}
	return math.Float64frombits(d.cachedScale.Load())
}

func (d *Device) setScreenScale(scale float64) {
	if d.cachedScale != nil && scale > 0 {
		d.cachedScale.Store(math.Float64bits(scale))
	}
}

// WithApp returns a view of the same device targeting a different iOS app.
func (d *Device) WithApp(appID string) *Device {
	if appID == "" || appID == d.Agent.AppID() {
		return d
	}
	cp := *d
	cp.Agent = d.Agent.WithApp(appID)
	return &cp
}

// Close releases the resources acquired to connect to the device.
func (d *Device) Close() error {
	if d.closeFn == nil {
		return nil
	}
	return d.closeFn()
}

// Tree returns the complete hierarchy, including hidden nodes.
func (d *Device) Tree(ctx context.Context) (*agent.Node, error) {
	return d.tree(ctx, false)
}

func (d *Device) tree(ctx context.Context, visibleOnly bool) (*agent.Node, error) {
	return d.Agent.TreeWithOptions(ctx, agent.TreeOptions{VisibleOnly: visibleOnly})
}

// Find looks for sel in the current hierarchy without waiting.
func (d *Device) Find(ctx context.Context, sel Selector) (*agent.Node, error) {
	root, err := d.tree(ctx, !sel.NeedsHidden())
	if err != nil {
		return nil, err
	}
	if n := sel.Find(root); n != nil {
		return n, nil
	}
	return nil, fmt.Errorf("%w: %s", ErrNotFound, sel)
}

// FindAll returns every match in the current hierarchy without waiting.
func (d *Device) FindAll(ctx context.Context, sel Selector) ([]*agent.Node, error) {
	root, err := d.tree(ctx, !sel.NeedsHidden())
	if err != nil {
		return nil, err
	}
	return sel.FindAll(root), nil
}

// WaitFor waits for a matching element to appear.
func (d *Device) WaitFor(ctx context.Context, sel Selector) (*agent.Node, error) {
	var found *agent.Node
	err := d.poll(ctx, !sel.NeedsHidden(), func(root *agent.Node) bool {
		found = sel.Find(root)
		return found != nil
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %s (%w)", ErrNotFound, sel, err)
	}
	return found, nil
}

// WaitGone waits until no matching element remains.
func (d *Device) WaitGone(ctx context.Context, sel Selector) error {
	err := d.poll(ctx, !sel.NeedsHidden(), func(root *agent.Node) bool { return sel.Find(root) == nil })
	if err != nil {
		return fmt.Errorf("%w: %s (%w)", ErrStillPresent, sel, err)
	}
	return nil
}

// Poll until the earlier of the caller's deadline and Timeout.
func (d *Device) poll(ctx context.Context, visibleOnly bool, cond func(*agent.Node) bool) error {
	ctx, cancel := context.WithTimeout(ctx, d.Timeout)
	defer cancel()
	var lastErr error
	for {
		root, err := d.tree(ctx, visibleOnly)
		if err == nil && cond(root) {
			return nil
		}
		if err != nil && ctx.Err() == nil {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			if lastErr != nil {
				return lastErr
			}
			return ctx.Err()
		case <-time.After(d.PollInterval):
		}
	}
}

// Tap waits for a match and taps its center.
func (d *Device) Tap(ctx context.Context, sel Selector) error {
	n, err := d.WaitFor(ctx, sel)
	if err != nil {
		return err
	}
	return d.Agent.Tap(ctx, n.Frame.Center())
}

// TypeInto focuses a matching element and enters text.
func (d *Device) TypeInto(ctx context.Context, sel Selector, text string) error {
	if text == "" {
		return d.Tap(ctx, sel)
	}
	return d.withFocus(ctx, sel, func(ctx context.Context) error { return d.Agent.TypeText(ctx, text) })
}

// Clear focuses a matching input and clears its contents.
func (d *Device) Clear(ctx context.Context, sel Selector) error {
	return d.withFocus(ctx, sel, d.Agent.ClearText)
}

// Focus can lag behind a tap while the keyboard opens.
// Retry the agent's missing-input response briefly.
func (d *Device) withFocus(ctx context.Context, sel Selector, fn func(context.Context) error) error {
	if err := d.Tap(ctx, sel); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, d.Timeout)
	defer cancel()
	for {
		err := fn(ctx)
		if !agent.IsCode(err, agent.CodeBadRequest) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("no input field got focus after tapping %s: %w", sel, err)
		case <-time.After(d.PollInterval):
		}
	}
}

// Direction describes content navigation, opposite to finger travel.
type Direction string

const (
	Down  Direction = "down"
	Up    Direction = "up"
	Left  Direction = "left"
	Right Direction = "right"
)

// Scroll configures ScrollTo.
type Scroll struct {
	// Direction defaults to Down.
	Direction Direction
	// Max limits the number of swipes. Zero selects the default.
	Max int
	// In restricts swipes to a matching container, such as a nested list.
	In *Selector
}

// ParseScroll validates direction, swipe count and container selector.
func ParseScroll(dir Direction, max int, in string) (Scroll, error) {
	switch dir {
	case "", Down, Up, Left, Right:
	default:
		return Scroll{}, fmt.Errorf("unknown scroll direction %q (down, up, left, or right)", dir)
	}
	if max < 0 {
		return Scroll{}, fmt.Errorf("scroll max must not be negative: %d", max)
	}
	opts := Scroll{Direction: dir, Max: max}
	if in != "" {
		container, err := ParseSelector(in)
		if err != nil {
			return Scroll{}, fmt.Errorf("in: %w", err)
		}
		opts.In = &container
	}
	return opts, nil
}

// ScrollTo scrolls until the center of a match falls inside the target area.
// This keeps a subsequent center tap within the scroll container.
func (d *Device) ScrollTo(ctx context.Context, sel Selector, opts Scroll) (*agent.Node, error) {
	dir, max := opts.Direction, opts.Max
	if dir == "" {
		dir = Down
	}
	if max == 0 {
		max = 10
	}
	var area agent.Rect
	if opts.In != nil {
		n, err := d.WaitFor(ctx, *opts.In)
		if err != nil {
			return nil, err
		}
		area = n.Frame
	} else {
		info, err := d.Agent.Info(ctx)
		if err != nil {
			return nil, err
		}
		area = agent.Rect{Width: info.Screen.Width, Height: info.Screen.Height}
	}
	from, to := swipeIn(area, dir)
	visibleOnly := !sel.NeedsHidden()
	for i := 0; ; i++ {
		root, err := d.tree(ctx, visibleOnly)
		if err != nil {
			return nil, err
		}
		for _, n := range sel.FindAll(root) {
			if area.Contains(n.Frame.Center()) {
				return n, nil
			}
		}
		if i >= max {
			return nil, fmt.Errorf("%w after %d scrolls: %s", ErrNotFound, max, sel)
		}
		if err := d.Agent.Swipe(ctx, from, to, 0); err != nil {
			return nil, err
		}
	}
}

// Keep the entire swipe within the selected area.
func swipeIn(area agent.Rect, dir Direction) (from, to agent.Point) {
	c := area.Center()
	switch dir {
	case Up:
		return agent.Point{X: c.X, Y: area.Y + area.Height*0.25}, agent.Point{X: c.X, Y: area.Y + area.Height*0.75}
	case Right:
		return agent.Point{X: area.X + area.Width*0.75, Y: c.Y}, agent.Point{X: area.X + area.Width*0.25, Y: c.Y}
	case Left:
		return agent.Point{X: area.X + area.Width*0.25, Y: c.Y}, agent.Point{X: area.X + area.Width*0.75, Y: c.Y}
	}
	return agent.Point{X: c.X, Y: area.Y + area.Height*0.75}, agent.Point{X: c.X, Y: area.Y + area.Height*0.25}
}
