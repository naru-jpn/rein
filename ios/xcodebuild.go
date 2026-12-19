package ios

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/naru-jpn/rein/internal/assets"
	"github.com/naru-jpn/rein/internal/setup"
)

// Xcodebuild launches a prepared agent using test-without-building.
// Physical devices require a signed build. See docs/setup.md.
type Xcodebuild struct {
	// XCTestRun overrides REIN_IOS_XCTESTRUN and cached or local agent builds.
	XCTestRun string
	// LogPath overrides the per-device xcodebuild log path.
	LogPath string
}

// Launch starts xcodebuild and returns a function that stops it.
func (x Xcodebuild) Launch(ctx context.Context, t Target, port int) (func() error, error) {
	stop, _, err := x.launchWatched(ctx, t, port)
	return stop, err
}

// Report early process exit while waiting for readiness.
func (x Xcodebuild) launchWatched(ctx context.Context, t Target, port int) (func() error, <-chan error, error) {
	xctestrun, err := x.AgentPath(ctx, t.Kind)
	if err != nil {
		return nil, nil, err
	}
	cmd := setup.AppleTool(context.Background(), "xcodebuild", "test-without-building",
		"-xctestrun", xctestrun, "-destination", "id="+t.UDID)
	// Xcode strips TEST_RUNNER_ before passing the variable to the runner.
	cmd.Env = append(cmd.Environ(), "TEST_RUNNER_REIN_AGENT_PORT="+strconv.Itoa(port))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	logPath := x.logPath(t.UDID)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("ios: starting xcodebuild: %w", err)
	}
	os.WriteFile(stateFile(t.UDID, "pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	done := make(chan struct{})
	exited := make(chan error, 1)
	go func() {
		waitErr := cmd.Wait()
		exited <- waitErr
		close(exited)
		close(done)
	}()
	var once sync.Once
	stop := func() error {
		once.Do(func() {
			syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				<-done
			}
		})
		return nil
	}
	return stop, exited, nil
}

// Store the PID and log per device so later CLI invocations can stop it.
func stateFile(udid, ext string) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "rein")
	os.MkdirAll(dir, 0o700)
	return filepath.Join(dir, "ios-agent-"+udid+"."+ext)
}

func (x Xcodebuild) logPath(udid string) string {
	if x.LogPath != "" {
		return x.LogPath
	}
	return stateFile(udid, "log")
}

// Stop terminates the recorded xcodebuild process for this target.
func (x Xcodebuild) Stop(ctx context.Context, t Target) error {
	b, err := os.ReadFile(stateFile(t.UDID, "pid"))
	if err != nil {
		return fmt.Errorf("ios: no agent started by rein for %s", t.UDID)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return err
	}
	os.Remove(stateFile(t.UDID, "pid"))
	// Check for PID reuse before sending a signal.
	if out, err := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output(); err != nil ||
		!strings.Contains(string(out), "xcodebuild") {
		return fmt.Errorf("ios: the agent for %s is not running (xcodebuild pid %d has exited)", t.UDID, pid)
	}
	if err := syscall.Kill(-pid, syscall.SIGINT); err != nil {
		return fmt.Errorf("ios: stopping xcodebuild (pid %d): %w", pid, err)
	}
	return nil
}

// AgentPath resolves an existing test run without starting an agent.
func (x Xcodebuild) AgentPath(ctx context.Context, kind Kind) (string, error) {
	env := os.Getenv("REIN_IOS_XCTESTRUN")
	if x.XCTestRun != "" || env != "" {
		return x.findFrom(kind, env)
	}
	if v, err := setup.XcodeVersion(ctx); err == nil {
		path, e := setup.CachedIOS(kind == RealDevice, v)
		if e == nil || assets.Embedded {
			return path, e
		}
	} else if assets.Embedded {
		return "", err
	}
	return x.findFrom(kind, "", searchRoots()...)
}

func (x Xcodebuild) findFrom(kind Kind, env string, roots ...string) (string, error) {
	if x.XCTestRun != "" {
		return x.XCTestRun, nil
	}
	if env != "" {
		return env, nil
	}
	sdk := "iphoneos"
	if kind == Simulator {
		sdk = "iphonesimulator"
	}
	for _, root := range roots {
		for dir := root; dir != ""; {
			pattern := filepath.Join(dir, "agents", "ios", "build", "Build", "Products", "ReinAgent_"+sdk+"*.xctestrun")
			matches, _ := filepath.Glob(pattern)
			if len(matches) > 0 {
				// Prefer the shortest name when multiple architecture sets are present.
				best := matches[0]
				for _, m := range matches[1:] {
					if len(m) < len(best) {
						best = m
					}
				}
				return best, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	target := map[Kind]string{RealDevice: "ios-agent-device", Simulator: "ios-agent-sim"}[kind]
	return "", errors.New("ios: no built agent found for " + sdk + "; build it with `make " + target +
		"` (see docs/setup.md) or set REIN_IOS_XCTESTRUN")
}

func searchRoots() []string {
	var roots []string
	if wd, err := os.Getwd(); err == nil && wd != "" {
		roots = append(roots, wd)
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		roots = append(roots, filepath.Dir(exe))
	}
	return roots
}

func (x Xcodebuild) destinationMissing(udid string) bool {
	f, err := os.Open(x.logPath(udid))
	if err != nil {
		return false
	}
	defer f.Close()
	var buf [8192]byte
	n, _ := f.Read(buf[:])
	return strings.Contains(string(buf[:n]), "xcodebuild: error: Unable to find a destination matching the provided destination specifier:")
}
