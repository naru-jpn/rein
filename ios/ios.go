// Package ios discovers USB devices and booted simulators and connects
// to the iOS device agent.
//
// Physical devices use usbmux without persistent port forwarding.
// Simulators share the host's loopback network.
package ios

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/device"
	"github.com/naru-jpn/rein/internal/setup"
	"github.com/naru-jpn/rein/usbmux"
)

// Kind distinguishes physical iOS devices from simulators.
type Kind string

const (
	RealDevice Kind = "device"
	Simulator  Kind = "simulator"
)

// Target identifies an iOS device.
type Target struct {
	UDID      string
	Kind      Kind
	Name      string // Simulator name.
	transport string // The mux ID can change while screen capture starts.
}

// Device extends device.Device with iOS operations.
type Device struct {
	*device.Device
	Target Target
	mux    *usbmux.Client
}

// DialPort opens a TCP connection to a port on the target.
func (d *Device) DialPort(ctx context.Context, port int) (net.Conn, error) {
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("ios: invalid port %d", port)
	}
	if d.Target.Kind == Simulator {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", port))
	}
	mux := d.mux
	if mux == nil {
		mux = &usbmux.Client{}
	}
	return mux.ConnectTarget(ctx, d.Target.UDID, d.Target.transport, port)
}

// Logs reads recent simulator logs, optionally filtered for crashes.
func (d *Device) Logs(ctx context.Context, lines int, crashOnly bool) (string, error) {
	if d.Target.Kind != Simulator {
		return "", &agent.Error{
			Status:  501,
			Code:    agent.CodeUnsupported,
			Message: "ios: logs are supported only on simulators",
		}
	}
	if lines <= 0 {
		lines = 200
	}
	args := []string{"simctl", "spawn", d.Target.UDID, "log", "show", "--last", "2m", "--style", "compact"}
	if crashOnly {
		args = append(args, "--predicate", `eventMessage CONTAINS[c] "crash" OR eventMessage CONTAINS[c] "exception" OR eventMessage CONTAINS[c] "fatal"`)
	}
	out, err := setup.AppleTool(ctx, "xcrun", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("ios: reading simulator logs: %w\n%s", err, strings.TrimSpace(string(out)))
	}
	return tailLines(string(out), lines), nil
}

// ResetApp terminates a simulator app and clears its data.
func (d *Device) ResetApp(ctx context.Context, appID string) error {
	if d.Target.Kind != Simulator {
		return &agent.Error{
			Status:  501,
			Code:    agent.CodeUnsupported,
			Message: "ios: resetting app data is supported only on simulators",
		}
	}
	if appID == "" {
		return errors.New("ios: appId is required")
	}
	// Termination can fail if the app is already stopped.
	_ = setup.AppleTool(ctx, "xcrun", "simctl", "terminate", d.Target.UDID, appID).Run()
	out, err := setup.AppleTool(ctx, "xcrun", "simctl", "get_app_container", d.Target.UDID, appID, "data").CombinedOutput()
	if err != nil {
		return fmt.Errorf("ios: getting app data container for %q: %w\n%s", appID, err, strings.TrimSpace(string(out)))
	}
	container := filepath.Clean(strings.TrimSpace(string(out)))
	if !strings.Contains(container, "CoreSimulator") || !strings.Contains(container, d.Target.UDID) {
		return fmt.Errorf("ios: refusing to reset unexpected container path %q", container)
	}
	for _, sub := range []string{"Documents", "Library", "tmp"} {
		dir := filepath.Join(container, sub)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("ios: reading %s: %w", dir, err)
		}
		for _, e := range entries {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return fmt.Errorf("ios: removing %s: %w", e.Name(), err)
			}
		}
	}
	return nil
}

func tailLines(s string, n int) string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return ""
	}
	all := strings.Split(s, "\n")
	if len(all) <= n {
		return s + "\n"
	}
	return strings.Join(all[len(all)-n:], "\n") + "\n"
}

