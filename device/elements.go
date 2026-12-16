package device

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/naru-jpn/rein/agent"
)

// Role is the normalized function of a UI element.
type Role = agent.Role

const (
	RoleTap    = agent.RoleTap
	RoleInput  = agent.RoleInput
	RoleToggle = agent.RoleToggle
	RoleScroll = agent.RoleScroll
	RoleText   = agent.RoleText
)

// Element represents a visible control or text in a compact screen summary.
type Element struct {
	// NodePath contains child offsets from this observation's hierarchy root.
	// A root match is an empty array. Omitted outside hierarchy observations.
	NodePath *[]int `json:"nodePath,omitempty"`
	Role     Role   `json:"role"`
	Type     string `json:"type"`
	// Text falls back to descendant text for controls without their own caption.
	Text  string     `json:"text,omitempty"`
	ID    string     `json:"id,omitempty"`
	Frame agent.Rect `json:"frame"`
	// Omit false state flags to keep summaries small.
	Disabled bool `json:"disabled,omitempty"`
	Selected bool `json:"selected,omitempty"`
	Focused  bool `json:"focused,omitempty"`
	Checked  bool `json:"checked,omitempty"`
	// Selector identifies this element on the current screen. It may point to
	// a label inside a control when the control has no identifier or text.
	Selector string `json:"selector"`
}

type elemEntry struct {
	elem                Element
	node                *agent.Node
	inner               *agent.Node
	hasChildInteractive bool
}

// Elements returns visible controls and text with copyable selectors.
func (d *Device) Elements(ctx context.Context) ([]Element, error) {
	return d.ElementsWithOptions(ctx, ElementOptions{})
}

// ElementOptions controls how the agent obtains the source hierarchy.
type ElementOptions struct {
	Fresh bool
}

// ElementsWithOptions summarizes a visible tree, optionally requiring a cache reset.
func (d *Device) ElementsWithOptions(ctx context.Context, opts ElementOptions) ([]Element, error) {
	root, err := d.Agent.TreeWithOptions(ctx, agent.TreeOptions{VisibleOnly: true, Fresh: opts.Fresh})
	if err != nil {
		return nil, err
	}
	screen, err := d.screenFor(ctx, root)
	if err != nil {
		return nil, err
	}
	return Elements(root, screen), nil
}

// Prefer the root bounds when they describe the entire display to save
// a round trip to /info.
func (d *Device) screenFor(ctx context.Context, root *agent.Node) (agent.Screen, error) {
	if root != nil && !root.Frame.Empty() {
		return agent.Screen{Width: root.Frame.Width, Height: root.Frame.Height}, nil
	}
	info, err := d.Agent.Info(ctx)
	if err != nil {
		return agent.Screen{}, err
	}
	return info.Screen, nil
}

// Elements summarizes visible nodes whose centers lie on the screen.
//
// Fold descendant labels into controls and omit redundant containers.
// Visibility does not account for occlusion by sheets or other overlays.
func Elements(root *agent.Node, screen agent.Screen) []Element {
	return summarize(root, screen, false)
}

func summarize(root *agent.Node, screen agent.Screen, paths bool) []Element {
	area := agent.Rect{Width: screen.Width, Height: screen.Height}
	var entries []elemEntry
	var path []int
	var walk func(n *agent.Node, owner int)
	walk = func(n *agent.Node, owner int) {
		before := len(entries)
		if n.Visible && (area.Empty() || area.Contains(n.Frame.Center())) {
			role := n.Role
			text := firstNonEmpty(n.Text, n.Label, n.Value)
			switch {
			case role == RoleTap || role == RoleInput || role == RoleToggle:
				if owner >= 0 {
					entries[owner].hasChildInteractive = true
				}
				entries = append(entries, elemEntry{elem: element(n, role, text), node: n})
				owner = len(entries) - 1
			case role == RoleScroll:
				entries = append(entries, elemEntry{elem: element(n, role, text), node: n})
			case text != "" && owner >= 0:
				// Associate the label with its nearest interactive ancestor.
				e := &entries[owner]
				if firstNonEmpty(e.node.Text, e.node.Label, e.node.Value) == "" && !strings.Contains(e.elem.Text, text) {
					e.elem.Text = strings.TrimSpace(e.elem.Text + " " + text)
					if e.inner == nil {
						e.inner = n
					}
				}
			case role == RoleText && text != "":
				entries = append(entries, elemEntry{elem: element(n, RoleText, text), node: n})
			}
		}
		if paths && len(entries) > before {
			// Copy the path before descending. Pruning keeps the original
			// control's path even when a child supplies its caption.
			source := append([]int{}, path...)
			entries[before].elem.NodePath = &source
		}
		for i, c := range n.Children {
			if paths {
				path = append(path, i)
			}
			walk(c, owner)
			if paths {
				path = path[:len(path)-1]
			}
		}
	}
	walk(root, -1)

	idx := newTreeIndex(root)
	// Suppress empty wrappers around interactive children.
	list := make([]Element, 0, len(entries))
	for i := range entries {
		e := &entries[i]
		if e.hasChildInteractive && e.elem.Text == "" {
			continue
		}
		e.elem.Selector = idx.selectorFor(e.node, e.inner)
		list = append(list, e.elem)
	}
	return pruneRedundantElements(list)
}

