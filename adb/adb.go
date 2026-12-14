// Package adb speaks the ADB server smart socket protocol without spawning adb.
package adb

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// Client connects to an ADB server and is safe for concurrent use.
type Client struct {
	// Addr defaults to ADB_SERVER_SOCKET (tcp:host:port), then 127.0.0.1:5037.
	Addr string
	// Dial overrides TCP for tunnels or tests.
	Dial func(ctx context.Context) (net.Conn, error)
}

func (c *Client) addr() string {
	if c.Addr != "" {
		return c.Addr
	}
	if s := os.Getenv("ADB_SERVER_SOCKET"); strings.HasPrefix(s, "tcp:") {
		return strings.TrimPrefix(s, "tcp:")
	}
	return "127.0.0.1:5037"
}

func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	if c.Dial != nil {
		conn, err := c.Dial(ctx)
		if err != nil {
			return nil, fmt.Errorf("adb: %w", err)
		}
		if dl, ok := ctx.Deadline(); ok {
			conn.SetDeadline(dl)
		}
		return conn, nil
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", c.addr())
	if err != nil {
		return nil, fmt.Errorf("adb: cannot connect to adb server at %s (is it running? try `adb start-server`): %w", c.addr(), err)
	}
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	return conn, nil
}

// Send the service name and wait for OKAY.
func request(conn net.Conn, service string) error {
	if _, err := fmt.Fprintf(conn, "%04x%s", len(service), service); err != nil {
		return err
	}
	return readStatus(conn, service)
}

func readStatus(r io.Reader, service string) error {
	var st [4]byte
	if _, err := io.ReadFull(r, st[:]); err != nil {
		return fmt.Errorf("adb: %s: %w", service, err)
	}
	switch string(st[:]) {
	case "OKAY":
		return nil
	case "FAIL":
		msg, err := readHexString(r)
		if err != nil {
			return fmt.Errorf("adb: %s: failed", service)
		}
		return fmt.Errorf("adb: %s: %s", service, msg)
	default:
		return fmt.Errorf("adb: %s: unexpected status %q", service, st)
	}
}

func readHexString(r io.Reader) (string, error) {
	var hex [4]byte
	if _, err := io.ReadFull(r, hex[:]); err != nil {
		return "", err
	}
	n, err := strconv.ParseUint(string(hex[:]), 16, 32)
	if err != nil {
		return "", fmt.Errorf("adb: bad length %q", hex)
	}
	buf := make([]byte, n)
	_, err = io.ReadFull(r, buf)
	return string(buf), err
}

// hostQuery reads a length-prefixed host service response.
func (c *Client) hostQuery(ctx context.Context, service string) (string, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if err := request(conn, service); err != nil {
		return "", err
	}
	return readHexString(conn)
}

// DeviceInfo describes one row of host:devices-l.
type DeviceInfo struct {
	Serial string
	State  string            // device, offline, unauthorized, etc.
	Props  map[string]string // model, product, device, transport_id, etc.
}

// Devices lists the devices known to the ADB server.
func (c *Client) Devices(ctx context.Context) ([]DeviceInfo, error) {
	out, err := c.hostQuery(ctx, "host:devices-l")
	if err != nil {
		return nil, err
	}
	var list []DeviceInfo
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		d := DeviceInfo{Serial: f[0], State: f[1], Props: map[string]string{}}
		for _, kv := range f[2:] {
			if k, v, ok := strings.Cut(kv, ":"); ok {
				d.Props[k] = v
			}
		}
		list = append(list, d)
	}
	return list, nil
}

// Open returns the raw stream for a device service such as tcp:7100 or sync:.
func (c *Client) Open(ctx context.Context, serial, service string) (net.Conn, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	if err := request(conn, "host:transport:"+serial); err != nil {
		conn.Close()
		return nil, err
	}
	if err := request(conn, service); err != nil {
		conn.Close()
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return conn, nil
}

// DialTCP connects to localhost:port on the device without adb forward.
func (c *Client) DialTCP(ctx context.Context, serial string, port int) (net.Conn, error) {
	return c.Open(ctx, serial, "tcp:"+strconv.Itoa(port))
}

// ShellResult contains the output and exit status of a shell command.
type ShellResult struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exitCode"`
}

// Shell runs a command via shell,v2 and waits for it to exit.
func (c *Client) Shell(ctx context.Context, serial, cmd string) (ShellResult, error) {
	conn, err := c.Open(ctx, serial, "shell,v2,raw:"+cmd)
	if err != nil {
		return ShellResult{}, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	var res ShellResult
	var out, errb strings.Builder
	err = readShellV2(conn, &out, &errb, &res.ExitCode)
	res.Stdout, res.Stderr = out.String(), errb.String()
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return res, err
}

// Packet IDs from shell_protocol.h.
const (
	shellStdout = 1
	shellStderr = 2
	shellExit   = 3
)

func readShellV2(r io.Reader, stdout, stderr io.Writer, exit *int) error {
	br := bufio.NewReader(r)
	var hdr [5]byte
	for {
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return errors.New("adb: shell ended without exit status")
			}
			return err
		}
		n := binary.LittleEndian.Uint32(hdr[1:])
		data := make([]byte, n)
		if _, err := io.ReadFull(br, data); err != nil {
			return err
		}
		switch hdr[0] {
		case shellStdout:
			stdout.Write(data)
		case shellStderr:
			stderr.Write(data)
		case shellExit:
			if len(data) > 0 {
				*exit = int(data[0])
			}
			return nil
		}
	}
}

// Start starts a long-running command such as am instrument -w.
// Closing the output stream terminates the command.
func (c *Client) Start(ctx context.Context, serial, cmd string) (io.ReadCloser, error) {
	return c.Open(ctx, serial, "shell:"+cmd)
}
