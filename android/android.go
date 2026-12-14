// Package android discovers Android targets over ADB, manages the device
// agent and adds Android operations to device.Device.
package android

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/naru-jpn/rein/adb"
	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/device"
	"github.com/naru-jpn/rein/internal/assets"
	"github.com/naru-jpn/rein/internal/setup"
)

// APK package and instrumentation component.
const (
	AgentPackage         = "io.rein.agent"
	agentInstrumentation = AgentPackage + "/.AgentInstrumentation"
)

// Options configures Connect. The zero value uses defaults.
type Options struct {
	// ADB overrides the default ADB client.
	ADB *adb.Client
	// AgentAPK overrides REIN_ANDROID_AGENT_APK and the bundled or local agent.
	AgentAPK string
	// Reinstall forces installation even when the version matches.
	Reinstall bool
	// Port overrides agent.DefaultPort.
	Port int
	// StartTimeout limits how long to wait for readiness (default 30 seconds).
	StartTimeout time.Duration
	// Detach keeps the agent alive after Close or host process exit.
	Detach bool
	// Logf receives installation and startup progress.
	Logf func(format string, args ...any)
}

func (o Options) logf(format string, args ...any) {
	if o.Logf != nil {
		o.Logf(format, args...)
	}
}

// Device combines common UI operations with Android services.
type Device struct {
	*device.Device
	ADB *adb.Client
}

// Shell runs a command on the device.
func (d *Device) Shell(ctx context.Context, cmd string) (adb.ShellResult, error) {
	return d.ADB.Shell(ctx, d.Serial, cmd)
}

// DialPort opens a TCP stream to a port on the device.
func (d *Device) DialPort(ctx context.Context, port int) (net.Conn, error) {
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("android: invalid port %d", port)
	}
	return d.ADB.DialTCP(ctx, d.Serial, port)
}

