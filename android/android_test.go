package android

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/naru-jpn/rein/adb"
	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/internal/testpipe"
)

func TestFindAgentAPK(t *testing.T) {
	repoRoot := t.TempDir()
	apk := filepath.Join(repoRoot, "agents", "android", "app", "build", "outputs", "apk", "debug", "app-debug.apk")
	if err := os.MkdirAll(filepath.Dir(apk), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(apk, []byte("apk"), 0o644); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(repoRoot, "bin")
	outsideDir := t.TempDir()

	if got, err := findAgentAPK("/explicit/app.apk", "/env/app.apk", outsideDir); err != nil || got != "/explicit/app.apk" {
		t.Fatalf("explicit: got %q, %v", got, err)
	}
	if got, err := findAgentAPK("", "/env/app.apk", outsideDir); err != nil || got != "/env/app.apk" {
		t.Fatalf("env: got %q, %v", got, err)
	}
	// Search from the executable even outside the checkout.
	if got, err := findAgentAPK("", "", outsideDir, binDir); err != nil || got != apk {
		t.Fatalf("executable fallback: got %q, %v; want %q", got, err, apk)
	}
	if _, err := findAgentAPK("", "", outsideDir); err == nil {
		t.Fatal("expected not-found error")
	}
}

func TestDevicesAndConnectReusesRunningAgent(t *testing.T) {
	agentDial, _ := testpipe.ServeHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			w.Write([]byte(`{"ready":true,"platform":"android","agentVersion":"` + agent.Version + `"}`))
		case "/info":
			w.Write([]byte(`{"platform":"android","model":"Pixel","screen":{"width":1080,"height":2400,"scale":1}}`))
		}
	}))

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
					switch string(svc) {
					case "host:devices-l":
						body := "emulator-5554 device model:Pixel_8\nR58M unauthorized\n"
						fmt.Fprintf(conn, "OKAY%04x%s", len(body), body)
						return
					case "host:transport:emulator-5554":
						conn.Write([]byte("OKAY"))
					case "tcp:7100":
						conn.Write([]byte("OKAY"))
						agConn, err := agentDial(context.Background())
						if err != nil {
							return
						}
						defer agConn.Close()
						go io.Copy(agConn, conn)
						io.Copy(conn, agConn)
						return
					default:
						fmt.Fprintf(conn, "FAIL%04x%s", 3, "err")
						return
					}
				}
			}()
		}
	}()

	adbClient := &adb.Client{Dial: ln.Dial}
	targets, err := Devices(context.Background(), adbClient)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 || targets[0].Kind != Emulator || targets[1].Kind != RealDevice {
		t.Fatalf("targets = %+v", targets)
	}

	if _, err := Connect(context.Background(), targets[1], Options{ADB: adbClient}); err == nil || !strings.Contains(err.Error(), "unauthorized") {
		t.Fatalf("expected unauthorized error, got %v", err)
	}

	// Reuse a compatible running agent without reinstalling it.
	dev, err := Connect(context.Background(), targets[0], Options{ADB: adbClient})
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	info, err := dev.Agent.Info(context.Background())
	if err != nil || info.Model != "Pixel" {
		t.Fatalf("info = %+v, %v", info, err)
	}
}
