package device

import (
	"testing"

	"github.com/naru-jpn/rein/agent"
)

func node(typ string, role Role, x, y, w, h float64, children ...*agent.Node) *agent.Node {
	return &agent.Node{Type: typ, Role: role, Visible: true, Enabled: true,
		Frame: agent.Rect{X: x, Y: y, Width: w, Height: h}, Children: children}
}

func with(n *agent.Node, f func(*agent.Node)) *agent.Node { f(n); return n }

var screen = agent.Screen{Width: 400, Height: 900, Scale: 3}

// Each generated selector must resolve to the intended node.
func checkSelectors(t *testing.T, root *agent.Node, list []Element) {
	t.Helper()
	for _, e := range list {
		sel, err := ParseSelector(e.Selector)
		if err != nil {
			t.Errorf("%s: %v", e.Selector, err)
			continue
		}
		n := sel.Find(root)
		if n == nil || !e.Frame.Contains(n.Frame.Center()) {
			t.Errorf("selector %s does not point at %s %v (got %v)", e.Selector, e.Type, e.Frame, n)
		}
	}
}

func TestElementsIOS(t *testing.T) {
	cell := func(y float64) *agent.Node {
		return node("Cell", RoleTap, 10, y, 60, 60, node("Image", "", 10, y, 60, 60))
	}
	root := node("Application", "", 0, 0, 400, 900,
		with(node("Image", RoleTap, 10, 10, 30, 30), func(n *agent.Node) { n.ID = "close" }),
		node("Other", "", 0, 50, 400, 50,
			node("Button", RoleTap, 100, 60, 200, 40,
				with(node("StaticText", RoleText, 120, 70, 50, 20), func(n *agent.Node) { n.Text = "Save" }),
				with(node("Image", "", 180, 70, 20, 20), func(n *agent.Node) { n.ID = "icon" }),
			)),
		with(node("StaticText", RoleText, 10, 120, 200, 20), func(n *agent.Node) { n.Text = "Birthday, required" }),
		with(node("TextField", RoleInput, 10, 150, 300, 40), func(n *agent.Node) { n.Text = "abc"; n.Focused = true }),
		with(node("Switch", RoleToggle, 10, 200, 50, 30), func(n *agent.Node) { n.Label = "Notifications"; n.Checked = true }),
		node("CollectionView", RoleScroll, 0, 300, 400, 100, cell(300), cell(370),
			node("Cell", RoleTap, 100, 300, 60, 60, with(node("Button", RoleTap, 100, 300, 60, 60), func(n *agent.Node) { n.Text = "Wrapped" }))),
		with(node("Button", RoleTap, 10, 950, 100, 40), func(n *agent.Node) { n.Text = "Offscreen" }),
		with(node("Button", RoleTap, 10, 500, 100, 40), func(n *agent.Node) { n.Text = "Hidden"; n.Visible = false }),
		with(node("Button", RoleTap, 10, 600, 100, 40), func(n *agent.Node) { n.Text = "OK"; n.Enabled = false }),
		with(node("Button", RoleTap, 120, 600, 100, 40), func(n *agent.Node) { n.Text = "OK" }),
	)
	list := Elements(root, screen)
	want := []struct {
		role Role
		typ  string
		text string
	}{
		{RoleTap, "Image", ""},
		{RoleTap, "Button", "Save"},
		{RoleText, "StaticText", "Birthday, required"},
		{RoleInput, "TextField", "abc"},
		{RoleToggle, "Switch", "Notifications"},
		{RoleScroll, "CollectionView", ""},
		{RoleTap, "Cell", ""},
		{RoleTap, "Cell", ""},
		{RoleTap, "Button", "Wrapped"},
		{RoleTap, "Button", "OK"},
		{RoleTap, "Button", "OK"},
	}
	if len(list) != len(want) {
		for _, e := range list {
			t.Logf("%+v", e)
		}
		t.Fatalf("got %d elements, want %d", len(list), len(want))
	}
	for i, w := range want {
		if e := list[i]; e.Role != w.role || e.Type != w.typ || e.Text != w.text {
			t.Errorf("[%d] got %s %s %q, want %s %s %q", i, e.Role, e.Type, e.Text, w.role, w.typ, w.text)
		}
	}
	if !list[3].Focused || !list[4].Checked || !list[9].Disabled || list[10].Disabled {
		t.Errorf("states: focused=%v checked=%v disabled=%v,%v", list[3].Focused, list[4].Checked, list[9].Disabled, list[10].Disabled)
	}
	checkSelectors(t, root, list)
	if got := list[7].Selector; got != "type=Cell#1" {
		t.Errorf("second cell selector = %s, want type=Cell#1", got)
	}
	if got := list[0].Selector; got != `id="close"` {
		t.Errorf("image selector = %s", got)
	}
}

