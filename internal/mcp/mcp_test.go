package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/connect"
	"github.com/naru-jpn/rein/device"
	"github.com/naru-jpn/rein/internal/testpipe"
)

func TestMCPServeTools(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 40, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 40; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 50, G: 100, B: 150, A: 255})
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 75}); err != nil {
		t.Fatal(err)
	}
	sampleJPG := jpgBuf.Bytes()

	var tapped bool
	s := New(connect.Options{}, "DEV-1")
	s.listFn = func(ctx context.Context, opts connect.Options) ([]connect.Entry, error) {
		return []connect.Entry{{Serial: "DEV-1", Platform: "ios", Kind: "simulator"}}, nil
	}
	s.openFn = func(ctx context.Context, serial string, opts connect.Options) (*connect.Handle, error) {
		dial, _ := testpipe.ServeHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/info":
				w.Write([]byte(`{"platform":"ios","screen":{"width":200,"height":400,"scale":2}}`))
			case "/tree":
				w.Write([]byte(`{"type":"Application","visible":true,"enabled":true,"frame":{"x":0,"y":0,"width":200,"height":400},"children":[{"type":"Button","role":"tap","text":"OK","visible":true,"enabled":true,"frame":{"x":10,"y":20,"width":80,"height":40}}]}`))
			case "/screenshot":
				w.Header().Set("Content-Type", "image/jpeg")
				w.Write(sampleJPG)
			case "/input/tap":
				tapped = true
				w.Write([]byte(`{}`))
			}
		}))
		d := device.New(serial, agent.NewClient(dial), nil)
		d.Timeout = 200 * time.Millisecond
		d.PollInterval = 10 * time.Millisecond
		return &connect.Handle{Device: d}, nil
	}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"rein_devices","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"rein_screenshot","arguments":{"annotate":true}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"rein_tap","arguments":{"selector":"text=OK"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"no_such_tool","arguments":{}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := s.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 6 {
		t.Fatalf("got %d responses, want 6 (notification must produce no response):\n%s", len(lines), out.String())
	}

	// id=1 initialize
	if !strings.Contains(lines[0], `"name":"rein"`) {
		t.Errorf("initialize response = %s", lines[0])
	}
	// id=2 tools/list
	if !strings.Contains(lines[1], `"rein_screenshot"`) || !strings.Contains(lines[1], `"rein_wait_visual_stable"`) {
		t.Errorf("tools/list missing expected tools: %s", lines[1])
	}
	// id=3 rein_devices
	if !strings.Contains(lines[2], `DEV-1`) {
		t.Errorf("rein_devices response = %s", lines[2])
	}
	// id=4 rein_screenshot returns base64 image/jpeg
	var shotResp struct {
		Result toolResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[3]), &shotResp); err != nil {
		t.Fatalf("unmarshal screenshot resp: %v", err)
	}
	if shotResp.Result.IsError || len(shotResp.Result.Content) != 1 || shotResp.Result.Content[0].Type != "image" || shotResp.Result.Content[0].MimeType != "image/jpeg" {
		t.Fatalf("unexpected screenshot result: %+v", shotResp.Result)
	}
	raw, err := base64.StdEncoding.DecodeString(shotResp.Result.Content[0].Data)
	if err != nil || len(raw) < 2 || raw[0] != 0xff || raw[1] != 0xd8 {
		t.Fatalf("screenshot image data is not valid JPEG")
	}
	// id=5 rein_tap
	if !tapped {
		t.Error("expected rein_tap to invoke /input/tap")
	}
	// id=6 unknown tool -> isError: true
	if !strings.Contains(lines[5], `"isError":true`) {
		t.Errorf("unknown tool should set isError:true, got %s", lines[5])
	}
}
