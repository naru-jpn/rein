package adb

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/naru-jpn/rein/internal/testpipe"
)

// Serve fake ADB responses by service name.
func fakeServer(t *testing.T, handler func(service string, conn net.Conn) bool) *Client {
	t.Helper()
	ln := testpipe.Listen(t)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				r := bufio.NewReader(conn)
				for {
					var hex [4]byte
					if _, err := io.ReadFull(r, hex[:]); err != nil {
						return
					}
					n, _ := strconv.ParseUint(string(hex[:]), 16, 32)
					svc := make([]byte, n)
					io.ReadFull(r, svc)
					if !handler(string(svc), conn) {
						return
					}
				}
			}()
		}
	}()
	return &Client{Dial: ln.Dial}
}

func okay(conn net.Conn, payload string) {
	fmt.Fprintf(conn, "OKAY%04x%s", len(payload), payload)
}

func TestDevices(t *testing.T) {
	c := fakeServer(t, func(svc string, conn net.Conn) bool {
		if svc != "host:devices-l" {
			t.Errorf("service = %q", svc)
		}
		okay(conn, "emulator-5554          device product:sdk model:Pixel transport_id:1\nR58M     unauthorized usb:1-1 transport_id:2\n")
		return false
	})
	list, err := c.Devices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Serial != "emulator-5554" || list[0].Props["model"] != "Pixel" || list[1].State != "unauthorized" {
		t.Fatalf("got %+v", list)
	}
}

func TestShellV2(t *testing.T) {
	packet := func(id byte, data string) []byte {
		b := make([]byte, 5+len(data))
		b[0] = id
		binary.LittleEndian.PutUint32(b[1:], uint32(len(data)))
		copy(b[5:], data)
		return b
	}
	c := fakeServer(t, func(svc string, conn net.Conn) bool {
		switch svc {
		case "host:transport:SERIAL":
			conn.Write([]byte("OKAY"))
			return true
		case "shell,v2,raw:echo hi":
			conn.Write([]byte("OKAY"))
			conn.Write(packet(shellStdout, "hi\n"))
			conn.Write(packet(shellStderr, "warn"))
			conn.Write(packet(shellExit, "\x02"))
		default:
			fmt.Fprintf(conn, "FAIL%04x%s", len("unknown"), "unknown")
		}
		return false
	})
	res, err := c.Shell(context.Background(), "SERIAL", "echo hi")
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "hi\n" || res.Stderr != "warn" || res.ExitCode != 2 {
		t.Fatalf("got %+v", res)
	}
	if _, err := c.Shell(context.Background(), "OTHER", "x"); err == nil {
		t.Fatal("expected FAIL to become an error")
	}
}

func TestPush(t *testing.T) {
	local := filepath.Join(t.TempDir(), "test.apk")
	if err := os.WriteFile(local, []byte("apk-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	var gotData []byte
	c := fakeServer(t, func(svc string, conn net.Conn) bool {
		switch svc {
		case "host:transport:SERIAL":
			conn.Write([]byte("OKAY"))
			return true
		case "sync:":
			conn.Write([]byte("OKAY"))
			var hdr [8]byte
			for {
				if _, err := io.ReadFull(conn, hdr[:]); err != nil {
					return false
				}
				id := string(hdr[:4])
				n := binary.LittleEndian.Uint32(hdr[4:])
				if id == "DONE" {
					conn.Write([]byte("OKAY\x00\x00\x00\x00"))
					return false
				}
				buf := make([]byte, n)
				io.ReadFull(conn, buf)
				if id == "DATA" {
					gotData = append(gotData, buf...)
				}
			}
		}
		return false
	})
	if err := c.Push(context.Background(), "SERIAL", local, "/data/local/tmp/a.apk", 0o644); err != nil {
		t.Fatal(err)
	}
	if string(gotData) != "apk-bytes" {
		t.Fatalf("pushed %q, want %q", gotData, "apk-bytes")
	}
}
