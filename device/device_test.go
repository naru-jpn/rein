package device

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/internal/testpipe"
)

// Simulate successive hierarchy snapshots and record taps.
type fakeAgent struct {
	calls atomic.Int32
	tree  func(call int) *agent.Node
	mu    sync.Mutex
	taps  []agent.Point
	// Reject text entry before this request count.
	textOKAfter int32
	texts       atomic.Int32
	swipes      []map[string]float64
	treeQueries []url.Values
	shotQueries []url.Values
	shots       atomic.Int32
	infoCalls   atomic.Int32
}

func (f *fakeAgent) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/tree":
		f.mu.Lock()
		f.treeQueries = append(f.treeQueries, r.URL.Query())
		f.mu.Unlock()
		json.NewEncoder(w).Encode(f.tree(int(f.calls.Add(1))))
	case "/info":
		f.infoCalls.Add(1)
		w.Write([]byte(`{"platform":"ios","screen":{"width":400,"height":900,"scale":3}}`))
	case "/screenshot":
		f.mu.Lock()
		f.shotQueries = append(f.shotQueries, r.URL.Query())
		f.mu.Unlock()
		n := f.shots.Add(1)
		img := image.NewRGBA(image.Rect(0, 0, 40, 40))
		if n >= 2 {
			for y := 0; y < 40; y++ {
				for x := 0; x < 40; x++ {
					img.Set(x, y, color.RGBA{R: 250, G: 250, B: 250, A: 255})
				}
			}
		}
		var buf bytes.Buffer
		png.Encode(&buf, img)
		w.Header().Set("Content-Type", "image/png")
		w.Write(buf.Bytes())
	case "/input/tap":
		var p agent.Point
		json.NewDecoder(r.Body).Decode(&p)
		f.mu.Lock()
		f.taps = append(f.taps, p)
		f.mu.Unlock()
		w.Write([]byte("{}"))
	case "/input/swipe":
		var b map[string]float64
		json.NewDecoder(r.Body).Decode(&b)
		f.mu.Lock()
		f.swipes = append(f.swipes, b)
		f.mu.Unlock()
		w.Write([]byte("{}"))
	case "/input/text":
		if n := f.texts.Add(1); f.textOKAfter > 0 && n >= f.textOKAfter {
			w.Write([]byte("{}"))
			return
		}
		w.WriteHeader(400)
		w.Write([]byte(`{"error":{"code":"bad_request","message":"no focused input field"}}`))
	default:
		w.WriteHeader(404)
		w.Write([]byte(`{"error":{"code":"not_found","message":"no route"}}`))
	}
}

func newFake(t *testing.T, tree func(call int) *agent.Node) (*Device, *fakeAgent) {
	f := &fakeAgent{tree: tree}
	dial, _ := testpipe.ServeHTTP(t, f)
	d := New("fake", agent.NewClient(dial), nil)
	d.Timeout, d.PollInterval = 2*time.Second, 10*time.Millisecond
	return d, f
}

func button(text string) *agent.Node {
	return &agent.Node{Type: "Button", Role: agent.RoleTap, Text: text, Visible: true, Enabled: true,
		Frame: agent.Rect{X: 10, Y: 20, Width: 100, Height: 40}}
}

func TestTapWaitsForElement(t *testing.T) {
	d, f := newFake(t, func(call int) *agent.Node {
		root := &agent.Node{Type: "Application"}
		if call >= 3 {
			root.Children = []*agent.Node{button("OK")}
		}
		return root
	})
	if err := d.Tap(context.Background(), MustParseSelector("text=OK")); err != nil {
		t.Fatal(err)
	}
	if len(f.taps) != 1 || f.taps[0] != (agent.Point{X: 60, Y: 40}) {
		t.Fatalf("taps = %v, want one tap at the center (60, 40)", f.taps)
	}
	if got := f.treeQueries[0].Get("visible"); got != "1" {
		t.Errorf("visible query = %q, want 1", got)
	}
}

func TestFindRequestsFullTreeWhenVisibleAny(t *testing.T) {
	d, f := newFake(t, func(int) *agent.Node {
		hidden := button("Hidden")
		hidden.Visible = false
		return &agent.Node{Type: "Application", Children: []*agent.Node{hidden}}
	})
	if _, err := d.Find(context.Background(), MustParseSelector("text=Hidden,visible=any")); err != nil {
		t.Fatal(err)
	}
	if got := f.treeQueries[0].Get("visible"); got != "" {
		t.Errorf("visible=any should fetch full tree, got visible=%q", got)
	}
}

