// Package usbmux lists iOS devices and opens streams to their TCP ports via usbmuxd.
package usbmux

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"
)

// Client talks to usbmuxd.
type Client struct {
	// Addr defaults to USBMUXD_SOCKET_ADDRESS or the system socket.
	// A host:port address selects TCP. Other values name Unix sockets.
	Addr string
	// Dial overrides socket creation.
	Dial func(ctx context.Context) (net.Conn, error)
}

func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	if c.Dial != nil {
		conn, err := c.Dial(ctx)
		if err != nil {
			return nil, fmt.Errorf("usbmux: %w", err)
		}
		return conn, nil
	}
	addr := c.Addr
	if addr == "" {
		addr = os.Getenv("USBMUXD_SOCKET_ADDRESS")
	}
	if addr == "" {
		addr = "/var/run/usbmuxd"
	}
	network := "unix"
	if strings.Contains(addr, ":") && !strings.HasPrefix(addr, "/") {
		network = "tcp"
	}
	addr = strings.TrimPrefix(addr, "UNIX:")
	var d net.Dialer
	conn, err := d.DialContext(ctx, network, addr)
	if err != nil {
		return nil, fmt.Errorf("usbmux: cannot connect to usbmuxd at %s: %w", addr, err)
	}
	return conn, nil
}

const (
	versionPlist = 1
	messagePlist = 8
)

func send(w io.Writer, tag uint32, msg map[string]any) error {
	msg["ClientVersionString"] = "rein"
	msg["ProgName"] = "rein"
	msg["kLibUSBMuxVersion"] = 3
	body, err := encodePlist(msg)
	if err != nil {
		return err
	}
	var hdr [16]byte
	binary.LittleEndian.PutUint32(hdr[0:], uint32(16+len(body)))
	binary.LittleEndian.PutUint32(hdr[4:], versionPlist)
	binary.LittleEndian.PutUint32(hdr[8:], messagePlist)
	binary.LittleEndian.PutUint32(hdr[12:], tag)
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err = w.Write(body)
	return err
}

func recv(r io.Reader) (map[string]any, error) {
	var hdr [16]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, fmt.Errorf("usbmux: %w", err)
	}
	n := binary.LittleEndian.Uint32(hdr[0:])
	if n < 16 || n > 16<<20 {
		return nil, fmt.Errorf("usbmux: bad packet length %d", n)
	}
	body := make([]byte, n-16)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, fmt.Errorf("usbmux: %w", err)
	}
	v, err := decodePlist(body)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("usbmux: reply is not a dictionary")
	}
	return m, nil
}

// Device describes one device reported by usbmuxd.
type Device struct {
	DeviceID       int64
	UDID           string
	ConnectionType string // USB or Network
}

// Devices lists the devices known to usbmuxd.
func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := send(conn, 1, map[string]any{"MessageType": "ListDevices"}); err != nil {
		return nil, err
	}
	reply, err := recv(conn)
	if err != nil {
		return nil, err
	}
	list, _ := reply["DeviceList"].([]any)
	byUDID := map[string]Device{}
	var order []string
	for _, e := range list {
		m, _ := e.(map[string]any)
		props, _ := m["Properties"].(map[string]any)
		d := Device{}
		d.DeviceID, _ = m["DeviceID"].(int64)
		d.UDID, _ = props["SerialNumber"].(string)
		d.ConnectionType, _ = props["ConnectionType"].(string)
		prev, seen := byUDID[d.UDID]
		if !seen {
			order = append(order, d.UDID)
		}
		if !seen || (prev.ConnectionType != "USB" && d.ConnectionType == "USB") {
			byUDID[d.UDID] = d
		}
	}
	out := make([]Device, 0, len(order))
	for _, u := range order {
		out = append(out, byUDID[u])
	}
	return out, nil
}

var errBadDevice = errors.New("bad device")

// ConnectTarget resolves the current mux ID before sending any application
// bytes. A USB target must never silently move to the network during reset.
func (c *Client) ConnectTarget(ctx context.Context, udid, transport string, port int) (net.Conn, error) {
	if udid == "" {
		return nil, errors.New("usbmux: missing device identity")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for delay := 25 * time.Millisecond; ; delay = min(delay*2, 200*time.Millisecond) {
		devices, err := c.Devices(ctx)
		if err != nil {
			return nil, err
		}
		for _, d := range devices {
			if d.UDID != udid || (transport == "USB" && d.ConnectionType != "USB") {
				continue
			}
			conn, err := c.Connect(ctx, d.DeviceID, port)
			if !errors.Is(err, errBadDevice) {
				return conn, err
			}
			break
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("usbmux: target unavailable: %w", ctx.Err())
		case <-time.After(delay):
		}
	}
}

// Connect opens a raw stream to a TCP port on deviceID.
func (c *Client) Connect(ctx context.Context, deviceID int64, port int) (net.Conn, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	// usbmuxd expects the port number in network byte order.
	swapped := int64(uint16(port)>>8 | uint16(port)<<8)
	if err := send(conn, 1, map[string]any{
		"MessageType": "Connect", "DeviceID": deviceID, "PortNumber": swapped,
	}); err != nil {
		conn.Close()
		return nil, err
	}
	reply, err := recv(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if n, _ := reply["Number"].(int64); n != 0 {
		conn.Close()
		if n == 2 {
			return nil, fmt.Errorf("usbmux: connect to device %d port %d: %w", deviceID, port, errBadDevice)
		}
		return nil, fmt.Errorf("usbmux: connect to device %d port %d: %s", deviceID, port, resultText(n))
	}
	if ctx.Err() != nil {
		conn.Close()
		return nil, ctx.Err()
	}
	return conn, nil
}

func resultText(n int64) string {
	switch n {
	case 2:
		return "bad device"
	case 3:
		return "connection refused (is the agent running on the device?)"
	case 6:
		return "bad version"
	}
	return fmt.Sprintf("error %d", n)
}
