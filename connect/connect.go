// Package connect discovers Android and iOS devices and manages connections
// for the CLI, HTTP API, MCP server and Go callers.
package connect

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/android"
	"github.com/naru-jpn/rein/device"
	"github.com/naru-jpn/rein/ios"
)

// ErrNotFound indicates that no device matches the requested serial.
var ErrNotFound = errors.New("device not found")

// Entry describes a discovered device.
type Entry struct {
	Serial   string `json:"serial"`
	Platform string `json:"platform"` // android or ios
	Kind     string `json:"kind"`     // device, emulator or simulator
	State    string `json:"state"`    // device, offline or unauthorized
	Model    string `json:"model,omitempty"`

	android *android.Target
	ios     *ios.Target
}

// Options configures connections. Its zero value uses platform defaults.
type Options struct {
	// Port overrides the platform port and agent.DefaultPort.
	Port int
	// Detach keeps a newly started agent running until StopAgent.
	Detach bool
	// Timeout sets the default wait for elements. Zero uses the device default.
	Timeout time.Duration
	// AppID selects an iOS bundle ID instead of the current app.
	AppID string
	// Logf receives agent progress messages.
	Logf func(format string, args ...any)

	// Nonzero common options take precedence over platform options.
	Android android.Options
	IOS     ios.Options
}

func (o Options) android() android.Options {
	a := o.Android
	if o.Port != 0 {
		a.Port = o.Port
	}
	if o.Detach {
		a.Detach = true
	}
	if o.Logf != nil {
		a.Logf = o.Logf
	}
	return a
}

func (o Options) ios() ios.Options {
	i := o.IOS
	if o.Port != 0 {
		i.Port = o.Port
	}
	if o.Detach {
		i.Detach = true
	}
	if o.Logf != nil {
		i.Logf = o.Logf
	}
	return i
}

func androidEntry(t android.Target) Entry {
	return Entry{
		Serial: t.Serial, Platform: agent.PlatformAndroid, Kind: string(t.Kind),
		State: t.State, Model: t.Model, android: &t,
	}
}

func iosEntry(t ios.Target) Entry {
	return Entry{
		Serial: t.UDID, Platform: agent.PlatformIOS, Kind: string(t.Kind),
		Model: t.Name, ios: &t,
	}
}

// List discovers Android and iOS targets concurrently. It can return
// both a partial list and an error describing missing discovery services.
func List(ctx context.Context, opts Options) ([]Entry, error) {
	var (
		ads  []android.Target
		its  []ios.Target
		aerr error
		ierr error
		wg   sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		ads, aerr = android.Devices(ctx, opts.Android.ADB)
	}()
	go func() {
		defer wg.Done()
		its, ierr = ios.Devices(ctx, opts.IOS.Mux)
	}()
	wg.Wait()

	out := make([]Entry, 0, len(ads)+len(its))
	for _, t := range ads {
		out = append(out, androidEntry(t))
	}
	for _, t := range its {
		out = append(out, iosEntry(t))
	}
	return out, errors.Join(aerr, ierr)
}

// Resolve selects the only device if serial is empty. An unmatched
// explicit serial returns an error wrapping ErrNotFound.
func Resolve(ctx context.Context, serial string, opts Options) (Entry, error) {
	if serial == "" {
		list, listErr := List(ctx, opts)
		switch len(list) {
		case 0:
			return Entry{}, errors.Join(fmt.Errorf("%w (run `rein doctor`, check the USB cable or boot a simulator)", ErrNotFound), listErr)
		case 1:
			return list[0], nil
		default:
			return Entry{}, fmt.Errorf("%d devices found; run `rein devices` and select one with -d <serial> or REIN_DEVICE", len(list))
		}
	}

	// Probe ADB and usbmux sockets before spawning xcrun.
	var (
		ads  []android.Target
		usb  []ios.Target
		aerr error
		uerr error
		wg   sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		ads, aerr = android.Devices(ctx, opts.Android.ADB)
	}()
	go func() {
		defer wg.Done()
		usb, uerr = ios.USBDevices(ctx, opts.IOS.Mux)
	}()
	wg.Wait()

	for _, t := range ads {
		if t.Serial == serial {
			return androidEntry(t), nil
		}
	}
	for _, t := range usb {
		if t.UDID == serial {
			return iosEntry(t), nil
		}
	}

	// Only query booted simulators if socket discovery found no match.
	sims, serr := ios.Simulators(ctx)
	for _, t := range sims {
		if t.UDID == serial {
			return iosEntry(t), nil
		}
	}
	return Entry{}, errors.Join(fmt.Errorf("%w: %q (see `rein devices`)", ErrNotFound, serial), aerr, uerr, serr)
}

