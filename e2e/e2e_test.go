//go:build e2e

// Package e2e checks input delivery on physical devices, simulators and emulators.
//
//	REIN_E2E_DEVICE=<serial> go test -tags e2e -v ./e2e
//
// Install the Android fixture or iOS HostApp before running the tests.
// The tests read touch reports from the UI hierarchy.
package e2e

import (
	"context"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/connect"
	"github.com/naru-jpn/rein/device"
	"github.com/naru-jpn/rein/ios"
)

type env struct {
	t      *testing.T
	h      *connect.Handle
	info   agent.Info
	status agent.Status
	app    string
}

func setup(t *testing.T) *env {
	t.Helper()
	serial := os.Getenv("REIN_E2E_DEVICE")
	if serial == "" {
		t.Skip("set REIN_E2E_DEVICE to run end-to-end tests")
	}
	ctx := context.Background()
	h, err := connect.Open(ctx, serial, connect.Options{Detach: true, Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, h: h}
	if e.info, err = h.Agent.Info(ctx); err != nil {
		t.Fatal(err)
	}
	if e.status, err = h.Agent.Status(ctx); err != nil {
		t.Fatal(err)
	}
	e.app = "io.rein.fixture"
	if e.info.Platform == agent.PlatformIOS {
		e.app = envOr("REIN_E2E_IOS_FIXTURE", "io.rein.agent.host")
	}
	if err := h.Agent.Launch(ctx, e.app); err != nil {
		t.Fatalf("launching the fixture app %s (is it installed?): %v", e.app, err)
	}
	e.waitStatus(func(s map[string]string) bool { return s["downs"] == "0" })
	return e
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func (e *env) at(fx, fy float64) agent.Point {
	return agent.Point{X: e.info.Screen.Width * fx, Y: e.info.Screen.Height * fy}
}

func (e *env) readStatus() (map[string]string, error) {
	n, err := e.h.Find(context.Background(), device.MustParseSelector("any*=touches="))
	if err != nil {
		return nil, err
	}
	text := n.Text
	if !strings.HasPrefix(text, "touches=") {
		text = n.Label
	}
	s := map[string]string{}
	for _, f := range strings.Fields(text) {
		if k, v, ok := strings.Cut(f, "="); ok {
			s[k] = v
		}
	}
	return s, nil
}

func (e *env) waitStatus(cond func(map[string]string) bool) map[string]string {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var last map[string]string
	for time.Now().Before(deadline) {
		s, err := e.readStatus()
		if err == nil {
			last = s
			if cond(s) {
				return s
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	e.t.Fatalf("status did not reach the expected state; last status: %v", last)
	return nil
}

func num(s map[string]string, k string) float64 {
	v, _ := strconv.ParseFloat(s[k], 64)
	return v
}

func point(s map[string]string, k string) (agent.Point, bool) {
	x, y, ok := strings.Cut(s[k], ",")
	if !ok {
		return agent.Point{}, false
	}
	px, err1 := strconv.ParseFloat(x, 64)
	py, err2 := strconv.ParseFloat(y, 64)
	return agent.Point{X: px, Y: py}, err1 == nil && err2 == nil
}

// Compare positions using a tolerance relative to screen width.
func (e *env) near(a, b agent.Point, tol float64) bool {
	return math.Hypot(a.X-b.X, a.Y-b.Y) <= e.info.Screen.Width*tol
}

func (e *env) requireGesture() {
	if !e.status.Has(agent.FeatureGesture) {
		e.t.Skip("the agent does not support /input/gesture on this device")
	}
}

func TestTwoFingersTogether(t *testing.T) {
	e := setup(t)
	e.requireGesture()
	a, b := e.at(0.3, 0.45), e.at(0.7, 0.45)
	err := e.h.Agent.Gesture(context.Background(), []agent.Pointer{
		{Path: []agent.TimedPoint{{X: a.X, Y: a.Y, T: 0}, {X: a.X, Y: a.Y + 100, T: 600}}},
		{Path: []agent.TimedPoint{{X: b.X, Y: b.Y, T: 0}, {X: b.X, Y: b.Y + 100, T: 600}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.waitStatus(func(s map[string]string) bool { return s["max"] == "2" && s["touches"] == "0" })
}

func TestStaggeredFingers(t *testing.T) {
	e := setup(t)
	e.requireGesture()
	hold, tap := e.at(0.3, 0.5), e.at(0.7, 0.4)
	// Tap with a second finger while the first stays down.
	err := e.h.Agent.Gesture(context.Background(), []agent.Pointer{
		{Path: []agent.TimedPoint{{X: hold.X, Y: hold.Y, T: 0}, {X: hold.X, Y: hold.Y, T: 1200}}},
		{Path: []agent.TimedPoint{{X: tap.X, Y: tap.Y, T: 400}, {X: tap.X, Y: tap.Y, T: 500}}},
	})
	if e.info.Platform == agent.PlatformIOS {
		// iOS rejects staggered touch-downs.
		if !agent.IsCode(err, agent.CodeUnsupported) {
			t.Fatalf("err = %v, want unsupported on iOS", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	s := e.waitStatus(func(s map[string]string) bool { return s["downs"] == "2" && s["touches"] == "0" })
	if s["max"] != "2" {
		t.Fatalf("max = %s, want 2 (the second finger should land while the first is held)", s["max"])
	}
	// The first finger lifts last.
	if up, ok := point(s, "up"); !ok || !e.near(up, hold, 0.05) {
		t.Fatalf("last lift at %v, want near %v", s["up"], hold)
	}
}

func TestFingersLiftAtDifferentTimes(t *testing.T) {
	e := setup(t)
	e.requireGesture()
	long, short := e.at(0.3, 0.5), e.at(0.7, 0.4)
	// Start together and lift the second finger first.
	err := e.h.Agent.Gesture(context.Background(), []agent.Pointer{
		{Path: []agent.TimedPoint{{X: long.X, Y: long.Y, T: 0}, {X: long.X, Y: long.Y, T: 1200}}},
		{Path: []agent.TimedPoint{{X: short.X, Y: short.Y, T: 0}, {X: short.X, Y: short.Y, T: 500}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := e.waitStatus(func(s map[string]string) bool { return s["downs"] == "2" && s["touches"] == "0" })
	if s["max"] != "2" {
		t.Fatalf("max = %s, want 2", s["max"])
	}
	if up, ok := point(s, "up"); !ok || !e.near(up, long, 0.05) {
		t.Fatalf("last lift at %v, want near %v", s["up"], long)
	}
}

func TestDelayedStart(t *testing.T) {
	e := setup(t)
	e.requireGesture()
	a, b := e.at(0.3, 0.45), e.at(0.7, 0.45)
	// Delay both touch-downs by 300 ms.
	err := e.h.Agent.Gesture(context.Background(), []agent.Pointer{
		{Path: []agent.TimedPoint{{X: a.X, Y: a.Y, T: 300}, {X: a.X, Y: a.Y + 80, T: 700}}},
		{Path: []agent.TimedPoint{{X: b.X, Y: b.Y, T: 300}, {X: b.X, Y: b.Y + 80, T: 700}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.waitStatus(func(s map[string]string) bool { return s["downs"] == "2" && s["max"] == "2" && s["touches"] == "0" })
}

func TestDragAlongPath(t *testing.T) {
	e := setup(t)
	e.requireGesture()
	p0, p1, p2 := e.at(0.2, 0.4), e.at(0.8, 0.4), e.at(0.8, 0.65)
	err := e.h.Agent.Gesture(context.Background(), []agent.Pointer{{Path: []agent.TimedPoint{
		{X: p0.X, Y: p0.Y, T: 0}, {X: p1.X, Y: p1.Y, T: 400}, {X: p2.X, Y: p2.Y, T: 800},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	s := e.waitStatus(func(s map[string]string) bool { return s["downs"] == "1" && s["touches"] == "0" })
	if up, ok := point(s, "up"); !ok || !e.near(up, p2, 0.05) {
		t.Fatalf("lifted at %v, want near %v", s["up"], p2)
	}
}

func TestPinchAtPoint(t *testing.T) {
	e := setup(t)
	center := e.at(0.35, 0.55)
	if err := e.h.Agent.Pinch(context.Background(), center, 2.0, 600*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	s := e.waitStatus(func(s map[string]string) bool { return num(s, "scale") > 1.3 })
	focus, ok := point(s, "focus")
	if !ok {
		t.Fatalf("no pinch focus in %v", s)
	}
	if e.status.Has(agent.FeatureGesture) {
		if !e.near(focus, center, 0.08) {
			t.Fatalf("pinch focus %v, want near %v", focus, center)
		}
	} else {
		// The public fallback pinches around the target element's center.
		// The iOS fixture exposes four quadrants, so accept the center
		// of the quadrant containing the requested point.
		w, h := e.info.Screen.Width/2, e.info.Screen.Height/2
		col, row := math.Floor(center.X/w), math.Floor(center.Y/h)
		quad := agent.Point{X: col*w + w/2, Y: row*h + h/2}
		if !e.near(focus, quad, 0.15) {
			t.Fatalf("pinch focus %v, want near the center %v of the element under %v", focus, quad, center)
		}
	}
}

func TestPinchIn(t *testing.T) {
	e := setup(t)
	if err := e.h.Agent.Pinch(context.Background(), e.at(0.5, 0.5), 0.5, 600*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	e.waitStatus(func(s map[string]string) bool { return num(s, "scale") > 0 && num(s, "scale") < 0.8 })
}

func TestBack(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if err := e.h.Tap(ctx, device.MustParseSelector("Next")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.h.WaitFor(ctx, device.MustParseSelector("detail-page")); err != nil {
		t.Fatal(err)
	}
	if err := e.h.Agent.PressKey(ctx, agent.KeyBack); err != nil {
		t.Fatal(err)
	}
	if err := e.h.WaitGone(ctx, device.MustParseSelector("detail-page")); err != nil {
		t.Fatal(err)
	}
}

func TestOpenURL(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if err := e.h.Agent.OpenURL(ctx, "reinfixture://detail", e.app); err != nil {
		t.Fatal(err)
	}
	if _, err := e.h.WaitFor(ctx, device.MustParseSelector("detail-page")); err != nil {
		t.Fatal(err)
	}
}

// Verify coordinate mapping in landscape.
func TestLandscape(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if err := e.h.Agent.SetOrientation(ctx, agent.LandscapeLeft); err != nil {
		t.Fatal(err)
	}
	defer e.h.Agent.SetOrientation(ctx, agent.Portrait)
	if o, err := e.h.Agent.Orientation(ctx); err != nil || o != agent.LandscapeLeft {
		t.Fatalf("orientation = %q, %v; want %q", o, err, agent.LandscapeLeft)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, err := e.h.Agent.Info(ctx)
		if err != nil {
			t.Fatal(err)
		}
		e.info = info
		if info.Screen.Width > info.Screen.Height {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("screen is %vx%v; want landscape", info.Screen.Width, info.Screen.Height)
		}
		time.Sleep(200 * time.Millisecond)
	}
	p := e.at(0.3, 0.6)
	if err := e.h.Agent.Tap(ctx, p); err != nil {
		t.Fatal(err)
	}
	s := e.waitStatus(func(s map[string]string) bool { return s["downs"] == "1" && s["touches"] == "0" })
	if up, ok := point(s, "up"); !ok || !e.near(up, p, 0.05) {
		t.Fatalf("tapped at %v, want near %v", s["up"], p)
	}
	if !e.status.Has(agent.FeatureGesture) {
		return
	}
	p0, p1 := e.at(0.6, 0.6), e.at(0.8, 0.3)
	err := e.h.Agent.Gesture(ctx, []agent.Pointer{{Path: []agent.TimedPoint{{X: p0.X, Y: p0.Y, T: 0}, {X: p1.X, Y: p1.Y, T: 300}}}})
	if err != nil {
		t.Fatal(err)
	}
	s = e.waitStatus(func(s map[string]string) bool { return s["downs"] == "2" && s["touches"] == "0" })
	if up, ok := point(s, "up"); !ok || !e.near(up, p1, 0.05) {
		t.Fatalf("lifted at %v, want near %v", s["up"], p1)
	}
}

func (e *env) openDetail() {
	e.t.Helper()
	ctx := context.Background()
	if err := e.h.Tap(ctx, device.MustParseSelector("Next")); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.h.WaitFor(ctx, device.MustParseSelector("detail-page")); err != nil {
		e.t.Fatal(err)
	}
}

// Exercise mixed scripts and emoji through repeated entry and deletion.
func TestTypeAndClear(t *testing.T) {
	e := setup(t)
	e.openDetail()
	ctx := context.Background()
	field := device.MustParseSelector("type~=TextField|EditText")
	const text = "Hello 世界 🌍 ひらがな カタカナ"
	for i := 0; i < 3; i++ { // Catch intermittent character loss on Japanese keyboards.
		if err := e.h.TypeInto(ctx, field, text); err != nil {
			t.Fatal(err)
		}
		if n, err := e.h.Find(ctx, field); err != nil || n.Text != text {
			t.Fatalf("field = %+v, %v; want text %q", n, err, text)
		}
		if err := e.h.Clear(ctx, field); err != nil {
			t.Fatal(err)
		}
		if n, err := e.h.Find(ctx, field); err != nil || (n.Text != "" && n.Text != "input") {
			t.Fatalf("field = %+v, %v; want empty", n, err)
		}
	}
}

// Verify that the iOS microphone alert appears in the hierarchy.
// Reset the permission on simulators if necessary.
func TestSystemAlert(t *testing.T) {
	e := setup(t)
	if e.info.Platform != agent.PlatformIOS {
		t.Skip("This test targets iOS permission dialogs. Android grants permissions during agent installation.")
	}
	e.openDetail()
	ctx := context.Background()
	if _, err := e.h.Find(ctx, device.MustParseSelector("text=mic=undetermined")); err != nil {
		if e.h.IOS != nil && e.h.IOS.Target.Kind == ios.Simulator {
			if err := e.h.IOS.ResetPrivacy(ctx, "microphone"); err != nil {
				t.Fatal(err)
			}
			if err := e.h.Agent.Launch(ctx, e.app); err != nil {
				t.Fatal(err)
			}
			e.openDetail()
		} else {
			t.Skip("the microphone permission is already decided; reset it to run this test")
		}
	}
	if err := e.h.Tap(ctx, device.MustParseSelector("Request mic")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.h.WaitFor(ctx, device.MustParseSelector("type=Alert")); err != nil {
		t.Fatal(err)
	}
	if err := e.h.Tap(ctx, device.MustParseSelector("type=Button,text~=^(Don’t Allow|許可しない)$")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.h.WaitFor(ctx, device.MustParseSelector("text=mic=denied")); err != nil {
		t.Fatal(err)
	}
}

func TestObservationMetadata(t *testing.T) {
	e := setup(t)
	defer e.h.Close()
	ctx := context.Background()
	supported := e.status.Has(agent.FeatureFreshTree)
	obs, err := e.h.ObserveWithOptions(ctx, device.ObserveOptions{
		IncludeHierarchy: true, Fresh: supported,
	})
	if err != nil {
		t.Fatal(err)
	}
	if obs.Hierarchy == nil || len(obs.Elements) == 0 || len(obs.Screenshot) == 0 {
		t.Fatal("missing observation data")
	}
	for i, el := range obs.Elements {
		n := obs.Source(i)
		if n == nil || n.Frame != el.Frame || n.Type != el.Type {
			t.Fatalf("invalid source at %d", i)
		}
	}
	if !supported {
		if _, err := e.h.ElementsWithOptions(ctx, device.ElementOptions{Fresh: true}); !agent.IsCode(err, agent.CodeUnsupported) {
			t.Fatalf("expected unsupported, got %v", err)
		}
	}
	if e.info.Platform == agent.PlatformAndroid {
		if !e.status.Has(agent.FeatureDrawingOrder) || !e.status.Has(agent.FeatureWindowLayer) {
			t.Fatal("missing Android capabilities")
		}
		if obs.Source(0).DrawingOrder == nil {
			t.Fatal("missing Android drawing order")
		}
	}
}
