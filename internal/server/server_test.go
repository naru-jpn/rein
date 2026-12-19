package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/connect"
	"github.com/naru-jpn/rein/device"
	"github.com/naru-jpn/rein/internal/testpipe"
	"github.com/naru-jpn/rein/ios"
)

func newTestHandle(t *testing.T, handler http.Handler, onClose func()) (*connect.Handle, func()) {
	t.Helper()
	dial, stop := testpipe.ServeHTTP(t, handler)
	d := device.New("DEV-1", agent.NewClient(dial), func() error {
		if onClose != nil {
			onClose()
		}
		return nil
	})
	d.Timeout = 80 * time.Millisecond
	d.PollInterval = 10 * time.Millisecond
	return &connect.Handle{Device: d}, stop
}

func doReq(t *testing.T, h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, "http://127.0.0.1:7200"+target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, "http://127.0.0.1:7200"+target, nil)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decoding error body %q: %v", rec.Body.String(), err)
	}
	return env.Error.Code
}

func TestServerEndpointsAfterAndErrorCodes(t *testing.T) {
	var installed string
	s := New(connect.Options{})
	s.listFn = func(ctx context.Context, opts connect.Options) ([]connect.Entry, error) {
		return []connect.Entry{{Serial: "DEV-1", Platform: "ios", Kind: "simulator"}}, nil
	}
	s.installFn = func(ctx context.Context, serial, path string, opts connect.Options) error {
		installed = serial + ":" + path
		return nil
	}
	s.openFn = func(ctx context.Context, serial string, opts connect.Options) (*connect.Handle, error) {
		if serial != "DEV-1" {
			return nil, connect.ErrNotFound
		}
		h, _ := newTestHandle(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/status":
				w.Write([]byte(`{"ready":true,"platform":"ios","agentVersion":"` + agent.Version + `","currentApp":"com.example"}`))
			case "/info":
				w.Write([]byte(`{"platform":"ios","screen":{"width":400,"height":900,"scale":3}}`))
			case "/screenshot":
				w.Header().Set("Content-Type", "image/png")
				w.Write([]byte("PNG-BYTES"))
			case "/tree":
				app := r.URL.Query().Get("app")
				if app == "" {
					app = "default"
				}
				w.Write([]byte(`{"type":"Application","id":"` + app + `","visible":true,"enabled":true,"frame":{"x":0,"y":0,"width":400,"height":900},"children":[{"type":"Button","role":"tap","text":"Save","visible":true,"enabled":true,"frame":{"x":20,"y":40,"width":100,"height":40}}]}`))
			case "/input/tap":
				w.Write([]byte(`{}`))
			case "/input/gesture":
				w.WriteHeader(501)
				w.Write([]byte(`{"error":{"code":"unsupported","message":"no private API"}}`))
			}
		}), nil)
		return h, nil
	}
	mux := s.Handler()

	// GET /devices
	if rec := doReq(t, mux, "GET", "/devices", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "DEV-1") {
		t.Fatalf("GET /devices = %d %s", rec.Code, rec.Body.String())
	}

	if rec := doReq(t, mux, "POST", "/devices/DEV-1/install", `{}`); rec.Code != 400 || errorCode(t, rec) != "bad_request" {
		t.Fatalf("install missing path = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(t, mux, "POST", "/devices/DEV-1/install", `{"path":"/tmp/a.app"}`); rec.Code != 200 || installed != "DEV-1:/tmp/a.app" {
		t.Fatalf("install = %d %s (installed=%q)", rec.Code, rec.Body.String(), installed)
	}

	// GET /tree?app=...
	if rec := doReq(t, mux, "GET", "/devices/DEV-1/tree?app=com.other", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "com.other") {
		t.Fatalf("tree?app = %d %s", rec.Code, rec.Body.String())
	}

	if rec := doReq(t, mux, "GET", "/devices/DEV-1/screenshot", ""); rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), []byte("PNG-BYTES")) {
		t.Fatalf("screenshot = %d %q", rec.Code, rec.Body.Bytes())
	}

	// POST /tap?after=elements&quietMs=20
	rec := doReq(t, mux, "POST", "/devices/DEV-1/tap?after=elements&quietMs=20", `{"selector":"text=Save"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"after"`) || !strings.Contains(rec.Body.String(), `"stable":true`) {
		t.Fatalf("tap?after=elements = %d %s", rec.Code, rec.Body.String())
	}

	if r := doReq(t, mux, "POST", "/devices/DEV-1/scroll-to", `{"selector":"text=Save","direction":"sideways"}`); r.Code != 400 || errorCode(t, r) != "bad_request" {
		t.Errorf("bad scroll direction = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(t, mux, "POST", "/devices/DEV-1/find", `{"selector":"text=Missing"}`); r.Code != 404 || errorCode(t, r) != "not_found" {
		t.Errorf("missing element = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(t, mux, "POST", "/devices/UNKNOWN/info", ""); r.Code != 404 && doReq(t, mux, "GET", "/devices/UNKNOWN/info", "").Code != 404 {
		t.Errorf("missing device should be 404")
	}
	if r := doReq(t, mux, "POST", "/devices/DEV-1/wait-gone", `{"selector":"text=Save"}`); r.Code != 408 || errorCode(t, r) != "timeout" {
		t.Errorf("wait-gone timeout = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(t, mux, "POST", "/devices/DEV-1/shell", `{"command":"ls"}`); r.Code != 501 || errorCode(t, r) != "unsupported" {
		t.Errorf("shell on iOS = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(t, mux, "POST", "/devices/DEV-1/gesture", `{"pointers":[]}`); r.Code != 501 || errorCode(t, r) != "unsupported" {
		t.Errorf("agent 501 = %d %s", r.Code, r.Body.String())
	}
}

func TestServerReconnectsOnBrokenConnectionAndSerializesConcurrentOps(t *testing.T) {
	var opens atomic.Int32
	var closes atomic.Int32
	var stopCurrent func()
	var mu sync.Mutex

	s := New(connect.Options{})
	s.openFn = func(ctx context.Context, serial string, opts connect.Options) (*connect.Handle, error) {
		opens.Add(1)
		h, stop := newTestHandle(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"type":"Application","visible":true,"enabled":true,"frame":{"x":0,"y":0,"width":100,"height":100},"children":[{"type":"Button","role":"tap","text":"OK","visible":true,"enabled":true,"frame":{"x":10,"y":10,"width":20,"height":20}}]}`))
		}), func() { closes.Add(1) })
		mu.Lock()
		stopCurrent = stop
		mu.Unlock()
		return h, nil
	}
	mux := s.Handler()

	if r := doReq(t, mux, "GET", "/devices/DEV-1/tree", ""); r.Code != 200 {
		t.Fatalf("first request = %d %s", r.Code, r.Body.String())
	}
	if opens.Load() != 1 {
		t.Fatalf("opens = %d, want 1", opens.Load())
	}

	// Concurrent requests share one connection.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r := doReq(t, mux, "POST", "/devices/DEV-1/find", `{"selector":"text=OK"}`); r.Code != 200 {
				t.Errorf("concurrent find = %d", r.Code)
			}
		}()
	}
	wg.Wait()
	if opens.Load() != 1 {
		t.Fatalf("opens after concurrent requests = %d, want 1", opens.Load())
	}

	// Simulate a disconnect during a wait.
	mu.Lock()
	stopCurrent()
	mu.Unlock()
	if r := doReq(t, mux, "POST", "/devices/DEV-1/wait", `{"selector":"text=OK"}`); r.Code != 500 || errorCode(t, r) != "internal" {
		t.Fatalf("broken agent during wait = %d %s; want 500 internal", r.Code, r.Body.String())
	}
	if closes.Load() != 1 {
		t.Fatalf("closes = %d, want 1", closes.Load())
	}

	// The next request must reconnect.
	if r := doReq(t, mux, "POST", "/devices/DEV-1/find", `{"selector":"text=OK"}`); r.Code != 200 {
		t.Fatalf("reconnect request = %d %s", r.Code, r.Body.String())
	}
	if opens.Load() != 2 {
		t.Fatalf("opens after reconnect = %d, want 2", opens.Load())
	}
}

func TestIsLoopbackAddrAndNonLoopbackGuard(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:7200", "localhost:7200", "[::1]:7200"} {
		if !IsLoopbackAddr(addr) {
			t.Errorf("IsLoopbackAddr(%q) = false, want true", addr)
		}
	}
	for _, addr := range []string{"0.0.0.0:7200", ":7200", "[::]:7200", "192.168.1.10:7200", "bad-addr"} {
		if IsLoopbackAddr(addr) {
			t.Errorf("IsLoopbackAddr(%q) = true, want false", addr)
		}
	}
	s := New(connect.Options{})
	if err := s.ListenAndServe(context.Background(), "0.0.0.0:7200"); err == nil || !strings.Contains(err.Error(), "-allow-remote") {
		t.Fatalf("expected non-loopback refusal error, got %v", err)
	}
}

func TestServerSecurityGuards(t *testing.T) {
	s := New(connect.Options{})
	s.Token = "s3cr3t"
	s.listFn = func(ctx context.Context, opts connect.Options) ([]connect.Entry, error) {
		return []connect.Entry{}, nil
	}
	mux := s.Handler()

	// Reject requests bearing a browser Origin.
	r := httptest.NewRequest("GET", "http://127.0.0.1:7200/devices", nil)
	r.Header.Set("Origin", "https://evil.example")
	r.Header.Set("Authorization", "Bearer s3cr3t")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	if rec.Code != 403 || errorCode(t, rec) != codeForbidden {
		t.Fatalf("Origin request = %d %s, want 403 forbidden", rec.Code, rec.Body.String())
	}

	// Reject non-loopback hosts.
	r = httptest.NewRequest("GET", "http://evil.example:7200/devices", nil)
	r.Header.Set("Authorization", "Bearer s3cr3t")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	if rec.Code != 403 || errorCode(t, rec) != codeForbidden {
		t.Fatalf("DNS rebinding Host = %d %s, want 403 forbidden", rec.Code, rec.Body.String())
	}

	r = httptest.NewRequest("GET", "http://localhost:7200/devices", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	if rec.Code != 401 || errorCode(t, rec) != codeUnauthorized {
		t.Fatalf("missing token = %d %s, want 401 unauthorized", rec.Code, rec.Body.String())
	}

	for _, host := range []string{"localhost:7200", "[::1]:7200"} {
		r = httptest.NewRequest("GET", "http://"+host+"/devices", nil)
		r.Header.Set("Authorization", "Bearer s3cr3t")
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		if rec.Code != 200 {
			t.Fatalf("valid request for %s = %d %s", host, rec.Code, rec.Body.String())
		}
	}

	r = httptest.NewRequest("POST", "http://127.0.0.1:7200/devices/DEV-1/install", strings.NewReader(`{}`))
	r.ContentLength = maxBodyBytes + 1
	r.Header.Set("Authorization", "Bearer s3cr3t")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	if rec.Code != 400 || errorCode(t, rec) != agent.CodeBadRequest {
		t.Fatalf("oversized body = %d %s, want 400 bad_request", rec.Code, rec.Body.String())
	}
}

func TestServerScreenshotOptionsAndWaitVisualStable(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 10, G: 20, B: 30, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	samplePNG := pngBuf.Bytes()

	var lastShotQuery string
	s := New(connect.Options{})
	s.openFn = func(ctx context.Context, serial string, opts connect.Options) (*connect.Handle, error) {
		h, _ := newTestHandle(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/info":
				w.Write([]byte(`{"platform":"ios","screen":{"width":200,"height":200,"scale":2}}`))
			case "/screenshot":
				lastShotQuery = r.URL.RawQuery
				w.Header().Set("Content-Type", "image/png")
				w.Write(samplePNG)
			case "/tree":
				w.Write([]byte(`{"type":"Application","visible":true,"enabled":true,"frame":{"x":0,"y":0,"width":200,"height":200},"children":[{"type":"Button","role":"tap","text":"OK","visible":true,"enabled":true,"frame":{"x":10,"y":10,"width":80,"height":30}}]}`))
			}
		}), nil)
		return h, nil
	}
	mux := s.Handler()

	rec := doReq(t, mux, "GET", "/devices/DEV-1/screenshot?logical=1&annotate=1&grid=50", "")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("screenshot(annotate+grid) = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := png.Decode(bytes.NewReader(rec.Body.Bytes())); err != nil {
		t.Fatalf("annotated screenshot is not valid PNG: %v", err)
	}
	if !strings.Contains(lastShotQuery, "scale=0.5000") {
		t.Errorf("lastShotQuery = %q, want scale=0.5000", lastShotQuery)
	}

	rec = doReq(t, mux, "GET", "/devices/DEV-1/screenshot?grid=-5", "")
	if rec.Code != 400 || errorCode(t, rec) != agent.CodeBadRequest {
		t.Fatalf("bad grid = %d %s, want 400 bad_request", rec.Code, rec.Body.String())
	}

	rec = doReq(t, mux, "POST", "/devices/DEV-1/wait-visual-stable", `{"quietMs":20}`)
	if rec.Code != 200 {
		t.Fatalf("wait-visual-stable = %d %s, want 200", rec.Code, rec.Body.String())
	}

	rec = doReq(t, mux, "POST", "/devices/DEV-1/wait-visual-stable", `{"quietMs":-1}`)
	if rec.Code != 400 || errorCode(t, rec) != agent.CodeBadRequest {
		t.Fatalf("negative quietMs = %d %s, want 400 bad_request", rec.Code, rec.Body.String())
	}

	rec = doReq(t, mux, "GET", "/devices/DEV-1/screenshot?format=jpeg&quality=60&annotate=1", "")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("jpeg screenshot = %d ct=%q %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if _, err := jpeg.Decode(bytes.NewReader(rec.Body.Bytes())); err != nil {
		t.Fatalf("jpeg decode failed: %v", err)
	}
}

func TestServerProxyHTTPAndWebSocket(t *testing.T) {
	// Emulate a device-local HTTP and WebSocket service.
	dialBackend, _ := testpipe.ServeHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "no hijack", 500)
				return
			}
			conn, rw, err := hj.Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
			_ = rw.Flush()
			_, _ = io.Copy(conn, rw) // Echo the stream.
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"path":"` + r.URL.Path + `","q":"` + r.URL.RawQuery + `"}`))
	}))

	var dialedPort int
	s := New(connect.Options{})
	s.openFn = func(ctx context.Context, serial string, opts connect.Options) (*connect.Handle, error) {
		h, _ := newTestHandle(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{}`))
		}), nil)
		h.DialPortFunc = func(ctx context.Context, port int) (net.Conn, error) {
			dialedPort = port
			return dialBackend(ctx)
		}
		return h, nil
	}
	mux := withRequestLog(s.Handler())

	rec := doReq(t, mux, "GET", "/devices/DEV-1/proxy/8765/v1/state?foo=bar", "")
	if rec.Code != 200 || dialedPort != 8765 || !strings.Contains(rec.Body.String(), `"/v1/state"`) || !strings.Contains(rec.Body.String(), `"foo=bar"`) {
		t.Fatalf("http proxy = %d port=%d body=%s", rec.Code, dialedPort, rec.Body.String())
	}

	rec = doReq(t, mux, "GET", "/devices/DEV-1/proxy/99999/v1/state", "")
	if rec.Code != 400 || errorCode(t, rec) != agent.CodeBadRequest {
		t.Fatalf("bad port = %d %s, want 400", rec.Code, rec.Body.String())
	}

	dialProxy, _ := testpipe.ServeHTTP(t, mux)
	conn, err := dialProxy(context.Background())
	if err != nil {
		t.Fatalf("dialProxy: %v", err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("GET /devices/DEV-1/proxy/8765/v1/bridge HTTP/1.1\r\nHost: 127.0.0.1:7200\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n"))
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "101") {
		t.Fatalf("ws upgrade status = %q err=%v", statusLine, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("reading upgrade headers: %v", err)
		}
		if line == "\r\n" {
			break
		}
	}
	_, _ = conn.Write([]byte("ping-realtime\n"))
	echo, err := br.ReadString('\n')
	if err != nil || echo != "ping-realtime\n" {
		t.Fatalf("ws echo = %q err=%v, want ping-realtime", echo, err)
	}
}

func TestServerObserveAndAfterChangedCurrentApp(t *testing.T) {
	var rawPNG bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 200, 400))
	for y := 0; y < 400; y++ {
		for x := 0; x < 200; x++ {
			img.Set(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	if err := png.Encode(&rawPNG, img); err != nil {
		t.Fatal(err)
	}

	var treeCalls atomic.Int32
	var tapped atomic.Bool

	s := New(connect.Options{})
	s.openFn = func(ctx context.Context, serial string, opts connect.Options) (*connect.Handle, error) {
		h, _ := newTestHandle(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/info":
				w.Write([]byte(`{"platform":"android","screen":{"width":200,"height":400,"scale":1}}`))
			case "/tree":
				treeCalls.Add(1)
				label := "Wi-Fi OFF"
				if tapped.Load() {
					label = "Wi-Fi ON"
				}
				w.Write([]byte(`{"type":"hierarchy","visible":true,"children":[{"type":"Button","role":"tap","text":"` + label + `","visible":true,"enabled":true,"frame":{"x":10,"y":20,"width":100,"height":40},"attrs":{"package":"com.android.settings"}}]}`))
			case "/screenshot":
				if r.URL.Query().Get("format") == "jpeg" {
					var buf bytes.Buffer
					_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 75})
					w.Header().Set("Content-Type", "image/jpeg")
					w.Write(buf.Bytes())
					return
				}
				w.Header().Set("Content-Type", "image/png")
				w.Write(rawPNG.Bytes())
			case "/input/tap":
				// Only the first action changes the screen.
				tapped.Store(true)
				w.Write([]byte(`{}`))
			default:
				w.WriteHeader(404)
			}
		}), nil)
		h.PollInterval = 5 * time.Millisecond
		return h, nil
	}
	mux := s.Handler()

	// Reuse one hierarchy for the summary and screenshot.
	rec := doReq(t, mux, "GET", "/devices/DEV-1/observe?annotate=1&logical=1&format=jpeg&quality=75", "")
	if rec.Code != 200 {
		t.Fatalf("observe = %d %s", rec.Code, rec.Body.String())
	}
	if got := treeCalls.Load(); got != 1 {
		t.Fatalf("observe called /tree %d times, want 1", got)
	}
	var obsResp struct {
		Value struct {
			Elements   []device.Element `json:"elements"`
			Screenshot string           `json:"screenshot"`
			MediaType  string           `json:"mediaType"`
			CurrentApp string           `json:"currentApp"`
		} `json:"value"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &obsResp); err != nil {
		t.Fatalf("unmarshal observe: %v", err)
	}
	if len(obsResp.Value.Elements) != 1 || obsResp.Value.Elements[0].Text != "Wi-Fi OFF" {
		t.Fatalf("observe elements = %+v", obsResp.Value.Elements)
	}
	if obsResp.Value.MediaType != "image/jpeg" || obsResp.Value.CurrentApp != "com.android.settings" {
		t.Fatalf("observe mediaType=%q currentApp=%q", obsResp.Value.MediaType, obsResp.Value.CurrentApp)
	}
	imgBytes, err := base64.StdEncoding.DecodeString(obsResp.Value.Screenshot)
	if err != nil {
		t.Fatalf("decode screenshot base64: %v", err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(imgBytes)); err != nil {
		t.Fatalf("observe screenshot is not valid JPEG: %v", err)
	}

	rec = doReq(t, mux, "POST", "/devices/DEV-1/tap?after=elements&quietMs=15", `{"x":50,"y":40}`)
	if rec.Code != 200 {
		t.Fatalf("tap 1 = %d %s", rec.Code, rec.Body.String())
	}
	var afterResp struct {
		After struct {
			Stable     bool   `json:"stable"`
			Changed    *bool  `json:"changed"`
			CurrentApp string `json:"currentApp"`
		} `json:"after"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &afterResp); err != nil {
		t.Fatalf("unmarshal tap 1: %v", err)
	}
	if !afterResp.After.Stable || afterResp.After.Changed == nil || !*afterResp.After.Changed {
		t.Fatalf("tap 1 after = %+v, want stable=true changed=true", afterResp.After)
	}
	if afterResp.After.CurrentApp != "com.android.settings" {
		t.Fatalf("tap 1 currentApp = %q, want com.android.settings", afterResp.After.CurrentApp)
	}

	rec = doReq(t, mux, "POST", "/devices/DEV-1/tap?after=elements&quietMs=15", `{"x":50,"y":40}`)
	if rec.Code != 200 {
		t.Fatalf("tap 2 = %d %s", rec.Code, rec.Body.String())
	}
	afterResp.After.Changed = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &afterResp); err != nil {
		t.Fatalf("unmarshal tap 2: %v", err)
	}
	if !afterResp.After.Stable || afterResp.After.Changed == nil || *afterResp.After.Changed {
		t.Fatalf("tap 2 after = %+v, want stable=true changed=false", afterResp.After)
	}
}

func TestIOSRedialOnlyReplaysReads(t *testing.T) {
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{"GET", "info", "", 2},
		{"GET", "status", "", 2},
		{"POST", "tap", `{"x":12,"y":16}`, 1},
	} {
		t.Run(tc.path, func(t *testing.T) {
			var attempts atomic.Int32
			s := New(connect.Options{})
			defer s.closeAll()
			s.openFn = func(ctx context.Context, serial string, opts connect.Options) (*connect.Handle, error) {
				c := agent.NewClient(func(context.Context) (net.Conn, error) {
					attempts.Add(1)
					return nil, io.EOF
				})
				d := device.New(serial, c, nil)
				return &connect.Handle{Device: d, IOS: &ios.Device{Device: d}}, nil
			}
			res := doReq(t, s.Handler(), tc.method, "/devices/phone/"+tc.path, tc.body)
			if res.Code != 500 || int(attempts.Load()) != tc.want {
				t.Fatalf("status %d attempts %d", res.Code, attempts.Load())
			}
		})
	}
}
