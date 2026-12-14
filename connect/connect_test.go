package connect

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/naru-jpn/rein/adb"
	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/android"
	"github.com/naru-jpn/rein/internal/testpipe"
	"github.com/naru-jpn/rein/ios"
	"github.com/naru-jpn/rein/usbmux"
)

func fakeADBDevices(t *testing.T, lines string) *adb.Client {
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
				var hex [4]byte
				if _, err := io.ReadFull(r, hex[:]); err != nil {
					return
				}
				n, _ := strconv.ParseUint(string(hex[:]), 16, 32)
				svc := make([]byte, n)
				io.ReadFull(r, svc)
				fmt.Fprintf(conn, "OKAY%04x%s", len(lines), lines)
			}()
		}
	}()
	return &adb.Client{Dial: ln.Dial}
}

func failingMux() *usbmux.Client {
	return &usbmux.Client{
		Dial: func(ctx context.Context) (net.Conn, error) {
			return nil, errors.New("usbmuxd unavailable")
		},
	}
}

func TestResolveSingleZeroAndMultipleDevices(t *testing.T) {
	optsZero := Options{
		Android: android.Options{ADB: fakeADBDevices(t, "")},
		IOS:     ios.Options{Mux: failingMux()},
	}
	if _, err := Resolve(context.Background(), "", optsZero); !errors.Is(err, ErrNotFound) {
		t.Fatalf("0 devices: got %v, want ErrNotFound", err)
	}

	// A single result is usable even if the other discovery service failed.
	optsOne := Options{
		Android: android.Options{ADB: fakeADBDevices(t, "emulator-5554 device model:Pixel\n")},
		IOS:     ios.Options{Mux: failingMux()},
	}
	e, err := Resolve(context.Background(), "", optsOne)
	if err != nil {
		t.Fatal(err)
	}
	if e.Serial != "emulator-5554" || e.Platform != agent.PlatformAndroid {
		t.Fatalf("resolved = %+v", e)
	}

	optsTwo := Options{
		Android: android.Options{ADB: fakeADBDevices(t, "emulator-5554 device\nemulator-5556 device\n")},
		IOS:     ios.Options{Mux: failingMux()},
	}
	if _, err := Resolve(context.Background(), "", optsTwo); err == nil || !strings.Contains(err.Error(), "2 devices found") {
		t.Fatalf("2 devices without -d: got %v", err)
	}
	e2, err := Resolve(context.Background(), "emulator-5556", optsTwo)
	if err != nil || e2.Serial != "emulator-5556" {
		t.Fatalf("explicit resolve: %+v, %v", e2, err)
	}
}

func TestOptionsPreservesNestedWhenTopLevelIsZero(t *testing.T) {
	opts := Options{
		Android: android.Options{Port: 7101, Detach: true},
		IOS:     ios.Options{Port: 7102, Detach: true},
	}
	if a := opts.android(); a.Port != 7101 || !a.Detach {
		t.Errorf("android opts overwritten by zero top-level: %+v", a)
	}
	if i := opts.ios(); i.Port != 7102 || !i.Detach {
		t.Errorf("ios opts overwritten by zero top-level: %+v", i)
	}
	opts.Port = 7200
	if a := opts.android(); a.Port != 7200 {
		t.Errorf("top-level Port should override nested: got %d", a.Port)
	}
}
