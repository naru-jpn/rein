package device

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/naru-jpn/rein/agent"
)

// Selector matches nodes in the UI hierarchy.
//
// Examples accepted by ParseSelector:
//
//	text=Login                   exact match
//	label*=Sign                  substring
//	id~=^item_[0-9]+$            regular expression
//	type=Button,enabled=true     conjunction
//	text="a, b"                  quoted value
//	Login                        match text, label or ID
//	type=Cell#2                  third match
//
// Boolean keys include enabled, selected, focused, checked and visible.
//
// By default only visible nodes match. Use visible=any to include hidden nodes.
//
// A type can be fully qualified or a short name such as Button.
type Selector struct {
	Conds []Cond
	Index int // Zero-based position among matches.
	src   string
}

// Op specifies how a condition compares values.
type Op int

const (
	OpEqual    Op = iota // =
	OpContains           // *=
	OpRegexp             // ~=
)

// Cond is a single selector condition.
type Cond struct {
	Key   string
	Op    Op
	Value string
	re    *regexp.Regexp
}

var validKeys = map[string]bool{
	"id": true, "text": true, "label": true, "value": true, "type": true, "role": true, "any": true,
	"enabled": true, "selected": true, "focused": true, "checked": true, "visible": true,
}

// MustParseSelector panics on invalid syntax. Use it for constant selectors.
func MustParseSelector(s string) Selector {
	sel, err := ParseSelector(s)
	if err != nil {
		panic(err)
	}
	return sel
}

// ParseSelector parses a selector and validates its conditions.
func ParseSelector(s string) (Selector, error) {
	sel := Selector{src: s}
	body := strings.TrimSpace(s)
	if i := strings.LastIndexByte(body, '#'); i >= 0 && !inQuotes(body, i) {
		if n, err := strconv.Atoi(body[i+1:]); err == nil && n >= 0 {
			sel.Index = n
			body = strings.TrimSpace(body[:i])
		}
	}
	terms, err := splitTerms(body)
	if err != nil {
		return Selector{}, fmt.Errorf("selector %q: %w", s, err)
	}
	if len(terms) == 0 {
		return Selector{}, fmt.Errorf("selector %q: empty", s)
	}
	hasVisible := false
	for _, t := range terms {
		c, err := parseCond(t)
		if err != nil {
			return Selector{}, fmt.Errorf("selector %q: %w", s, err)
		}
		if c.Key == "visible" {
			hasVisible = true
			if c.Value == "any" {
				continue
			}
		}
		sel.Conds = append(sel.Conds, c)
	}
	if !hasVisible {
		sel.Conds = append(sel.Conds, Cond{Key: "visible", Op: OpEqual, Value: "true"})
	}
	return sel, nil
}

func (s Selector) String() string {
	if s.src != "" {
		return s.src
	}
	parts := make([]string, len(s.Conds))
	for i, c := range s.Conds {
		op := map[Op]string{OpEqual: "=", OpContains: "*=", OpRegexp: "~="}[c.Op]
		parts[i] = c.Key + op + strconv.Quote(c.Value)
	}
	out := strings.Join(parts, ",")
	if s.Index > 0 {
		out += "#" + strconv.Itoa(s.Index)
	}
	return out
}

func inQuotes(s string, pos int) bool {
	var q rune
	for i, r := range s {
		if i >= pos {
			break
		}
		switch {
		case q == 0 && (r == '"' || r == '\''):
			q = r
		case q != 0 && r == q:
			q = 0
		}
	}
	return q != 0
}

