package device

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"time"

	"github.com/naru-jpn/rein/agent"
)

// DefaultGridStep is the grid spacing in protocol units.
const DefaultGridStep = 100

// ScreenshotOptions configures capture, scaling and overlays.
type ScreenshotOptions struct {
	// Region crops in screen coordinates.
	Region agent.Rect
	// Selector crops to an element instead of a rectangle.
	Selector *Selector
	// Scale controls downsampling.
	Scale float64
	// Logical matches image pixels to the coordinates used for taps.
	Logical bool
	// Annotate draws numbered boxes matching Elements.
	Annotate bool
	// Grid overlays labeled coordinate lines.
	Grid bool
	// GridStep sets the spacing in screen units.
	GridStep int
	// Format selects png (default) or jpeg.
	Format string
	// Quality sets JPEG quality from 1 to 100. Zero selects 75.
	Quality int
}

// ObserveOptions configures a paired hierarchy and screenshot read.
type ObserveOptions struct {
	Screenshot       ScreenshotOptions
	IncludeHierarchy bool
	Fresh            bool
}

// Observation pairs a screen summary with an image.
type Observation struct {
	Hierarchy  *agent.Node `json:"hierarchy,omitempty"`
	Elements   []Element   `json:"elements"`
	Screenshot []byte      `json:"screenshot"`
	MediaType  string      `json:"mediaType"`
	CurrentApp string      `json:"currentApp,omitempty"`
}

// Observe uses one hierarchy for both the summary and image annotations.
func (d *Device) Observe(ctx context.Context, opts ScreenshotOptions) (*Observation, error) {
	return d.ObserveWithOptions(ctx, ObserveOptions{Screenshot: opts})
}

// ObserveWithOptions derives summary, paths, crop and annotations from one
// tree. The app may change before the subsequent screenshot.
func (d *Device) ObserveWithOptions(ctx context.Context, options ObserveOptions) (*Observation, error) {
	opts := options.Screenshot
	visible := opts.Selector == nil || !opts.Selector.NeedsHidden()
	root, err := d.Agent.TreeWithOptions(ctx, agent.TreeOptions{VisibleOnly: visible, Fresh: options.Fresh})
	if err != nil {
		return nil, err
	}
	if opts.Selector != nil {
		if !opts.Region.Empty() {
			return nil, errors.New("region and selector cannot be used together")
		}
		n := opts.Selector.Find(root)
		if n == nil {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, opts.Selector)
		}
		if n.Frame.Empty() {
			return nil, fmt.Errorf("matched element %q has empty frame", opts.Selector)
		}
		opts.Region, opts.Selector = n.Frame, nil
	}
	if !visible {
		// A crop selector can require hidden nodes. Preserve the usual
		// visible-only observation even when the source read was broader.
		retainVisible(root)
	}
	screen, err := d.screenFor(ctx, root)
	if err != nil {
		return nil, err
	}
	elems := summarize(root, screen, options.IncludeHierarchy)
	if elems == nil {
		elems = []Element{}
	}
	raw, mediaType, err := d.captureScreenshot(ctx, opts, elems, &screen)
	if err != nil {
		return nil, err
	}
	obs := &Observation{
		Elements:   elems,
		Screenshot: raw,
		MediaType:  mediaType,
		CurrentApp: d.detectCurrentApp(ctx, root),
	}
	if options.IncludeHierarchy {
		obs.Hierarchy = root
	}
	return obs, nil
}

// retainVisible trims an exclusively owned tree to visible nodes and ancestors.
func retainVisible(n *agent.Node) bool {
	kept := n.Children[:0]
	for _, child := range n.Children {
		if retainVisible(child) {
			kept = append(kept, child)
		}
	}
	clear(n.Children[len(kept):])
	n.Children = kept
	return n.Visible || len(kept) > 0
}

// Source returns the original control for a summary index in this observation.
// Missing hierarchy data and invalid offsets return nil.
func (o *Observation) Source(index int) *agent.Node {
	if index < 0 || index >= len(o.Elements) || o.Elements[index].NodePath == nil {
		return nil
	}
	n := o.Hierarchy
	for _, offset := range *o.Elements[index].NodePath {
		if n == nil || offset < 0 || offset >= len(n.Children) {
			return nil
		}
		n = n.Children[offset]
	}
	return n
}

// Screenshot captures an image. Zero options return the agent's original PNG.
func (d *Device) Screenshot(ctx context.Context, opts ScreenshotOptions) ([]byte, error) {
	raw, _, err := d.captureScreenshot(ctx, opts, nil, nil)
	return raw, err
}

