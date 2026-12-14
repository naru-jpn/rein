package device

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/internal/testpipe"
)

func TestChanged(t *testing.T) {
	fill := func(c color.Gray, n int) *image.Gray {
		img := image.NewGray(image.Rect(0, 0, 100, 100))
		for i := range img.Pix {
			img.Pix[i] = 0
		}
		for i := 0; i < n; i++ {
			img.Pix[i] = c.Y
		}
		return img
	}
	base := fill(color.Gray{}, 0)
	cases := []struct {
		name string
		b    image.Image
		want bool
	}{
		{"same", fill(color.Gray{}, 0), false},
		{"small noise", fill(color.Gray{Y: 10}, 10000), false}, // Below the color threshold.
		{"few pixels", fill(color.Gray{Y: 255}, 30), false},    // Below one percent.
		{"large change", fill(color.Gray{Y: 255}, 3000), true},
	}
	for _, c := range cases {
		if got := changed(base, c.b); got != c.want {
			t.Errorf("%s: changed = %v, want %v", c.name, got, c.want)
		}
	}
}

func makeSolidPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestScreenshotOptions(t *testing.T) {
	d, f := newFake(t, func(call int) *agent.Node {
		return &agent.Node{
			Type: "Application", Visible: true, Enabled: true,
			Frame: agent.Rect{Width: 400, Height: 900},
			Children: []*agent.Node{
				{
					Type: "WebView", Role: agent.RoleScroll, ID: "game_view",
					Visible: true, Enabled: true,
					Frame: agent.Rect{X: 10, Y: 100, Width: 380, Height: 600},
				},
			},
		}
	})

	// Plain capture should bypass /info.
	if _, err := d.Screenshot(context.Background(), ScreenshotOptions{}); err != nil {
		t.Fatalf("Screenshot(empty): %v", err)
	}
	if f.infoCalls.Load() != 0 {
		t.Errorf("infoCalls = %d, want 0 for plain screenshot", f.infoCalls.Load())
	}

	// Logical pixels on a 3x display.
	if _, err := d.Screenshot(context.Background(), ScreenshotOptions{Logical: true}); err != nil {
		t.Fatalf("Screenshot(Logical): %v", err)
	}
	f.mu.Lock()
	q := f.shotQueries[len(f.shotQueries)-1]
	f.mu.Unlock()
	if got := q.Get("scale"); got != "0.3333" {
		t.Errorf("Logical scale query = %q, want 0.3333", got)
	}

	sel, err := ParseSelector("id=game_view")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Screenshot(context.Background(), ScreenshotOptions{Selector: &sel, Scale: 0.5}); err != nil {
		t.Fatalf("Screenshot(Selector): %v", err)
	}
	f.mu.Lock()
	q = f.shotQueries[len(f.shotQueries)-1]
	f.mu.Unlock()
	if q.Get("x") != "10" || q.Get("y") != "100" || q.Get("w") != "380" || q.Get("h") != "600" || q.Get("scale") != "0.5000" {
		t.Errorf("Selector query = %v, want x=10 y=100 w=380 h=600 scale=0.5000", q)
	}

	if _, err := d.Screenshot(context.Background(), ScreenshotOptions{Scale: 1.5}); err == nil {
		t.Error("expected error for scale > 1")
	}
	if _, err := d.Screenshot(context.Background(), ScreenshotOptions{
		Region:   agent.Rect{Width: 100, Height: 100},
		Selector: &sel,
	}); err == nil {
		t.Error("expected error for region + selector")
	}
	if _, err := d.Screenshot(context.Background(), ScreenshotOptions{
		Region: agent.Rect{X: 1000, Y: 1000, Width: 50, Height: 50},
	}); err == nil {
		t.Error("expected error for region outside screen")
	}
}