// ResetPrivacy resets a permission on the simulator. Physical devices
// do not allow external permission resets.
func (d *Device) ResetPrivacy(ctx context.Context, service string) error {
	if d.Target.Kind != Simulator {
		return errors.New("ios: privacy permissions can be reset only on simulators")
	}
	if service == "" {
		service = "all"
	}
	if out, err := setup.AppleTool(ctx, "xcrun", "simctl", "privacy", d.Target.UDID, "reset", service).CombinedOutput(); err != nil {
		return fmt.Errorf("ios: resetting privacy %q with simctl: %w\n%s", service, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Devices discovers USB devices and booted simulators concurrently.
// Results may be partial if either service fails.
func Devices(ctx context.Context, mux *usbmux.Client) ([]Target, error) {
	var (
		usb    []Target
		sims   []Target
		muxErr error
		simErr error
		wg     sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		usb, muxErr = USBDevices(ctx, mux)
	}()
	go func() {
		defer wg.Done()
		sims, simErr = Simulators(ctx)
	}()
	wg.Wait()
	return append(usb, sims...), errors.Join(muxErr, simErr)
}

// USBDevices queries usbmuxd without spawning a process.
func USBDevices(ctx context.Context, mux *usbmux.Client) ([]Target, error) {
	if mux == nil {
		mux = &usbmux.Client{}
	}
	devs, err := mux.Devices(ctx)
	out := make([]Target, 0, len(devs))
	for _, d := range devs {
		out = append(out, Target{UDID: d.UDID, Kind: RealDevice, transport: d.ConnectionType})
	}
	return out, err
}

// Simulators lists booted simulators with xcrun simctl.
func Simulators(ctx context.Context) ([]Target, error) {
	return bootedSimulators(ctx)
}

func bootedSimulators(ctx context.Context) ([]Target, error) {
	b, err := setup.AppleTool(ctx, "xcrun", "simctl", "list", "-j", "devices", "booted").Output()
	if err != nil {
		return nil, fmt.Errorf("ios: listing simulators with `xcrun simctl` failed (is Xcode selected? set DEVELOPER_DIR or run xcode-select): %w", err)
	}
	var v struct {
		Devices map[string][]struct {
			UDID  string `json:"udid"`
			Name  string `json:"name"`
			State string `json:"state"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	var out []Target
	for runtime, list := range v.Devices {
		if !strings.Contains(runtime, "iOS") {
			continue
		}
		for _, d := range list {
			if d.State == "Booted" {
				out = append(out, Target{UDID: d.UDID, Kind: Simulator, Name: d.Name})
			}
		}
	}
	return out, nil
}

// Launcher manages an agent on a target.
type Launcher interface {
	// Launch starts the agent and returns a function that stops it.
	Launch(ctx context.Context, t Target, port int) (stop func() error, err error)
	// Stop stops a previously launched agent.
	Stop(ctx context.Context, t Target) error
}

// A watched launcher reports early exit during startup.
type watchedLauncher interface {
	launchWatched(ctx context.Context, t Target, port int) (stop func() error, exited <-chan error, err error)
}

// Options configures Connect. The zero value uses defaults.
type Options struct {
	// Mux overrides the default usbmuxd client.
	Mux *usbmux.Client
	// Dial overrides both USB and simulator transports.
	Dial agent.Dialer
	// Port overrides agent.DefaultPort.
	Port int
	// Launcher starts missing agents. The default is Xcodebuild.
	Launcher Launcher
	// StartTimeout limits the wait for readiness.
	StartTimeout time.Duration
	// Detach keeps the agent running after Close.
	Detach bool
	// Logf receives agent lifecycle messages.
	Logf func(format string, args ...any)
}

func (o Options) logf(format string, args ...any) {
	if o.Logf != nil {
		o.Logf(format, args...)
	}
}

func (o Options) mux() *usbmux.Client {
	if o.Mux != nil {
		return o.Mux
	}
	return &usbmux.Client{}
}

func (o Options) launcher() Launcher {
	if o.Launcher != nil {
		return o.Launcher
	}
	return Xcodebuild{}
}

// Connect reuses a compatible agent on t or starts one with Launcher.
// Close the returned device to release resources.
func Connect(ctx context.Context, t Target, opts Options) (*Device, error) {
	return connect(ctx, t, opts, true)
}

func connect(ctx context.Context, t Target, opts Options, retryDestination bool) (*Device, error) {
	port := opts.Port
	if port == 0 {
		port = agent.DefaultPort
	}
	var dial agent.Dialer
	switch {
	case opts.Dial != nil:
		dial = opts.Dial
	case t.Kind == Simulator:
		dial = agent.TCPDialer(fmt.Sprintf("127.0.0.1:%d", port))
	default:
		mux := opts.mux()
		dial = func(ctx context.Context) (net.Conn, error) { return mux.ConnectTarget(ctx, t.UDID, t.transport, port) }
	}
	client := agent.NewClient(dial)
	launcher := opts.launcher()
	newDevice := func(closeFn func() error) *Device {
		return &Device{Device: device.New(t.UDID, client, closeFn), Target: t, mux: opts.mux()}
	}

	timer := time.AfterFunc(3*time.Second, func() {
		opts.logf("waiting for existing iOS agent on %s...", t.UDID)
	})
	st, running := client.Running(ctx)
	timer.Stop()
	if running {
		if err := checkSimulator(t, st, port); err != nil {
			return nil, err
		}
		if st.AgentVersion == agent.Version {
			return newDevice(nil), nil
		}
		// Restart with the matching agent build.
		opts.logf("stopping outdated iOS agent (%s -> %s) on %s...", st.AgentVersion, agent.Version, t.UDID)
		if err := launcher.Stop(ctx, t); err != nil {
			return nil, fmt.Errorf("ios: agent on %s is version %s, but %s is required; stop it and rebuild the agent: %w",
				t.UDID, st.AgentVersion, agent.Version, err)
		}
		client.CloseIdleConnections()
		if err := waitStopped(ctx, client); err != nil {
			return nil, err
		}
	}

	opts.logf("starting iOS agent on %s (first launch may take 1-2 minutes)...", t.UDID)
	var (
		stop   func() error
		exited <-chan error
		err    error
	)
	if wl, ok := launcher.(watchedLauncher); ok {
		stop, exited, err = wl.launchWatched(ctx, t, port)
	} else {
		stop, err = launcher.Launch(ctx, t, port)
	}
	if err != nil {
		return nil, err
	}
	timeout := opts.StartTimeout
	if timeout == 0 {
		timeout = 3 * time.Minute
	}
	wait, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var (
		exitMu  sync.Mutex
		exitErr error
		didExit bool
	)
	if exited != nil {
		go func() {
			select {
			case e := <-exited:
				exitMu.Lock()
				didExit = true
				exitErr = e
				exitMu.Unlock()
				cancel()
			case <-wait.Done():
			}
		}()
	}
	st, err = client.WaitReady(wait, time.Second)
	if err == nil {
		err = checkSimulator(t, st, port)
	}
	if err != nil {
		stop()
		exitMu.Lock()
		premature, pErr := didExit, exitErr
		exitMu.Unlock()
		if premature {
			if pErr != nil {
				err = fmt.Errorf("launcher exited before agent became ready: %w", pErr)
			} else {
				err = errors.New("launcher exited before agent became ready")
			}
		}
		err = fmt.Errorf("ios: agent did not start on %s: %w", t.UDID, err)
		if x, ok := launcher.(Xcodebuild); ok {
			// usbmux can see the phone before CoreDevice has registered its
			// new destination. Only retry a failed launch, never an input.
			if premature && retryDestination && t.Kind == RealDevice && x.destinationMissing(t.UDID) {
				deadline, _ := wait.Deadline()
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(2 * time.Second):
				}
				if remaining := time.Until(deadline); remaining > 0 {
					opts.StartTimeout = remaining
					opts.logf("retrying iOS agent launch after Xcode destination change...")
					return connect(ctx, t, opts, false)
				}
			}
			err = fmt.Errorf("%w\nxcodebuild log: %s", err, x.logPath(t.UDID))
		}
		return nil, err
	}
	if opts.Detach {
		return newDevice(nil), nil
	}
	return newDevice(stop), nil
}

// Install uses simctl for simulators and devicectl for physical devices.
// Physical devices require an appropriately signed app.
func Install(ctx context.Context, t Target, appPath string) error {
	args := []string{"devicectl", "device", "install", "app", "--device", t.UDID, appPath}
	if t.Kind == Simulator {
		args = []string{"simctl", "install", t.UDID, appPath}
	}
	if out, err := setup.AppleTool(ctx, "xcrun", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("ios: installing %s with xcrun %s: %w\n%s", appPath, args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

// StopAgent stops the agent previously started by Launcher on t.
func StopAgent(ctx context.Context, t Target, opts Options) error {
	return opts.launcher().Stop(ctx, t)
}

// Simulators share host ports. Verify the UDID before accepting a connection.
func checkSimulator(t Target, st agent.Status, port int) error {
	if t.Kind != Simulator || st.SimulatorUDID == "" || st.SimulatorUDID == t.UDID {
		return nil
	}
	return fmt.Errorf("ios: port %d on this host is used by the agent of another simulator (%s); "+
		"use a different port for each simulator (-port)", port, st.SimulatorUDID)
}

// Wait until the old agent stops responding before launching another.
func waitStopped(ctx context.Context, client *agent.Client) error {
	for i := 0; i < 30; i++ {
		probe, cancel := context.WithTimeout(ctx, time.Second)
		_, err := client.Status(probe)
		cancel()
		if err != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("ios: the old agent did not stop")
}
