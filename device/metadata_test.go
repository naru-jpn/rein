package device

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/naru-jpn/rein/agent"
)

func TestHierarchySourceSurvivesPruning(t *testing.T) {
	caption := node("Label", RoleText, 5, 5, 20, 10)
	caption.Text = "Continue"
	control := node("Button", RoleTap, 0, 0, 100, 50, caption)
	duplicate := node("Button", RoleTap, 0, 0, 100, 50)
	duplicate.Text = caption.Text
	wrapper := node("Wrapper", RoleTap, 0, 0, 130, 60, control, duplicate)
	other := node("Button", RoleTap, 0, 70, 100, 50)
	other.Text = "Back"
	root := node("Root", "", 0, 0, 400, 900, wrapper, other)
	obs := Observation{Hierarchy: root, Elements: summarize(root, screen, true)}
	if len(obs.Elements) != 2 || obs.Source(0) != control || obs.Source(1) != other {
		t.Fatalf("incorrect source mapping: %+v", obs.Elements)
	}
	if obs.Elements[0].Text != "Continue" || !reflect.DeepEqual(*obs.Elements[0].NodePath, []int{0, 0}) {
		t.Fatal("folded label or parent path lost")
	}
	for i := range obs.Elements {
		obs.Elements[i].NodePath = nil
	}
	if !reflect.DeepEqual(obs.Elements, Elements(root, screen)) || obs.Source(0) != nil {
		t.Fatal("summary changed")
	}
}

func TestRootPathAndInvalidOffsets(t *testing.T) {
	root := node("Button", RoleTap, 0, 0, 100, 50)
	obs := Observation{Hierarchy: root, Elements: summarize(root, screen, true)}
	path, err := json.Marshal(obs.Elements[0].NodePath)
	if err != nil || string(path) != "[]" || obs.Source(0) != root || obs.Source(-1) != nil || obs.Source(1) != nil {
		t.Fatal("root path must be []")
	}
	for _, invalid := range [][]int{{-1}, {0}, {2, 3}} {
		obs.Elements[0].NodePath = &invalid
		if obs.Source(0) != nil {
			t.Fatal("accepted invalid offset")
		}
	}
	obs.Hierarchy = nil
	if obs.Source(0) != nil {
		t.Fatal("missing hierarchy")
	}
}

func TestVisibleProjection(t *testing.T) {
	leaf := &agent.Node{Visible: true}
	ancestor := &agent.Node{Children: []*agent.Node{{}, leaf}}
	root := &agent.Node{Children: []*agent.Node{{}, ancestor, {}}}
	retainVisible(root)
	if len(root.Children) != 1 || root.Children[0] != ancestor || len(ancestor.Children) != 1 || ancestor.Children[0] != leaf {
		t.Fatal("lost ancestry or retained hidden leaves")
	}
}

// Measure path construction and wire size separately from device I/O and image encoding.
func BenchmarkObservationMetadata(b *testing.B) {
	root := node("Root", "", 0, 0, 400, 900)
	for i := 0; i < 20; i++ {
		row := node("Row", "", 0, float64(40*i), 400, 40)
		for j := 0; j < 10; j++ {
			button := node("Button", RoleTap, float64(35*j), float64(40*i), 30, 30)
			button.ID = fmt.Sprintf("item-%d-%d", i, j)
			row.Children = append(row.Children, button)
		}
		root.Children = append(root.Children, row)
	}
	for _, paths := range []bool{false, true} {
		b.Run(fmt.Sprintf("hierarchy=%t", paths), func(b *testing.B) {
			var obs Observation
			if paths {
				obs.Hierarchy = root
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				obs.Elements = summarize(root, screen, paths)
			}
			b.StopTimer()
			if len(obs.Elements) != 200 {
				b.Fatal(len(obs.Elements))
			}
			raw, err := json.Marshal(obs)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportMetric(float64(len(raw)), "bytes/response")
		})
	}
}
