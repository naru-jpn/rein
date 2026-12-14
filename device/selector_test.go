package device

import (
	"testing"

	"github.com/naru-jpn/rein/agent"
)

func sampleTree() *agent.Node {
	return &agent.Node{Type: "Application", Children: []*agent.Node{
		{Type: "android.widget.Button", Role: agent.RoleTap, ID: "com.example:id/ok", Text: "OK", Enabled: true, Visible: true},
		{Type: "Button", Role: agent.RoleTap, Label: "Sign in", Enabled: false, Visible: true},
		{Type: "TextField", Role: agent.RoleInput, Text: "email", Enabled: true, Visible: true},
		{Type: "Switch", Role: agent.RoleToggle, Label: "Notifications", Enabled: true, Visible: true, Checked: true},
		{Type: "Cell", Role: agent.RoleTap, Text: "a, b", Visible: true},
		{Type: "Cell", Role: agent.RoleTap, Text: "row 2", Visible: true},
		{Type: "Cell", Role: agent.RoleTap, Text: "offscreen"},
	}}
}

func TestSelector(t *testing.T) {
	root := sampleTree()
	cases := []struct {
		sel  string
		want string // Expected text or label, empty for no match.
	}{
		{"text=OK", "OK"},
		{"OK", "OK"},
		{"type=Button", "OK"},
		{"type=Button#1", "Sign in"},
		{"label*=Sign", "Sign in"},
		{"id~=:id/o.$", "OK"},
		{"type=Button,enabled=false", "Sign in"},
		{`text="a, b"`, "a, b"},
		{"type=Cell#1", "row 2"},
		{"type=Cell#5", ""},
		{"text=nothing", ""},
		{"text=offscreen", ""},
		{"text=offscreen,visible=any", "offscreen"},
		{"text=offscreen,visible=false", "offscreen"},
		{"role=input", "email"},
		{"role=toggle,checked=true", "Notifications"},
		{"role=toggle,checked=false", ""},
		{"role~=input|toggle", "email"},
	}
	for _, c := range cases {
		sel, err := ParseSelector(c.sel)
		if err != nil {
			t.Fatalf("%s: %v", c.sel, err)
		}
		n := sel.Find(root)
		got := ""
		if n != nil {
			got = n.Text
			if got == "" {
				got = n.Label
			}
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.sel, got, c.want)
		}
	}
}

func TestSelectorErrors(t *testing.T) {
	for _, s := range []string{"", "color=red", `text="open`, "enabled=yes", "checked=on", "id~=(", "visible=maybe"} {
		if _, err := ParseSelector(s); err == nil {
			t.Errorf("%q: expected error", s)
		}
	}
}
