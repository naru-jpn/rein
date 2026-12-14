package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"text/tabwriter"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/device"
)

func printJSON(out io.Writer, v any) error {
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func describe(n *agent.Node) string {
	var b strings.Builder
	b.WriteString(n.Type)
	for _, kv := range [][2]string{{"id", n.ID}, {"text", n.Text}, {"label", n.Label}, {"value", n.Value}} {
		if kv[1] != "" && !(kv[0] == "label" && kv[1] == n.Text) {
			fmt.Fprintf(&b, " %s=%q", kv[0], kv[1])
		}
	}
	f := n.Frame
	fmt.Fprintf(&b, " [%g,%g %gx%g]", f.X, f.Y, f.Width, f.Height)
	if !n.Enabled {
		b.WriteString(" disabled")
	}
	return b.String()
}

// Keep the copyable selector in the final column.
func printElements(out io.Writer, list []device.Element) {
	w := tabwriter.NewWriter(out, 0, 4, 1, ' ', 0)
	for i, e := range list {
		var flags []string
		for _, f := range []struct {
			on   bool
			name string
		}{{e.Disabled, "disabled"}, {e.Selected, "selected"}, {e.Focused, "focused"}, {e.Checked, "checked"}} {
			if f.on {
				flags = append(flags, f.name)
			}
		}
		text := strings.ReplaceAll(e.Text, "\n", " ")
		if len([]rune(text)) > 40 {
			text = string([]rune(text)[:40]) + "…"
		}
		f := e.Frame
		fmt.Fprintf(w, "%d\t%s\t%s\t%q\t[%g,%g %gx%g]\t%s\t%s\n", i, e.Role, e.Type[strings.LastIndexByte(e.Type, '.')+1:],
			text, round1(f.X), round1(f.Y), round1(f.Width), round1(f.Height), strings.Join(flags, ","), e.Selector)
	}
	w.Flush()
}

// Round fractional iOS coordinates for display only.
func round1(v float64) float64 { return math.Round(v*10) / 10 }

func printTree(out io.Writer, n *agent.Node, depth int) {
	if depth == 0 || !n.Frame.Empty() {
		fmt.Fprintf(out, "%s%s\n", strings.Repeat("  ", depth), describe(n))
	}
	for _, c := range n.Children {
		printTree(out, c, depth+1)
	}
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