// Drop duplicate frames and stacks of controls at the same origin.
func pruneRedundantElements(list []Element) []Element {
	if len(list) <= 1 {
		return list
	}
	type dupKey struct {
		role Role
		text string
		id   string
		x, y int
	}
	type originKey struct {
		x, y int
	}

	seen := make(map[dupKey]struct{}, len(list))
	deduped := make([]Element, 0, len(list))
	originCounts := make(map[originKey]int, len(list))

	for _, e := range list {
		dk := dupKey{
			role: e.Role,
			text: e.Text,
			id:   e.ID,
			x:    int(math.Round(e.Frame.X)),
			y:    int(math.Round(e.Frame.Y)),
		}
		if _, exists := seen[dk]; exists {
			continue
		}
		seen[dk] = struct{}{}
		deduped = append(deduped, e)
		if e.Role != RoleScroll && !e.Frame.Empty() {
			ok := originKey{
				x: int(math.Round(e.Frame.X / 2)),
				y: int(math.Round(e.Frame.Y / 2)),
			}
			originCounts[ok]++
		}
	}

	out := make([]Element, 0, len(deduped))
	for _, e := range deduped {
		if e.Role != RoleScroll && !e.Frame.Empty() {
			ok := originKey{
				x: int(math.Round(e.Frame.X / 2)),
				y: int(math.Round(e.Frame.Y / 2)),
			}
			if originCounts[ok] >= 4 {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

func element(n *agent.Node, role Role, text string) Element {
	return Element{
		Role: role, Type: n.Type, Text: text, ID: n.ID, Frame: n.Frame,
		Disabled: !n.Enabled, Selected: n.Selected, Focused: n.Focused, Checked: n.Checked,
	}
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

func shortType(t string) string {
	return t[strings.LastIndexByte(t, '.')+1:]
}

// Index visible nodes once to avoid scanning the tree for each selector.
type treeIndex struct {
	byID    map[string][]*agent.Node
	byText  map[string][]*agent.Node
	byLabel map[string][]*agent.Node
	byType  map[string][]*agent.Node
}

func newTreeIndex(root *agent.Node) *treeIndex {
	idx := &treeIndex{
		byID:    map[string][]*agent.Node{},
		byText:  map[string][]*agent.Node{},
		byLabel: map[string][]*agent.Node{},
		byType:  map[string][]*agent.Node{},
	}
	root.Walk(func(n *agent.Node) bool {
		if !n.Visible {
			return true
		}
		if n.ID != "" {
			idx.byID[n.ID] = append(idx.byID[n.ID], n)
		}
		if n.Text != "" {
			idx.byText[n.Text] = append(idx.byText[n.Text], n)
		}
		if n.Label != "" {
			idx.byLabel[n.Label] = append(idx.byLabel[n.Label], n)
		}
		if t := shortType(n.Type); t != "" {
			idx.byType[t] = append(idx.byType[t], n)
		}
		return true
	})
	return idx
}

func (idx *treeIndex) nodesFor(key, val string) []*agent.Node {
	switch key {
	case "id":
		return idx.byID[val]
	case "text":
		return idx.byText[val]
	case "label":
		return idx.byLabel[val]
	}
	return nil
}

// Prefer unique IDs, text or labels, optionally qualified by type.
// Try a nested label before resorting to a positional suffix.
func (idx *treeIndex) selectorFor(n, inner *agent.Node) string {
	typ := shortType(n.Type)
	type cand struct {
		key, val, quoted string
	}
	var cands []cand
	for _, kv := range [][2]string{{"id", n.ID}, {"text", n.Text}, {"label", n.Label}} {
		if kv[1] == "" {
			continue
		}
		if q, ok := quoteValue(kv[1]); ok {
			cands = append(cands, cand{key: kv[0], val: kv[1], quoted: q})
		}
	}
	for _, c := range cands {
		list := idx.nodesFor(c.key, c.val)
		if len(list) == 1 && list[0] == n {
			return c.key + "=" + c.quoted
		}
		var match *agent.Node
		count := 0
		for _, m := range list {
			if shortType(m.Type) == typ {
				match = m
				count++
				if count > 1 {
					break
				}
			}
		}
		if count == 1 && match == n {
			return "type=" + typ + "," + c.key + "=" + c.quoted
		}
	}
	if inner != nil && inner.Text != "" && n.Frame.Contains(inner.Frame.Center()) {
		if q, ok := quoteValue(inner.Text); ok {
			if list := idx.byText[inner.Text]; len(list) == 1 && list[0] == inner {
				return "text=" + q
			}
		}
	}
	if len(cands) > 0 {
		c := cands[0]
		base := "type=" + typ + "," + c.key + "=" + c.quoted
		pos := 0
		for _, m := range idx.nodesFor(c.key, c.val) {
			if shortType(m.Type) != typ {
				continue
			}
			if m == n {
				if pos == 0 {
					return base
				}
				return base + "#" + strconv.Itoa(pos)
			}
			pos++
		}
		return base
	}
	base := "type=" + typ
	for i, m := range idx.byType[typ] {
		if m == n {
			if i == 0 {
				return base
			}
			return base + "#" + strconv.Itoa(i)
		}
	}
	return base
}

// Quote values containing commas, spaces or selector syntax.
func quoteValue(v string) (string, bool) {
	switch {
	case !strings.Contains(v, `"`):
		return `"` + v + `"`, true
	case !strings.Contains(v, "'"):
		return "'" + v + "'", true
	}
	return "", false
}