// Split only on commas outside quotes.
func splitTerms(s string) ([]string, error) {
	var terms []string
	var cur strings.Builder
	var q rune
	for _, r := range s {
		switch {
		case q == 0 && (r == '"' || r == '\''):
			q = r
			cur.WriteRune(r)
		case q != 0 && r == q:
			q = 0
			cur.WriteRune(r)
		case q == 0 && r == ',':
			if t := strings.TrimSpace(cur.String()); t != "" {
				terms = append(terms, t)
			}
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	if q != 0 {
		return nil, fmt.Errorf("unterminated quote")
	}
	if t := strings.TrimSpace(cur.String()); t != "" {
		terms = append(terms, t)
	}
	return terms, nil
}

func unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

func parseCond(t string) (Cond, error) {
	eq := -1
	if !(len(t) > 0 && (t[0] == '"' || t[0] == '\'')) {
		eq = strings.IndexByte(t, '=')
	}
	if eq < 0 {
		return Cond{Key: "any", Op: OpEqual, Value: unquote(t)}, nil
	}
	key, op := strings.TrimSpace(t[:eq]), OpEqual
	switch {
	case strings.HasSuffix(key, "*"):
		key, op = strings.TrimSpace(key[:len(key)-1]), OpContains
	case strings.HasSuffix(key, "~"):
		key, op = strings.TrimSpace(key[:len(key)-1]), OpRegexp
	}
	if !validKeys[key] {
		return Cond{}, fmt.Errorf("unknown key %q", key)
	}
	c := Cond{Key: key, Op: op, Value: unquote(t[eq+1:])}
	switch key {
	case "enabled", "selected", "focused", "checked", "visible":
		if _, err := strconv.ParseBool(c.Value); (err != nil && !(key == "visible" && c.Value == "any")) || op != OpEqual {
			return Cond{}, fmt.Errorf("%s must be compared with =true or =false", key)
		}
	}
	if op == OpRegexp {
		re, err := regexp.Compile(c.Value)
		if err != nil {
			return Cond{}, fmt.Errorf("bad regexp for %s: %w", key, err)
		}
		c.re = re
	}
	return c, nil
}

// NeedsHidden reports whether a visible-only hierarchy could omit matches.
func (s Selector) NeedsHidden() bool {
	for _, c := range s.Conds {
		if c.Key == "visible" && c.Op == OpEqual && c.Value == "true" {
			return false
		}
	}
	return true
}

// Match reports whether n satisfies every condition.
func (s Selector) Match(n *agent.Node) bool {
	for _, c := range s.Conds {
		if !c.match(n) {
			return false
		}
	}
	return true
}

func (c Cond) match(n *agent.Node) bool {
	switch c.Key {
	case "id":
		return c.matchString(n.ID)
	case "text":
		return c.matchString(n.Text)
	case "label":
		return c.matchString(n.Label)
	case "value":
		return c.matchString(n.Value)
	case "any":
		return c.matchString(n.Text) || c.matchString(n.Label) || c.matchString(n.ID)
	case "type":
		if c.matchString(n.Type) {
			return true
		}
		if i := strings.LastIndexByte(n.Type, '.'); i >= 0 {
			return c.matchString(n.Type[i+1:])
		}
		return false
	case "role":
		return c.matchString(string(n.Role))
	case "enabled":
		return strconv.FormatBool(n.Enabled) == c.Value
	case "selected":
		return strconv.FormatBool(n.Selected) == c.Value
	case "focused":
		return strconv.FormatBool(n.Focused) == c.Value
	case "checked":
		return strconv.FormatBool(n.Checked) == c.Value
	case "visible":
		return strconv.FormatBool(n.Visible) == c.Value
	}
	return false
}

func (c Cond) matchString(v string) bool {
	switch c.Op {
	case OpContains:
		return c.Value != "" && strings.Contains(v, c.Value)
	case OpRegexp:
		return c.re.MatchString(v)
	default:
		return v == c.Value
	}
}

// FindAll returns all matching nodes under root, ignoring Index.
func (s Selector) FindAll(root *agent.Node) []*agent.Node {
	out := []*agent.Node{} // Encode no matches as an empty array.
	root.Walk(func(n *agent.Node) bool {
		if s.Match(n) {
			out = append(out, n)
		}
		return true
	})
	return out
}

// Find returns the matching node at Index.
func (s Selector) Find(root *agent.Node) *agent.Node {
	all := s.FindAll(root)
	if s.Index < len(all) {
		return all[s.Index]
	}
	return nil
}
