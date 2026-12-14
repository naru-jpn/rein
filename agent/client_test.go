package agent

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/naru-jpn/rein/internal/testpipe"
)

func TestClientEndpointsAndOptions(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	dial, _ := testpipe.ServeHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.RequestURI()
		gotBody = nil
		if r.ContentLength > 0 {
			json.NewDecoder(r.Body).Decode(&gotBody)
		}
		switch r.URL.Path {
		case "/status":
			w.Write([]byte(`{"ready":true,"platform":"ios","agentVersion":"` + Version + `","features":["gesture"],"currentApp":"com.example.app"}`))
		case "/tree":
			w.Write([]byte(`{"type":"Application","enabled":true,"visible":true,"frame":{"x":0,"y":0,"width":390,"height":844}}`))
		case "/screenshot":
			w.Write([]byte("PNGDATA"))
		case "/input/tap":
			w.Write([]byte(`{}`))
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{"error":{"code":"not_found","message":"unknown"}}`))
		}
	}))
	base := NewClient(dial)
	c := base.WithApp("com.example.explicit")
	if base.AppID() != "" || c.AppID() != "com.example.explicit" {
		t.Fatalf("WithApp mutated base: base=%q c=%q", base.AppID(), c.AppID())
	}

	st, err := c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.Ready || !st.Has(FeatureGesture) || st.CurrentApp != "com.example.app" {
		t.Fatalf("unexpected status: %+v", st)
	}

	if _, err := c.TreeWithOptions(context.Background(), TreeOptions{VisibleOnly: true}); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/tree?app=com.example.explicit&visible=1" {
		t.Errorf("tree URI = %q", gotPath)
	}

	png, err := c.ScreenshotWithOptions(context.Background(), ScreenshotOptions{
		Region: Rect{X: 10, Y: 20, Width: 100, Height: 50},
		Scale:  0.5,
	})
	if err != nil || string(png) != "PNGDATA" {
		t.Fatalf("screenshot = %q, %v", png, err)
	}
	if gotPath != "/screenshot?h=50&scale=0.5000&w=100&x=10&y=20" {
		t.Errorf("screenshot URI = %q", gotPath)
	}

	if err := c.Tap(context.Background(), Point{X: 12, Y: 34}); err != nil {
		t.Fatal(err)
	}
	if gotBody["appId"] != "com.example.explicit" || gotBody["x"] != float64(12) {
		t.Errorf("tap body = %+v", gotBody)
	}

	err = c.Activate(context.Background(), "com.example")
	if !IsCode(err, CodeNotFound) || IsConnError(err) {
		t.Errorf("404 should be agent.Error(not_found), not ConnError: %v", err)
	}
}

func TestWaitReadyAndConnError(t *testing.T) {
	var attempts atomic.Int32
	dial, stop := testpipe.ServeHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) < 3 {
			w.Write([]byte(`{"ready":false}`))
			return
		}
		w.Write([]byte(`{"ready":true,"platform":"android","agentVersion":"` + Version + `"}`))
	}))
	c := NewClient(dial)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	st, err := c.WaitReady(ctx, 5*time.Millisecond)
	if err != nil || !st.Ready {
		t.Fatalf("WaitReady = %+v, %v", st, err)
	}

	// A stopped agent causes a transport error.
	stop()
	err = c.Tap(context.Background(), Point{X: 1, Y: 2})
	if !IsConnError(err) {
		t.Fatalf("expected IsConnError=true after stop, got %v", err)
	}

	// Caller cancellation must not invalidate a shared connection.
	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	cCancel := NewClient(func(ctx context.Context) (net.Conn, error) { return nil, ctx.Err() })
	if err := cCancel.Tap(canceledCtx, Point{}); IsConnError(err) {
		t.Fatalf("canceled context should not be treated as ConnError: %v", err)
	}
}