// Handle provides shared device operations and the matching platform handle.
type Handle struct {
	*device.Device
	Android *android.Device
	IOS     *ios.Device

	// DialPortFunc overrides the platform dialer.
	DialPortFunc func(ctx context.Context, port int) (net.Conn, error)
}

// Logs returns recent logs on Android and iOS Simulator.
func (h *Handle) Logs(ctx context.Context, lines int, crashOnly bool) (string, error) {
	if h.Android != nil {
		return h.Android.Logs(ctx, lines, crashOnly)
	}
	if h.IOS != nil {
		return h.IOS.Logs(ctx, lines, crashOnly)
	}
	return "", &agent.Error{Status: 501, Code: agent.CodeUnsupported, Message: "logs are unavailable for this handle"}
}

// ResetApp clears application data on Android or iOS Simulator.
func (h *Handle) ResetApp(ctx context.Context, appID string) error {
	if h.Android != nil {
		return h.Android.ResetApp(ctx, appID)
	}
	if h.IOS != nil {
		return h.IOS.ResetApp(ctx, appID)
	}
	return &agent.Error{Status: 501, Code: agent.CodeUnsupported, Message: "app reset is unavailable for this handle"}
}

// DialPort opens a stream to a device-local TCP port.
func (h *Handle) DialPort(ctx context.Context, port int) (net.Conn, error) {
	if h.DialPortFunc != nil {
		return h.DialPortFunc(ctx, port)
	}
	if h.Android != nil {
		return h.Android.DialPort(ctx, port)
	}
	if h.IOS != nil {
		return h.IOS.DialPort(ctx, port)
	}
	return nil, &agent.Error{Status: 501, Code: agent.CodeUnsupported, Message: "port dialing is unavailable for this handle"}
}

// Open resolves serial and starts the agent if necessary. An empty serial
// selects the only available device. Close the handle when finished.
func Open(ctx context.Context, serial string, opts Options) (*Handle, error) {
	e, err := Resolve(ctx, serial, opts)
	if err != nil {
		return nil, err
	}
	var h *Handle
	if e.android != nil {
		d, err := android.Connect(ctx, *e.android, opts.android())
		if err != nil {
			return nil, err
		}
		h = &Handle{Device: d.Device, Android: d}
	} else {
		d, err := ios.Connect(ctx, *e.ios, opts.ios())
		if err != nil {
			return nil, err
		}
		h = &Handle{Device: d.Device, IOS: d}
	}
	if opts.Timeout > 0 {
		h.Timeout = opts.Timeout
	}
	if opts.AppID != "" {
		h.Agent = h.Agent.WithApp(opts.AppID)
	}
	return h, nil
}

// Install installs an application without starting the device agent.
func Install(ctx context.Context, serial, path string, opts Options) error {
	e, err := Resolve(ctx, serial, opts)
	if err != nil {
		return err
	}
	if e.android != nil {
		return android.Install(ctx, *e.android, path, opts.android())
	}
	return ios.Install(ctx, *e.ios, path)
}

// StopAgent stops the agent on the selected device.
func StopAgent(ctx context.Context, serial string, opts Options) error {
	e, err := Resolve(ctx, serial, opts)
	if err != nil {
		return err
	}
	if e.android != nil {
		return android.StopAgent(ctx, *e.android, opts.android())
	}
	return ios.StopAgent(ctx, *e.ios, opts.ios())
}
