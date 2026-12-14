package device

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"strconv"
	"time"

	"github.com/naru-jpn/rein/agent"
)

// ErrNotStable indicates that the screen did not settle before the deadline.
var ErrNotStable = errors.New("screen did not settle")

// DefaultQuiet is the default interval without changes.
const DefaultQuiet = 500 * time.Millisecond

// Stable controls hierarchy stability checks.
type Stable struct {
	// Quiet sets the required period without changes.
	Quiet time.Duration
	// Ignore excludes matching subtrees such as continuously updating timers.
	Ignore []Selector
	// Before is the pre-action fingerprint used to detect a change.
	Before *uint64
}

// ParseStable validates the quiet interval and ignore selectors.
func ParseStable(quiet time.Duration, ignores []string) (Stable, error) {
	opts := Stable{Quiet: quiet}
	for _, v := range ignores {
		sel, err := ParseSelector(v)
		if err != nil {
			return Stable{}, fmt.Errorf("ignore: %w", err)
		}
		opts.Ignore = append(opts.Ignore, sel)
	}
	return opts, nil
}

// WaitStable waits for the visible hierarchy to remain unchanged for Quiet.
// On timeout it returns the last hierarchy and ErrNotStable.
//
// Visible content and geometry determine stability. Video can keep playing
// without changing the hierarchy.
func (d *Device) WaitStable(ctx context.Context, opts Stable) (*agent.Node, error) {
	quiet := opts.Quiet
	if quiet <= 0 {
		quiet = DefaultQuiet
	}
	ctx, cancel := context.WithTimeout(ctx, d.Timeout)
	defer cancel()
	var (
		last     uint64
		since    time.Time // Time the current fingerprint first appeared.
		lastRoot *agent.Node
	)
	notStable := func() (*agent.Node, error) {
		return lastRoot, fmt.Errorf("%w within %v", ErrNotStable, d.Timeout)
	}
	for {
		root, err := d.tree(ctx, true)
		if err != nil {
			if ctx.Err() != nil {
				return notStable()
			}
			return nil, err
		}
		lastRoot = root
		now := time.Now()
		fp := fingerprint(root, opts.Ignore)
		switch {
		case since.IsZero() || fp != last:
			last, since = fp, now
		case now.Sub(since) >= quiet:
			return root, nil
		}
		// Wake at the next poll or when the quiet interval ends, whichever comes first.
		wait := min(d.PollInterval, quiet-now.Sub(since))
		select {
		case <-ctx.Done():
			return notStable()
		case <-time.After(max(wait, 0)):
		}
	}
}

// Fingerprint visible content while excluding ignored subtrees.
func fingerprint(root *agent.Node, ignore []Selector) uint64 {
	h := fnv.New64a()
	var buf [64]byte
	writeStr := func(s string) {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	writeInt := func(v int64) {
		b := strconv.AppendInt(buf[:0], v, 10)
		b = append(b, 0)
		h.Write(b)
	}
	writeBool := func(v bool) {
		if v {
			h.Write([]byte{'1', 0})
		} else {
			h.Write([]byte{'0', 0})
		}
	}
	var walk func(n *agent.Node, depth int)
	walk = func(n *agent.Node, depth int) {
		for _, s := range ignore {
			if s.Match(n) {
				return
			}
		}
		if n.Visible {
			f := n.Frame
			writeInt(int64(depth))
			writeStr(n.Type)
			writeStr(n.ID)
			writeStr(n.Text)
			writeStr(n.Label)
			writeStr(n.Value)
			writeInt(int64(math.Round(f.X)))
			writeInt(int64(math.Round(f.Y)))
			writeInt(int64(math.Round(f.Width)))
			writeInt(int64(math.Round(f.Height)))
			writeBool(n.Enabled)
			writeBool(n.Selected)
			writeBool(n.Focused)
		}
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	walk(root, 0)
	return h.Sum64()
}

// View selects the representation returned by Settle.
type View string

const (
	ViewElements View = "elements"
	ViewTree     View = "tree"
)

// TreeFingerprint returns the fingerprint of the current visible hierarchy.
func (d *Device) TreeFingerprint(ctx context.Context, ignore []Selector) (uint64, error) {
	root, err := d.tree(ctx, true)
	if err != nil {
		return 0, err
	}
	return fingerprint(root, ignore), nil
}

// Infer the foreground app from the hierarchy when possible.
func (d *Device) detectCurrentApp(ctx context.Context, root *agent.Node) string {
	if pkg := dominantPackage(root); pkg != "" {
		return pkg
	}
	if appID := d.Agent.AppID(); appID != "" {
		return appID
	}
	if st, err := d.Agent.Status(ctx); err == nil && st.CurrentApp != "" {
		return st.CurrentApp
	}
	return ""
}

// Prefer the most common visible package outside the Android system UI.
func dominantPackage(root *agent.Node) string {
	if root == nil {
		return ""
	}
	counts := map[string]int{}
	root.Walk(func(n *agent.Node) bool {
		if !n.Visible || n.Attrs == nil {
			return true
		}
		if pkg := n.Attrs["package"]; pkg != "" {
			counts[pkg]++
		}
		return true
	})
	if len(counts) == 0 {
		return ""
	}
	var bestPkg string
	bestCount := 0
	for pkg, cnt := range counts {
		if pkg == "com.android.systemui" {
			continue
		}
		if cnt > bestCount || (cnt == bestCount && pkg < bestPkg) {
			bestPkg, bestCount = pkg, cnt
		}
	}
	if bestPkg != "" {
		return bestPkg
	}
	return "com.android.systemui"
}

// Snapshot describes the screen after a stability check.
type Snapshot struct {
	// Stable reports whether the quiet interval elapsed.
	Stable bool `json:"stable"`
	// Changed compares the result with Stable.Before.
	Changed *bool `json:"changed,omitempty"`
	// CurrentApp identifies the foreground package or bundle when known.
	CurrentApp string      `json:"currentApp,omitempty"`
	Elements   []Element   `json:"elements,omitempty"`
	Tree       *agent.Node `json:"tree,omitempty"`
}

// Settle waits for stability and returns the requested view.
// A timeout returns the last snapshot with Stable false.
func (d *Device) Settle(ctx context.Context, view View, opts Stable) (*Snapshot, error) {
	switch view {
	case ViewElements, ViewTree:
	default:
		return nil, fmt.Errorf("unknown view %q (elements or tree)", view)
	}
	root, err := d.WaitStable(ctx, opts)
	if err != nil && !(errors.Is(err, ErrNotStable) && root != nil) {
		return nil, err
	}
	snap := &Snapshot{
		Stable:     err == nil,
		CurrentApp: d.detectCurrentApp(ctx, root),
	}
	if opts.Before != nil {
		changed := fingerprint(root, opts.Ignore) != *opts.Before
		snap.Changed = &changed
	}
	if view == ViewTree {
		snap.Tree = root
	} else {
		screen, err := d.screenFor(ctx, root)
		if err != nil {
			return nil, err
		}
		snap.Elements = Elements(root, screen)
	}
	return snap, nil
}