func TestElementsAndroid(t *testing.T) {
	root := node("hierarchy", "", 0, 0, 0, 0,
		node("android.widget.LinearLayout", RoleTap, 0, 100, 400, 80,
			with(node("android.widget.TextView", RoleText, 10, 110, 200, 30), func(n *agent.Node) { n.Text = "Wi-Fi" }),
			with(node("android.widget.TextView", RoleText, 10, 140, 200, 30), func(n *agent.Node) { n.Text = "Connected" }),
		),
		with(node("android.widget.EditText", RoleInput, 10, 200, 300, 50), func(n *agent.Node) { n.Attrs = map[string]string{"hint": "Name"} }),
		with(node("android.widget.Switch", RoleToggle, 300, 300, 80, 40), func(n *agent.Node) { n.Checked = true }),
		node("androidx.recyclerview.widget.RecyclerView", RoleScroll, 0, 400, 400, 400),
		with(node("android.widget.TextView", RoleText, 10, 850, 200, 30), func(n *agent.Node) { n.Text = "Description" }),
		// Custom class names without package prefixes can still have roles.
		with(node("ComposeClickable", RoleTap, 10, 700, 120, 40), func(n *agent.Node) { n.Text = "Send" }),
	)
	list := Elements(root, screen)
	want := []struct {
		role Role
		text string
	}{
		{RoleTap, "Wi-Fi Connected"},
		{RoleInput, ""},
		{RoleToggle, ""},
		{RoleScroll, ""},
		{RoleText, "Description"},
		{RoleTap, "Send"},
	}
	if len(list) != len(want) {
		for _, e := range list {
			t.Logf("%+v", e)
		}
		t.Fatalf("got %d elements, want %d", len(list), len(want))
	}
	for i, w := range want {
		if e := list[i]; e.Role != w.role || e.Text != w.text {
			t.Errorf("[%d] got %s %q, want %s %q", i, e.Role, e.Text, w.role, w.text)
		}
	}
	if got := list[0].Selector; got != `text="Wi-Fi"` {
		t.Errorf("row selector = %s, want its inner text", got)
	}
	if !list[2].Checked {
		t.Error("switch should be checked")
	}
	checkSelectors(t, root, list)
}

func TestElementsLargeTreeSelectors(t *testing.T) {
	// Mix duplicate captions and unique IDs in a large hierarchy.
	children := make([]*agent.Node, 0, 200)
	for i := 0; i < 200; i++ {
		y := float64((i % 20) * 40)
		b := node("Button", RoleTap, float64((i/20)*35), y, 30, 30)
		if i%3 == 0 {
			b.Text = "Same"
		} else {
			b.ID = "item-" + string(rune('a'+i%26))
		}
		children = append(children, b)
	}
	root := node("Application", "", 0, 0, 400, 900, children...)
	list := Elements(root, screen)
	if len(list) != 200 {
		t.Fatalf("got %d elements, want 200", len(list))
	}
	checkSelectors(t, root, list)
}

func TestElementsPrunesDuplicatesAndStackedCells(t *testing.T) {
	// Suppress nested duplicates and a stack of elements at the scroll boundary.
	// Keep the visible input, button and scroll container.
	children := []*agent.Node{
		node("ScrollView", RoleScroll, 0, 148, 393, 704),
		node("ScrollView", RoleScroll, 0, 148, 393, 704),
		with(node("TextView", RoleInput, 48, 362, 60, 14), func(n *agent.Node) { n.Text = "Hello" }),
		with(node("TextView", RoleInput, 48, 362, 59, 14), func(n *agent.Node) { n.Text = "Hello" }),
		with(node("Button", RoleTap, 311, 776, 34, 34), func(n *agent.Node) { n.Text = "Settings" }),
	}
	for i := 0; i < 10; i++ {
		children = append(children, with(node("StaticText", RoleText, 8, 738, 60, 14), func(n *agent.Node) {
			n.Text = "Duplicate-" + string(rune('A'+i))
		}))
	}
	root := node("Application", "", 0, 0, 400, 900, children...)
	list := Elements(root, screen)
	if len(list) != 3 {
		for _, e := range list {
			t.Logf("%+v", e)
		}
		t.Fatalf("got %d elements, want 3", len(list))
	}
	if list[0].Role != RoleScroll || list[1].Text != "Hello" || list[2].Text != "Settings" {
		t.Errorf("unexpected remaining elements: %+v", list)
	}
}

// Verify that copyable selectors preserve Unicode, embedded commas and duplicate labels.
func TestMultilingualSelectors(t *testing.T) {
	screen := agent.Screen{Width: 400, Height: 800, Scale: 1}
	root := node("Application", "", 0, 0, 400, 800)
	for i, text := range []string{"保存, Save 🌍", "保存, Save 🌍", "カタカナとひらがな"} {
		button := node("Button", RoleTap, 10, float64(50+i*60), 300, 48)
		button.Text = text
		root.Children = append(root.Children, button)
	}
	list := Elements(root, screen)
	if len(list) != len(root.Children) {
		t.Fatalf("got %d controls", len(list))
	}
	for i, e := range list {
		sel, err := ParseSelector(e.Selector)
		if err != nil || sel.Find(root) != root.Children[i] || e.Text != root.Children[i].Text {
			t.Errorf("element %d did not round-trip: %+v, %v", i, e, err)
		}
	}
}