func (d *Device) captureScreenshot(ctx context.Context, opts ScreenshotOptions, precomputedElems []Element, precomputedScreen *agent.Screen) ([]byte, string, error) {
	format := strings.ToLower(strings.TrimSpace(opts.Format))
	switch format {
	case "", "png":
		format = "png"
	case "jpeg", "jpg":
		format = "jpeg"
	default:
		return nil, "", fmt.Errorf("unknown format %q (use png or jpeg)", opts.Format)
	}
	mediaType := "image/png"
	if format == "jpeg" {
		mediaType = "image/jpeg"
	}
	if opts.Quality < 0 || opts.Quality > 100 {
		return nil, "", fmt.Errorf("quality must be between 1 and 100, got %d", opts.Quality)
	}
	if opts.Scale < 0 || opts.Scale > 1 {
		return nil, "", fmt.Errorf("scale must be between 0 and 1, got %v", opts.Scale)
	}
	if opts.Region.Width < 0 || opts.Region.Height < 0 {
		return nil, "", fmt.Errorf("region width and height must be non-negative")
	}
	if !opts.Region.Empty() && opts.Selector != nil {
		return nil, "", errors.New("region and selector cannot be used together")
	}
	if opts.GridStep < 0 {
		return nil, "", fmt.Errorf("grid step must be non-negative, got %d", opts.GridStep)
	}
	if opts.Region.Empty() && opts.Selector == nil && opts.Scale == 0 && !opts.Logical && !opts.Annotate && !opts.Grid && format == "png" && opts.Quality == 0 {
		raw, err := d.Agent.Screenshot(ctx)
		return raw, mediaType, err
	}

	region := opts.Region
	if opts.Selector != nil {
		n, err := d.Find(ctx, *opts.Selector)
		if err != nil {
			return nil, "", err
		}
		if n.Frame.Empty() {
			return nil, "", fmt.Errorf("matched element %q has empty frame", opts.Selector)
		}
		region = n.Frame
	}

	var (
		screenRect  agent.Rect
		screenScale = 1.0
	)
	if opts.Logical || opts.Annotate || opts.Grid || !region.Empty() {
		if precomputedScreen != nil && precomputedScreen.Width > 0 && precomputedScreen.Height > 0 {
			screenRect = agent.Rect{Width: precomputedScreen.Width, Height: precomputedScreen.Height}
			if precomputedScreen.Scale > 0 {
				screenScale = precomputedScreen.Scale
				d.setScreenScale(screenScale)
			} else if cached := d.screenScale(); cached > 0 {
				screenScale = cached
			} else if opts.Logical {
				info, err := d.Agent.Info(ctx)
				if err != nil {
					return nil, "", err
				}
				if info.Screen.Scale > 0 {
					screenScale = info.Screen.Scale
					d.setScreenScale(screenScale)
				}
			}
		} else {
			info, err := d.Agent.Info(ctx)
			if err != nil {
				return nil, "", err
			}
			screenRect = agent.Rect{Width: info.Screen.Width, Height: info.Screen.Height}
			if info.Screen.Scale > 0 {
				screenScale = info.Screen.Scale
				d.setScreenScale(screenScale)
			}
		}
		if !region.Empty() && !screenRect.Empty() {
			clipped := region.Intersect(screenRect)
			if clipped.Empty() {
				return nil, "", fmt.Errorf("region %+v is outside the screen", region)
			}
			region = clipped
		}
	}

	agentScale := opts.Scale
	if opts.Logical {
		if agentScale > 0 && agentScale < 1 {
			agentScale /= screenScale
		} else {
			agentScale = 1.0 / screenScale
		}
	}
	if agentScale >= 1 {
		agentScale = 0
	}

	imgBytes, err := d.Agent.ScreenshotWithOptions(ctx, agent.ScreenshotOptions{
		Region:  region,
		Scale:   agentScale,
		Format:  format,
		Quality: opts.Quality,
	})
	if err != nil {
		return nil, "", err
	}
	if !opts.Annotate && !opts.Grid {
		return imgBytes, mediaType, nil
	}

	img, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return nil, "", fmt.Errorf("decoding screenshot: %w", err)
	}
	var elems []Element
	if opts.Annotate {
		if precomputedElems != nil {
			elems = precomputedElems
		} else {
			elems, err = d.Elements(ctx)
			if err != nil {
				return nil, "", err
			}
		}
	}
	viewRect := region
	if viewRect.Empty() {
		viewRect = screenRect
	}
	annotated := annotateImage(img, viewRect, elems, opts.Grid, opts.GridStep)
	var out bytes.Buffer
	if format == "jpeg" {
		q := opts.Quality
		if q <= 0 {
			q = 75
		}
		if err := jpeg.Encode(&out, annotated, &jpeg.Options{Quality: q}); err != nil {
			return nil, "", fmt.Errorf("encoding annotated jpeg: %w", err)
		}
		return out.Bytes(), mediaType, nil
	}
	if err := png.Encode(&out, annotated); err != nil {
		return nil, "", fmt.Errorf("encoding annotated screenshot: %w", err)
	}
	return out.Bytes(), mediaType, nil
}

