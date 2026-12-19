package ios

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/internal/testpipe"
)

func TestXcodebuildFindFrom(t *testing.T) {
	repoRoot := t.TempDir()
	prods := filepath.Join(repoRoot, "agents", "ios", "build", "Build", "Products")
	if err := os.MkdirAll(prods, 0o755); err != nil {
		t.Fatal(err)
	}
	short := filepath.Join(prods, "ReinAgent_iphonesimulator18.0-arm64.xctestrun")
	long := filepath.Join(prods, "ReinAgent_iphonesimulator18.0-arm64-x86_64.xctestrun")
	for _, p := range []string{long, short} {
		if err := os.WriteFile(p, []byte("plist"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	outside := t.TempDir()
	binDir := filepath.Join(repoRoot, "bin")

	x := Xcodebuild{}
	// Prefer the shortest run file near the executable.
	got, err := x.findFrom(Simulator, "", outside, binDir)
	if err != nil || got != short {
		t.Fatalf("got %q, %v; want %q", got, err, short)
	}
	if _, err := x.findFrom(RealDevice, "", outside, binDir); err == nil {
		t.Fatal("expected missing iphoneos xctestrun error")
	}
}

type mockLauncher struct {
	mu       sync.Mutex
	launches int
	stops    int
	closed   int
	onLaunch func()
	onStop   func()
}

func (m *mockLauncher) Launch(ctx context.Context, t Target, port int) (func() error, error) {
	m.mu.Lock()
	m.launches++
	fn := m.onLaunch
	m.mu.Unlock()
	if fn != nil {
		fn()
	}
	return func() error {
		m.mu.Lock()
		m.closed++
		m.mu.Unlock()
		return nil
	}, nil
}

func (m *mockLauncher) Stop(ctx context.Context, t Target) error {
	m.mu.Lock()
	m.stops++
	fn := m.onStop
	m.mu.Unlock()
	if fn != nil {
		fn()
	}
	return nil
}

func TestConnectRestartsMismatchedVersion(t *testing.T) {
	var mu sync.Mutex
	running := true
	ver := "0.1.0" // Simulate an older agent.

	srvDial, _ := testpipe.ServeHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		v := ver
		mu.Unlock()
		w.Write([]byte(`{"ready":true,"platform":"ios","agentVersion":"` + v + `","simulatorUDID":"SIM-1"}`))
	}))
	dial := func(ctx context.Context) (net.Conn, error) {
		mu.Lock()
		ok := running
		mu.Unlock()
		if !ok {
			return nil, context.DeadlineExceeded
		}
		return srvDial(ctx)
	}

	launcher := &mockLauncher{
		onStop: func() {
			mu.Lock()
			running = false
			mu.Unlock()
		},
		onLaunch: func() {
			mu.Lock()
			ver = agent.Version
			running = true
			mu.Unlock()
		},
	}

	var logs []string
	target := Target{UDID: "SIM-1", Kind: Simulator, Name: "iPhone"}
	dev, err := Connect(context.Background(), target, Options{
		Dial:         dial,
		Launcher:     launcher,
		StartTimeout: 2 * time.Second,
		Logf:         func(format string, args ...any) { logs = append(logs, format) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if launcher.stops != 1 || launcher.launches != 1 {
		t.Fatalf("stops=%d launches=%d, want 1 and 1", launcher.stops, launcher.launches)
	}
	if len(logs) < 2 {
		t.Fatalf("expected progress logs for stop and start, got %v", logs)
	}
	dev.Close()
	if launcher.closed != 1 {
		t.Fatalf("closed=%d, want 1", launcher.closed)
	}
}

func TestConnectDetectsSimulatorPortCollision(t *testing.T) {
	dial, _ := testpipe.ServeHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ready":true,"platform":"ios","agentVersion":"` + agent.Version + `","simulatorUDID":"OTHER-SIM"}`))
	}))
	target := Target{UDID: "MY-SIM", Kind: Simulator}
	_, err := Connect(context.Background(), target, Options{Dial: dial, Launcher: &mockLauncher{}})
	if err == nil || !strings.Contains(err.Error(), "OTHER-SIM") {
		t.Fatalf("expected simulator port collision error, got %v", err)
	}
}

type failingWatchedLauncher struct {
	mockLauncher
	exitErr error
}

func (f *failingWatchedLauncher) launchWatched(ctx context.Context, t Target, port int) (func() error, <-chan error, error) {
	stop, err := f.Launch(ctx, t, port)
	if err != nil {
		return nil, nil, err
	}
	ch := make(chan error, 1)
	go func() {
		time.Sleep(30 * time.Millisecond)
		ch <- f.exitErr
		close(ch)
	}()
	return stop, ch, nil
}

func TestConnectFailsFastWhenLauncherExitsPrematurely(t *testing.T) {
	dial := func(ctx context.Context) (net.Conn, error) {
		return nil, errors.New("connection refused")
	}
	launcher := &failingWatchedLauncher{exitErr: errors.New("exit status 65")}
	start := time.Now()
	_, err := Connect(context.Background(), Target{UDID: "DEV-FAIL", Kind: RealDevice}, Options{
		Dial:         dial,
		Launcher:     launcher,
		StartTimeout: 30 * time.Second,
	})
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "launcher exited before agent became ready") {
		t.Fatalf("expected premature exit error, got %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("Connect took %s; expected fast failure when launcher exits", elapsed)
	}
}

func TestDestinationMissing(t *testing.T) {
	x := Xcodebuild{LogPath: filepath.Join(t.TempDir(), "launch.log")}
	for msg, want := range map[string]bool{
		"xcodebuild: error: Unable to find a destination matching the provided destination specifier:": true,
		"xcodebuild: error: Signing failed": false,
		"":                                  false,
	} {
		if err := os.WriteFile(x.LogPath, []byte(msg), 0600); err != nil {
			t.Fatal(err)
		}
		if x.destinationMissing("phone") != want {
			t.Errorf("unexpected retry for %q", msg)
		}
	}
}
