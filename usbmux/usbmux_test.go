package usbmux

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/naru-jpn/rein/internal/testpipe"
)

func fakeMuxd(t *testing.T, handler func(conn net.Conn, msg map[string]any)) *Client {
	t.Helper()
	ln := testpipe.Listen(t)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				msg, err := recv(conn)
				if err != nil {
					conn.Close()
					return
				}
				handler(conn, msg)
			}()
		}
	}()
	return &Client{Dial: ln.Dial}
}

func TestDevices(t *testing.T) {
	c := fakeMuxd(t, func(conn net.Conn, msg map[string]any) {
		defer conn.Close()
		if msg["MessageType"] != "ListDevices" {
			t.Errorf("unexpected %v", msg["MessageType"])
		}
		send(conn, 1, map[string]any{"DeviceList": []any{
			map[string]any{"DeviceID": int64(7), "Properties": map[string]any{"SerialNumber": "UDID-A", "ConnectionType": "Network"}},
			map[string]any{"DeviceID": int64(3), "Properties": map[string]any{"SerialNumber": "UDID-A", "ConnectionType": "USB"}},
			map[string]any{"DeviceID": int64(9), "Properties": map[string]any{"SerialNumber": "UDID-B", "ConnectionType": "USB"}},
		}})
	})
	got, err := c.Devices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Device{{3, "UDID-A", "USB"}, {9, "UDID-B", "USB"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestConnect(t *testing.T) {
	c := fakeMuxd(t, func(conn net.Conn, msg map[string]any) {
		defer conn.Close()
		// Port 7100 is 0x1BBC, encoded as 0xBC1B on this little-endian host.
		if msg["MessageType"] != "Connect" || msg["DeviceID"] != int64(3) || msg["PortNumber"] != int64(48155) {
			t.Errorf("unexpected connect request %v", msg)
		}
		send(conn, 1, map[string]any{"MessageType": "Result", "Number": int64(0)})
		io.Copy(conn, conn) // Echo the raw stream.
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := c.Connect(ctx, 3, 7100)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go conn.Write([]byte("ping"))
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil || !bytes.Equal(buf, []byte("ping")) {
		t.Fatalf("echo failed: %q %v", buf, err)
	}
}

func TestConnectRefused(t *testing.T) {
	c := fakeMuxd(t, func(conn net.Conn, msg map[string]any) {
		defer conn.Close()
		send(conn, 1, map[string]any{"MessageType": "Result", "Number": int64(3)})
	})
	_, err := c.Connect(context.Background(), 3, 7100)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestPlistRoundTrip(t *testing.T) {
	in := map[string]any{"s": "a<b&c", "i": int64(-5), "t": true, "f": false, "d": []byte{1, 2, 3},
		"a": []any{"x", int64(1)}, "m": map[string]any{"k": "v"}}
	b, err := encodePlist(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := decodePlist(b)
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]any)
	if m["s"] != "a<b&c" || m["i"] != int64(-5) || m["t"] != true || m["f"] != false ||
		!bytes.Equal(m["d"].([]byte), []byte{1, 2, 3}) || m["m"].(map[string]any)["k"] != "v" ||
		len(m["a"].([]any)) != 2 {
		t.Fatalf("round trip mismatch: %#v", m)
	}
}

func TestConnectTargetReenumeration(t *testing.T) {
	var calls atomic.Int32
	c := fakeMuxd(t, func(conn net.Conn, msg map[string]any) {
		defer conn.Close()
		if msg["MessageType"] == "ListDevices" {
			n := calls.Add(1)
			list := []any{
				map[string]any{"DeviceID": int64(3), "Properties": map[string]any{"SerialNumber": "other", "ConnectionType": "USB"}},
				map[string]any{"DeviceID": int64(4), "Properties": map[string]any{"SerialNumber": "phone", "ConnectionType": "Network"}},
			}
			if n > 1 {
				list = append(list, map[string]any{"DeviceID": int64(6), "Properties": map[string]any{"SerialNumber": "phone", "ConnectionType": "USB"}})
			}
			send(conn, 1, map[string]any{"DeviceList": list})
			return
		}
		if msg["DeviceID"] != int64(6) {
			t.Errorf("wrong device: %v", msg)
		}
		send(conn, 1, map[string]any{"MessageType": "Result", "Number": int64(0)})
	})
	conn, err := c.ConnectTarget(context.Background(), "phone", "USB", 7100)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
}