// ErrNoChange indicates that the screen did not change before the deadline.
var ErrNoChange = errors.New("screen did not change")

// WaitChangeSelector waits for a visual change within a matching element.
func (d *Device) WaitChangeSelector(ctx context.Context, sel Selector) error {
	n, err := d.WaitFor(ctx, sel)
	if err != nil {
		return err
	}
	return d.WaitChange(ctx, n.Frame)
}

// WaitChange compares successive captures against the initial image.
// Use it for content such as video that changes without updating the hierarchy.
func (d *Device) WaitChange(ctx context.Context, area agent.Rect) error {
	opts, err := d.areaCaptureOptions(ctx, area)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, d.Timeout)
	defer cancel()
	first, err := d.capture(ctx, opts)
	if err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w within %v", ErrNoChange, d.Timeout)
		case <-time.After(d.PollInterval):
		}
		cur, err := d.capture(ctx, opts)
		if err != nil {
			if ctx.Err() != nil {
				continue
			}
			return err
		}
		if changed(first, cur) {
			return nil
		}
	}
}

// WaitVisualStableSelector waits for a matching element to stop changing visually.
func (d *Device) WaitVisualStableSelector(ctx context.Context, sel Selector, quiet time.Duration) error {
	n, err := d.WaitFor(ctx, sel)
	if err != nil {
		return err
	}
	return d.WaitVisualStable(ctx, n.Frame, quiet)
}

// WaitVisualStable waits for less than one percent of pixels to change
// throughout quiet. A nonpositive interval selects DefaultQuiet.
func (d *Device) WaitVisualStable(ctx context.Context, area agent.Rect, quiet time.Duration) error {
	if quiet <= 0 {
		quiet = DefaultQuiet
	}
	opts, err := d.areaCaptureOptions(ctx, area)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, d.Timeout)
	defer cancel()
	base, err := d.capture(ctx, opts)
	if err != nil {
		return err
	}
	since := time.Now()
	for {
		wait := min(d.PollInterval, max(quiet-time.Since(since), 0))
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w within %v", ErrNotStable, d.Timeout)
		case <-time.After(wait):
		}
		cur, err := d.capture(ctx, opts)
		if err != nil {
			if ctx.Err() != nil {
				continue
			}
			return err
		}
		if changed(base, cur) {
			base = cur
			since = time.Now()
			continue
		}
		if time.Since(since) >= quiet {
			return nil
		}
	}
}

// Capture the requested area at logical resolution to reduce comparison cost.
func (d *Device) areaCaptureOptions(ctx context.Context, area agent.Rect) (agent.ScreenshotOptions, error) {
	info, err := d.Agent.Info(ctx)
	if err != nil {
		return agent.ScreenshotOptions{}, err
	}
	screenRect := agent.Rect{Width: info.Screen.Width, Height: info.Screen.Height}
	if !area.Empty() && !screenRect.Empty() {
		clipped := area.Intersect(screenRect)
		if clipped.Empty() {
			return agent.ScreenshotOptions{}, fmt.Errorf("area %+v is outside the screen", area)
		}
		area = clipped
	}
	scale := info.Screen.Scale
	if scale <= 0 {
		scale = 1
	}
	return agent.ScreenshotOptions{Region: area, Scale: 1.0 / scale}, nil
}

func (d *Device) capture(ctx context.Context, opts agent.ScreenshotOptions) (image.Image, error) {
	b, err := d.Agent.ScreenshotWithOptions(ctx, opts)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("decoding screenshot: %w", err)
	}
	return img, nil
}

// Ignore small color differences from image compression. Require a change
// in at least one percent of pixels.
func changed(a, b image.Image) bool {
	r := a.Bounds()
	if r != b.Bounds() {
		return true
	}
	var total, diff int
	for y := r.Min.Y; y < r.Max.Y; y += 2 {
		for x := r.Min.X; x < r.Max.X; x += 2 {
			r1, g1, b1, _ := a.At(x, y).RGBA()
			r2, g2, b2, _ := b.At(x, y).RGBA()
			if absDiff(r1, r2)+absDiff(g1, g2)+absDiff(b1, b2) > 48<<8 {
				diff++
			}
			total++
		}
	}
	return total > 0 && diff*100 >= total
}

func absDiff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}
