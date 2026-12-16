package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/connect"
	"github.com/naru-jpn/rein/device"
)

func metadataServer(t *testing.T, handler http.HandlerFunc) http.Handler {
	s := New(connect.Options{})
	s.openFn = func(context.Context, string, connect.Options) (*connect.Handle, error) {
		h, _ := newTestHandle(t, handler, nil)
		return h, nil
	}
	t.Cleanup(s.closeAll)
	return s.Handler()
}

func TestMetadataReads(t *testing.T) {
	var calls, checks atomic.Int32
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 80, 80))); err != nil {
		t.Fatal(err)
	}
	mux := metadataServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			checks.Add(1)
			w.Write([]byte(`{"ready":true,"features":["freshTree"]}`))
		case "/tree":
			calls.Add(1)
			ack := ""
			if r.URL.Query().Get("fresh") == "1" {
				ack = `"fresh":true,`
			}
			w.Write([]byte(`{` + ack + `"type":"hierarchy","frame":{"width":80,"height":80},"children":[
                {"type":"Window","window":{"layer":0,"active":false,"focused":false,"displayId":0},"children":[
                {"type":"Button","id":"ok","drawingOrder":0,"role":"tap","visible":true,"enabled":true,"frame":{"width":40,"height":40},"attrs":{"package":"example"}}]},
                {"type":"Window","window":{"layer":1},"visible":true}
            ]}`))
		case "/screenshot":
			w.Header().Set("Content-Type", "image/png")
			w.Write(img.Bytes())
		default:
			t.Errorf("unexpected agent route %s", r.URL.Path)
			w.WriteHeader(400)
		}
	})
	for _, path := range []string{"observe", "elements", "tree", "observe?include=hierarchy", "observe?include=hierarchy&selector=id%3Dok&annotate=1"} {
		for _, fresh := range []bool{false, true} {
			url := "/devices/DEV-1/" + path
			if fresh {
				if strings.Contains(url, "?") {
					url += "&"
				} else {
					url += "?"
				}
				url += "fresh=1"
			}
			before, statusBefore := calls.Load(), checks.Load()
			rec := doReq(t, mux, "GET", url, "")
			var env struct {
				Fresh *bool           `json:"fresh"`
				Value json.RawMessage `json:"value"`
			}
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &env) != nil || (env.Fresh != nil) != fresh || (fresh && !*env.Fresh) {
				t.Fatalf("%s: %s", url, rec.Body.String())
			}
			if calls.Load() != before+1 || (checks.Load() != statusBefore) != fresh {
				t.Fatalf("unexpected requests %s", url)
			}
			if bytes.Contains(env.Value, []byte(`"fresh"`)) {
				t.Fatal("agent acknowledgement leaked into value")
			}
			if strings.Contains(path, "include=") {
				var o device.Observation
				if err := json.Unmarshal(env.Value, &o); err != nil {
					t.Fatal(err)
				}
				n := o.Source(0)
				if n == nil || n.ID != "ok" || n.DrawingOrder == nil || *n.DrawingOrder != 0 || len(o.Hierarchy.Children) != 2 {
					t.Fatalf("bad mapping %s", url)
				}
				win := o.Hierarchy.Children[0].Window
				if win == nil || win.Layer == nil || *win.Layer != 0 || win.Active == nil || *win.Active || win.Focused == nil || *win.Focused || win.DisplayID == nil || *win.DisplayID != 0 {
					t.Fatal("zero or false lost")
				}
			} else if bytes.Contains(env.Value, []byte(`"nodePath":`)) || bytes.Contains(env.Value, []byte(`"hierarchy":`)) {
				t.Fatal("ordinary shape changed")
			}
		}
	}
}

func TestFreshFailureNeverFallsBack(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   int
		code   string
	}{
		{"legacy", 200, "{}", 501, agent.CodeUnsupported},
		{"missing", 200, `{"type":"root"}`, 500, agent.CodeInternal},
		{"false", 200, `{"fresh":false}`, 500, agent.CodeInternal},
		{"failed", 500, `{"error":{"code":"internal","message":"reset failed"}}`, 500, agent.CodeInternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads atomic.Int32
			mux := metadataServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/status":
					if tc.name == "legacy" {
						w.Write([]byte(`{"ready":true}`))
						return
					}
					w.Write([]byte(`{"ready":true,"features":["freshTree"]}`))
				case "/tree":
					if r.URL.Query().Get("fresh") != "1" || tc.name == "legacy" {
						t.Error("unexpected tree request")
					}
					reads.Add(1)
					w.WriteHeader(tc.status)
					w.Write([]byte(tc.body))
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					w.WriteHeader(400)
				}
			})
			for _, view := range []string{"tree", "elements", "observe"} {
				rec := doReq(t, mux, "GET", "/devices/DEV-1/"+view+"?fresh=1", "")
				if rec.Code != tc.want || errorCode(t, rec) != tc.code {
					t.Fatalf("%s: %s", view, rec.Body.String())
				}
			}
			if tc.name != "legacy" && reads.Load() != 3 {
				t.Fatal("retried or skipped a read")
			}
		})
	}
}

func TestInvalidTreeReadOptions(t *testing.T) {
	mux := metadataServer(t, func(http.ResponseWriter, *http.Request) { t.Error("invalid request reached agent") })
	for _, path := range []string{"tree?fresh=", "elements?fresh=yes", "observe?fresh=1&fresh=0", "observe?include=bad", "tree?include=hierarchy", "observe?include=hierarchy&include=hierarchy", "observe?fresh=%zz"} {
		if rec := doReq(t, mux, "GET", "/devices/DEV-1/"+path, ""); rec.Code != 400 {
			t.Errorf("%s returned %d", path, rec.Code)
		}
	}
}

// A replacement agent may have different capabilities on the same serial.
func TestFreshReadRechecksCapabilities(t *testing.T) {
	var status, trees atomic.Int32
	mux := metadataServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			if status.Add(1) == 1 {
				w.Write([]byte(`{"ready":true,"features":["freshTree"]}`))
			} else {
				w.Write([]byte(`{"ready":true}`))
			}
		case "/tree":
			trees.Add(1)
			w.Write([]byte(`{"type":"hierarchy","fresh":true}`))
		default:
			t.Errorf("unexpected operation %s", r.URL.Path)
		}
	})
	for _, want := range []int{200, 501} {
		rec := doReq(t, mux, "GET", "/devices/DEV-1/tree?fresh=1", "")
		if rec.Code != want {
			t.Fatalf("expected %d, got %s", want, rec.Body.String())
		}
	}
	if trees.Load() != 1 {
		t.Fatal("stale capability allowed another read")
	}
}