// Logs returns recent logcat output, optionally limited to the crash buffer.
func (d *Device) Logs(ctx context.Context, lines int, crashOnly bool) (string, error) {
	if lines <= 0 {
		lines = 200
	}
	cmd := fmt.Sprintf("logcat -d -t %d", lines)
	if crashOnly {
		cmd = fmt.Sprintf("logcat -b crash -d -t %d", lines)
	}
	res, err := d.Shell(ctx, cmd)
	if err != nil {
		return "", fmt.Errorf("android: reading logs: %w", err)
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("android: logcat exited with %d: %s", res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	return res.Stdout, nil
}

// ResetApp clears data for the specified package.
func (d *Device) ResetApp(ctx context.Context, appID string) error {
	if !isSafeAppID(appID) {
		return fmt.Errorf("android: invalid appId %q", appID)
	}
	res, err := d.Shell(ctx, "pm clear "+appID)
	if err != nil {
		return fmt.Errorf("android: resetting app %q: %w", appID, err)
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("android: pm clear %s failed (exit %d): %s", appID, res.ExitCode, strings.TrimSpace(res.Stdout+" "+res.Stderr))
	}
	return nil
}

func isSafeAppID(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// Kind distinguishes physical devices from emulators.
type Kind string

const (
	RealDevice Kind = "device"
	Emulator   Kind = "emulator"
)

// Target identifies a device known to ADB.
type Target struct {
	Serial string
	Kind   Kind
	State  string // ADB state, such as device, offline or unauthorized.
	Model  string
}

// Devices lists Android targets reported by ADB.
func Devices(ctx context.Context, c *adb.Client) ([]Target, error) {
	if c == nil {
		c = &adb.Client{}
	}
	list, err := c.Devices(ctx)
	out := make([]Target, 0, len(list))
	for _, d := range list {
		kind := RealDevice
		if strings.HasPrefix(d.Serial, "emulator-") {
			kind = Emulator
		}
		out = append(out, Target{Serial: d.Serial, Kind: kind, State: d.State, Model: d.Props["model"]})
	}
	return out, err
}

func (o Options) adb() *adb.Client {
	if o.ADB != nil {
		return o.ADB
	}
	return &adb.Client{}
}

// Connect reuses a compatible agent or installs and starts one on t.
// Close the returned device to release resources. Detach keeps the agent running.
func Connect(ctx context.Context, t Target, opts Options) (*Device, error) {
	if err := t.ready(); err != nil {
		return nil, err
	}
	c, serial := opts.adb(), t.Serial
	port := opts.Port
	if port == 0 {
		port = agent.DefaultPort
	}
	timeout := opts.StartTimeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	client := agent.NewClient(func(ctx context.Context) (net.Conn, error) {
		return c.DialTCP(ctx, serial, port)
	})
	newDevice := func(closeFn func() error) *Device {
		return &Device{Device: device.New(serial, client, closeFn), ADB: c}
	}

	if !opts.Reinstall {
		timer := time.AfterFunc(3*time.Second, func() {
			opts.logf("waiting for existing Android agent on %s...", serial)
		})
		st, ok := client.Running(ctx)
		timer.Stop()
		if ok && st.AgentVersion == agent.Version {
			return newDevice(nil), nil
		}
	}

	if err := ensureInstalled(ctx, c, serial, opts); err != nil {
		return nil, err
	}
	opts.logf("starting Android agent on %s...", serial)
	StopAgent(ctx, t, opts) // Only one UiAutomation connection can be active.
	client.CloseIdleConnections()
	instrument := fmt.Sprintf("am instrument -w -e port %d %s", port, agentInstrumentation)
	wait, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if opts.Detach {
		// Detach instrumentation from ADB and retain a log for startup failures.
		const logFile = "/data/local/tmp/rein-agent.log"
		if _, err := c.Shell(ctx, serial, "nohup "+instrument+" >"+logFile+" 2>&1 &"); err != nil {
			return nil, fmt.Errorf("android: starting agent: %w", err)
		}
		if _, err := client.WaitReady(wait, 300*time.Millisecond); err != nil {
			logCtx, logCancel := context.WithTimeout(context.Background(), 3*time.Second)
			res, lerr := c.Shell(logCtx, serial, "cat "+logFile)
			logCancel()
			if lerr == nil {
				if out := strings.TrimSpace(res.Stdout); out != "" {
					return nil, fmt.Errorf("android: agent did not start on %s: %w\nam instrument output: %s", serial, err, out)
				}
			}
			return nil, fmt.Errorf("android: agent did not start on %s: %w", serial, err)
		}
		return newDevice(nil), nil
	}
	stream, err := c.Start(ctx, serial, instrument)
	if err != nil {
		return nil, fmt.Errorf("android: starting agent: %w", err)
	}
	output := &lockedBuffer{}
	go io.Copy(output, stream) // Drain output to keep the process from blocking.

	if _, err := client.WaitReady(wait, 300*time.Millisecond); err != nil {
		stream.Close()
		return nil, fmt.Errorf("android: agent did not start on %s: %w\nam instrument output: %s",
			serial, err, strings.TrimSpace(output.String()))
	}
	var once sync.Once
	return newDevice(func() error {
		var err error
		once.Do(func() {
			err = stream.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			StopAgent(ctx, t, opts)
		})
		return err
	}), nil
}

func (t Target) ready() error {
	if t.State != "device" {
		return fmt.Errorf("android: device %s is %s (allow USB debugging on the device)", t.Serial, t.State)
	}
	return nil
}

// Install pushes and installs an APK without starting an agent.
func Install(ctx context.Context, t Target, apkPath string, opts Options) error {
	if err := t.ready(); err != nil {
		return err
	}
	return opts.adb().Install(ctx, t.Serial, apkPath)
}

// StopAgent stops instrumentation on t.
func StopAgent(ctx context.Context, t Target, opts Options) error {
	_, err := opts.adb().Shell(ctx, t.Serial, "am force-stop "+AgentPackage)
	return err
}

func ensureInstalled(ctx context.Context, c *adb.Client, serial string, opts Options) error {
	if !opts.Reinstall {
		v, err := installedVersion(ctx, c, serial)
		if err != nil {
			return err
		}
		if v == agent.Version {
			return nil
		}
	}
	apk, err := FindAgentAPK(opts.AgentAPK)
	if err != nil {
		return err
	}
	opts.logf("installing Android agent on %s...", serial)
	if err := c.Install(ctx, serial, apk); err != nil {
		if strings.Contains(err.Error(), "INSTALL_FAILED_UPDATE_INCOMPATIBLE") {
			return fmt.Errorf("android: agent signature mismatch; use an APK signed with the original key or manually remove io.rein.agent before retrying: %w", err)
		}
		return fmt.Errorf("android: installing agent: %w", err)
	}
	return nil
}

// An absent package has an empty version.
func installedVersion(ctx context.Context, c *adb.Client, serial string) (string, error) {
	res, err := c.Shell(ctx, serial, "dumpsys package "+AgentPackage)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(res.Stdout, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "versionName="); ok {
			return v, nil
		}
	}
	return "", nil
}

// FindAgentAPK prefers explicit paths, then the bundled APK or a development build.
func FindAgentAPK(explicit string) (string, error) {
	env := os.Getenv("REIN_ANDROID_AGENT_APK")
	if explicit == "" && env == "" && assets.Embedded {
		return setup.AndroidAPK(assets.APK)
	}
	return findAgentAPK(explicit, env, searchRoots()...)
}

func findAgentAPK(explicit, env string, roots ...string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	if env != "" {
		return env, nil
	}
	rel := filepath.Join("agents", "android", "app", "build", "outputs", "apk", "debug", "app-debug.apk")
	for _, root := range roots {
		for dir := root; dir != ""; {
			p := filepath.Join(dir, rel)
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return "", errors.New("android: agent APK not found; build it with `./gradlew assembleDebug` in agents/android " +
		"or set REIN_ANDROID_AGENT_APK")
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

type lockedBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