func TestScreenshotAnnotateAndGrid(t *testing.T) {
	blackPNG := makeSolidPNG(t, 400, 400, color.RGBA{R: 0, G: 0, B: 0, A: 255})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/info":
			w.Write([]byte(`{"platform":"ios","screen":{"width":400,"height":400,"scale":2}}`))
		case "/screenshot":
			w.Header().Set("Content-Type", "image/png")
			w.Write(blackPNG)
		case "/tree":
			w.Write([]byte(`{"type":"Application","visible":true,"enabled":true,"frame":{"x":0,"y":0,"width":400,"height":400},"children":[{"type":"Button","role":"tap","text":"OK","visible":true,"enabled":true,"frame":{"x":50,"y":60,"width":100,"height":40}}]}`))
		}
	})
	dial, _ := testpipe.ServeHTTP(t, handler)
	d := New("fake", agent.NewClient(dial), nil)

	out, err := d.Screenshot(context.Background(), ScreenshotOptions{
		Logical:  true,
		Annotate: true,
		Grid:     true,
		GridStep: 100,
	})
	if err != nil {
		t.Fatalf("Screenshot(Annotate+Grid): %v", err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("png.Decode: %v", err)
	}
	r, g, _, _ := img.At(100, 60).RGBA()
	if r>>8 < 180 || g>>8 > 100 {
		t.Errorf("button border pixel (100,60) = (%d,%d), want red-ish border", r>>8, g>>8)
	}
	_, gg, bb, _ := img.At(200, 250).RGBA()
	if gg>>8 < 80 || bb>>8 < 80 {
		t.Errorf("grid line pixel (200,250) = (g=%d,b=%d), want cyan-ish grid line", gg>>8, bb>>8)
	}
	rr, gg2, bb2, _ := img.At(350, 350).RGBA()
	if rr != 0 || gg2 != 0 || bb2 != 0 {
		t.Errorf("untouched pixel (350,350) = (%d,%d,%d), want black", rr>>8, gg2>>8, bb2>>8)
	}
}

func TestWaitVisualStable(t *testing.T) {
	t.Run("settles after initial changes", func(t *testing.T) {
		var calls atomic.Int32
		var mu sync.Mutex
		var queries []url.Values
		frames := [][]byte{
			makeSolidPNG(t, 40, 40, color.RGBA{R: 0, G: 0, B: 0, A: 255}),
			makeSolidPNG(t, 40, 40, color.RGBA{R: 250, G: 250, B: 250, A: 255}),
			makeSolidPNG(t, 40, 40, color.RGBA{R: 120, G: 120, B: 120, A: 255}),
		}
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/info":
				w.Write([]byte(`{"platform":"ios","screen":{"width":400,"height":900,"scale":3}}`))
			case "/screenshot":
				mu.Lock()
				queries = append(queries, r.URL.Query())
				mu.Unlock()
				idx := int(calls.Add(1)) - 1
				if idx >= len(frames) {
					idx = len(frames) - 1 // Freeze after three frames.
				}
				w.Header().Set("Content-Type", "image/png")
				w.Write(frames[idx])
			}
		})
		dial, _ := testpipe.ServeHTTP(t, handler)
		d := New("fake", agent.NewClient(dial), nil)
		d.Timeout = 2 * time.Second
		d.PollInterval = 10 * time.Millisecond

		if err := d.WaitVisualStable(context.Background(), agent.Rect{X: 10, Y: 20, Width: 100, Height: 100}, 40*time.Millisecond); err != nil {
			t.Fatalf("WaitVisualStable: %v", err)
		}
		if calls.Load() < 4 {
			t.Errorf("calls = %d, expected at least 4 captures", calls.Load())
		}
		mu.Lock()
		defer mu.Unlock()
		if len(queries) == 0 || queries[0].Get("x") != "10" || queries[0].Get("scale") != "0.3333" {
			t.Errorf("unexpected screenshot query: %v", queries)
		}
	})

	t.Run("times out when continuously changing", func(t *testing.T) {
		var calls atomic.Int32
		black := makeSolidPNG(t, 40, 40, color.RGBA{R: 0, G: 0, B: 0, A: 255})
		white := makeSolidPNG(t, 40, 40, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/info":
				w.Write([]byte(`{"platform":"android","screen":{"width":1080,"height":2400,"scale":1}}`))
			case "/screenshot":
				w.Header().Set("Content-Type", "image/png")
				if calls.Add(1)%2 == 0 {
					w.Write(white)
				} else {
					w.Write(black)
				}
			}
		})
		dial, _ := testpipe.ServeHTTP(t, handler)
		d := New("fake", agent.NewClient(dial), nil)
		d.Timeout = 80 * time.Millisecond
		d.PollInterval = 10 * time.Millisecond

		err := d.WaitVisualStable(context.Background(), agent.Rect{}, 50*time.Millisecond)
		if !errors.Is(err, ErrNotStable) {
			t.Fatalf("err = %v, want ErrNotStable", err)
		}
	})
}