func TestWaitForTimeout(t *testing.T) {
	d, _ := newFake(t, func(int) *agent.Node { return &agent.Node{Type: "Application"} })
	d.Timeout = 50 * time.Millisecond
	_, err := d.WaitFor(context.Background(), MustParseSelector("text=missing"))
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestWaitGone(t *testing.T) {
	d, _ := newFake(t, func(call int) *agent.Node {
		root := &agent.Node{Type: "Application"}
		if call < 3 {
			root.Children = []*agent.Node{button("Loading")}
		}
		return root
	})
	if err := d.WaitGone(context.Background(), MustParseSelector("text=Loading")); err != nil {
		t.Fatal(err)
	}
}

func TestAgentErrorIsDecoded(t *testing.T) {
	d, _ := newFake(t, func(int) *agent.Node { return &agent.Node{} })
	err := d.Agent.TypeText(context.Background(), "x")
	var ae *agent.Error
	if !errors.As(err, &ae) || ae.Code != agent.CodeBadRequest || ae.Status != 400 {
		t.Fatalf("err = %#v, want agent bad_request", err)
	}
	if _, err := d.Agent.Orientation(context.Background()); err == nil || !strings.Contains(err.Error(), "not_found") {
		t.Fatalf("err = %v, want not_found", err)
	}
}

func TestTypeIntoRetriesUntilFocused(t *testing.T) {
	d, f := newFake(t, func(int) *agent.Node {
		return &agent.Node{Type: "Application", Children: []*agent.Node{button("Search")}}
	})
	f.textOKAfter = 3 // Simulate delayed keyboard focus.
	if err := d.TypeInto(context.Background(), MustParseSelector("text=Search"), "hello"); err != nil {
		t.Fatal(err)
	}
	if got := f.texts.Load(); got != 3 {
		t.Fatalf("text attempts = %d, want 3", got)
	}
}

func TestScrollToInContainer(t *testing.T) {
	// Swipes move rows by 60 units within a 100-unit viewport.
	var f *fakeAgent
	d, f := newFake(t, func(int) *agent.Node {
		f.mu.Lock()
		y := 260 - 60*float64(len(f.swipes))
		f.mu.Unlock()
		item := &agent.Node{Type: "Button", Role: agent.RoleTap, Text: "target", Visible: true,
			Frame: agent.Rect{X: 0, Y: y, Width: 200, Height: 20}}
		list := &agent.Node{Type: "ScrollView", Role: agent.RoleScroll, Visible: true,
			Frame: agent.Rect{X: 0, Y: 100, Width: 200, Height: 100}, Children: []*agent.Node{item}}
		return &agent.Node{Type: "Application", Children: []*agent.Node{list}}
	})
	opts, err := ParseScroll(Down, 5, "type=ScrollView")
	if err != nil {
		t.Fatal(err)
	}
	n, err := d.ScrollTo(context.Background(), MustParseSelector("text=target"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.swipes) != 2 || n.Frame.Y != 140 {
		t.Fatalf("swipes = %v, item y = %v; want 2 swipes and y = 140", f.swipes, n.Frame.Y)
	}
	if s := f.swipes[0]; s["fromY"] != 175 || s["toY"] != 125 || s["fromX"] != 100 {
		t.Fatalf("swipe = %v; want from (100, 175) to (100, 125) inside the list", s)
	}
	if _, err := ParseScroll("diagonal", 1, ""); err == nil {
		t.Error("expected bad direction error")
	}
}

func TestWaitChangeSelectorPassesCroppedScaledQuery(t *testing.T) {
	d, f := newFake(t, func(int) *agent.Node {
		return &agent.Node{Type: "Application", Children: []*agent.Node{button("Video")}}
	})
	if err := d.WaitChangeSelector(context.Background(), MustParseSelector("text=Video")); err != nil {
		t.Fatal(err)
	}
	if len(f.shotQueries) < 2 {
		t.Fatalf("screenshots = %d, want at least 2", len(f.shotQueries))
	}
	q := f.shotQueries[0]
	if q.Get("x") != "10" || q.Get("y") != "20" || q.Get("w") != "100" || q.Get("h") != "40" || q.Get("scale") != "0.3333" {
		t.Errorf("unexpected screenshot query: %v", q)
	}
	if err := d.WaitChange(context.Background(), agent.Rect{X: 500, Y: 1000, Width: 50, Height: 50}); err == nil {
		t.Error("expected outside-screen error")
	}
}
