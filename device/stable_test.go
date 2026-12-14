package device

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/naru-jpn/rein/agent"
)

func TestWaitStableWaitsForTreeToStopChanging(t *testing.T) {
	d, f := newFake(t, func(call int) *agent.Node {
		b := button("OK")
		b.Frame.Y = float64(min(call, 5) * 10)
		return &agent.Node{Type: "Application", Children: []*agent.Node{b}}
	})
	root, err := d.WaitStable(context.Background(), Stable{Quiet: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if y := root.Children[0].Frame.Y; y != 50 {
		t.Errorf("returned tree at y=%v, want the settled one (50)", y)
	}
	if n := f.calls.Load(); n < 6 {
		t.Errorf("tree fetched %d times, want at least 6", n)
	}
}

func TestWaitStableIgnore(t *testing.T) {
	d, _ := newFake(t, func(call int) *agent.Node {
		timer := &agent.Node{Type: "StaticText", Text: fmt.Sprintf("00:%02d", call), Visible: true}
		return &agent.Node{Type: "Application", Children: []*agent.Node{button("OK"), timer}}
	})
	d.Timeout = 300 * time.Millisecond
	root, err := d.WaitStable(context.Background(), Stable{Quiet: 50 * time.Millisecond})
	if !errors.Is(err, ErrNotStable) || root == nil {
		t.Fatalf("got (%v, %v), want the last tree and ErrNotStable", root, err)
	}
	opts := Stable{Quiet: 50 * time.Millisecond, Ignore: []Selector{MustParseSelector(`text~=^\d+:\d\d$`)}}
	if _, err := d.WaitStable(context.Background(), opts); err != nil {
		t.Fatalf("with ignore: %v", err)
	}
}

func TestSettle(t *testing.T) {
	d, f := newFake(t, func(call int) *agent.Node {
		return &agent.Node{
			Type:     "Application",
			Frame:    agent.Rect{Width: 400, Height: 900},
			Children: []*agent.Node{button("OK")},
		}
	})
	snap, err := d.Settle(context.Background(), ViewElements, Stable{Quiet: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Stable || len(snap.Elements) != 1 || snap.Elements[0].Selector != `text="OK"` {
		t.Errorf("got %+v", snap)
	}
	if n := f.infoCalls.Load(); n != 0 {
		t.Errorf("infoCalls = %d, want 0 when root has screen frame", n)
	}

	d2, f2 := newFake(t, func(call int) *agent.Node {
		return &agent.Node{Type: "hierarchy", Children: []*agent.Node{button("OK")}}
	})
	if _, err := d2.Elements(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := f2.infoCalls.Load(); n != 1 {
		t.Errorf("infoCalls = %d, want 1 when root frame is empty", n)
	}
}
