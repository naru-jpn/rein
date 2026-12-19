// Package server exposes the HTTP API documented in docs/http-api.md.
package server

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/naru-jpn/rein/agent"
	"github.com/naru-jpn/rein/connect"
	"github.com/naru-jpn/rein/device"
)

// Server caches connections per device so slow startup on one
// device does not block requests for others.
type Server struct {
	opts connect.Options
	// AllowRemote permits non-loopback listeners and Host headers.
	AllowRemote bool
	// Token requires bearer authentication when nonempty.
	Token string
	// Tie device connections to the server lifetime.
	base context.Context
	mu   sync.Mutex
	open map[string]*conn

	// Tests can substitute discovery, installation and connection functions.
	openFn    func(ctx context.Context, serial string, opts connect.Options) (*connect.Handle, error)
	listFn    func(ctx context.Context, opts connect.Options) ([]connect.Entry, error)
	installFn func(ctx context.Context, serial, path string, opts connect.Options) error
}

// Initialize each connection once on first use.
type conn struct {
	once sync.Once
	h    *connect.Handle
	err  error

	// Serialize operations and Close for this device.
	opMu sync.Mutex
	dead bool
}

// New creates a server using opts for device connections.
func New(opts connect.Options) *Server {
	return &Server{opts: opts, base: context.Background(), open: map[string]*conn{}}
}

// IsLoopbackAddr reports whether an address binds to loopback.
func IsLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	return isLoopbackHost(host)
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isLoopbackHostHeader(hostHeader string) bool {
	if host, _, err := net.SplitHostPort(hostHeader); err == nil {
		return isLoopbackHost(host)
	}
	return isLoopbackHost(strings.Trim(hostHeader, "[]"))
}

// ListenAndServe serves until ctx is canceled. Remote listeners require AllowRemote.
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	if !IsLoopbackAddr(addr) {
		if !s.AllowRemote {
			return fmt.Errorf("server: refusing to listen on non-loopback address %q without -allow-remote (HTTP API has no authentication)", addr)
		}
		if s.Token == "" {
			log.Printf("rein: WARNING: serving unauthenticated HTTP API on non-loopback address %s (consider setting -token)", addr)
		}
	}
	s.base = ctx
	if s.opts.Logf == nil {
		s.opts.Logf = func(format string, args ...any) { log.Printf("rein: "+format, args...) }
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           withRequestLog(s.Handler()),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shut)
	}()
	log.Printf("rein: serving HTTP API on http://%s", ln.Addr())
	err = srv.Serve(ln)
	s.closeAll()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("server: underlying ResponseWriter does not support hijacking")
	}
	return h.Hijack()
}

func withRequestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.Printf("rein: %s %s -> %d (%s)", r.Method, r.URL.RequestURI(), rec.status, time.Since(start).Round(time.Millisecond))
	})
}

func (s *Server) openDevice(ctx context.Context, serial string, opts connect.Options) (*connect.Handle, error) {
	if s.openFn != nil {
		return s.openFn(ctx, serial, opts)
	}
	return connect.Open(ctx, serial, opts)
}

func (s *Server) listDevices(ctx context.Context, opts connect.Options) ([]connect.Entry, error) {
	if s.listFn != nil {
		return s.listFn(ctx, opts)
	}
	return connect.List(ctx, opts)
}

func (s *Server) installApp(ctx context.Context, serial, path string, opts connect.Options) error {
	if s.installFn != nil {
		return s.installFn(ctx, serial, path, opts)
	}
	return connect.Install(ctx, serial, path, opts)
}

func (s *Server) closeAll() {
	s.mu.Lock()
	conns := make([]*conn, 0, len(s.open))
	for serial, c := range s.open {
		conns = append(conns, c)
		delete(s.open, serial)
	}
	s.mu.Unlock()

	for _, c := range conns {
		c.once.Do(func() {}) // Wait for any pending connection attempt.
		c.opMu.Lock()
		if !c.dead && c.h != nil {
			c.dead = true
			c.h.Close()
		}
		c.opMu.Unlock()
	}
}

func (s *Server) conn(serial string) (*conn, error) {
	s.mu.Lock()
	c, ok := s.open[serial]
	if !ok {
		c = &conn{}
		s.open[serial] = c
	}
	s.mu.Unlock()
	// Agent startup can outlast a request. Only server shutdown should cancel it.
	c.once.Do(func() { c.h, c.err = s.openDevice(s.base, serial, s.opts) })
	if c.err != nil {
		s.remove(serial, c)
		return nil, c.err
	}
	return c, nil
}

// Remove only the failed connection, preserving any replacement.
func (s *Server) remove(serial string, c *conn) {
	s.mu.Lock()
	if s.open[serial] == c {
		delete(s.open, serial)
	}
	s.mu.Unlock()
}

// Serialize device access and evict broken connections before releasing the lock.
func (s *Server) withDevice(ctx context.Context, serial string, retryRead bool, fn func(h *connect.Handle) (any, *device.Snapshot, error)) (any, *device.Snapshot, error) {
	for {
		c, err := s.conn(serial)
		if err != nil {
			return nil, nil, err
		}
		c.opMu.Lock()
		if c.dead {
			c.opMu.Unlock()
			continue
		}
		if err := ctx.Err(); err != nil {
			c.opMu.Unlock()
			return nil, nil, err
		}
		v, after, err := fn(c.h)
		// Only an idempotent iOS read may re-open a failed agent. The normal
		// opener probes the current transport and starts a missing agent.
		reopen := retryRead && c.h.IOS != nil && agent.IsConnError(err) && ctx.Err() == nil
		if agent.IsConnError(err) && ctx.Err() == nil {
			c.dead = true
			s.remove(serial, c)
			if c.h != nil {
				c.h.Close()
			}
		}
		c.opMu.Unlock()
		if reopen && ctx.Err() == nil {
			retryRead = false
			log.Print("rein: reconnecting after interrupted iOS read")
			continue
		}
		return v, after, err
	}
}

// apiError maps an error to an HTTP status and a protocol code.
type apiError struct {
	status int
	code   string
	err    error
}

func (e apiError) Error() string { return e.err.Error() }

func badRequest(format string, a ...any) error {
	return apiError{http.StatusBadRequest, agent.CodeBadRequest, fmt.Errorf(format, a...)}
}

type routeRegister func(pattern string, fn func(r *http.Request, h *connect.Handle) (any, error))

// Handler returns the API handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /devices", func(w http.ResponseWriter, r *http.Request) {
		list, err := s.listDevices(r.Context(), s.opts)
		if err != nil {
			log.Printf("rein: device list is incomplete: %v", err)
		}
		reply(w, list, nil, false)
	})
	// Installation does not need an agent.
	mux.HandleFunc("POST /devices/{serial}/install", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Path string `json:"path"`
		}
		if err := decode(r, &b); err != nil {
			reply(w, nil, err, false)
			return
		}
		if b.Path == "" {
			reply(w, nil, badRequest("missing path"), false)
			return
		}
		reply(w, ok, s.installApp(r.Context(), r.PathValue("serial"), b.Path, s.opts), false)
	})
	dev := func(pattern string, fn func(r *http.Request, h *connect.Handle) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			serial := r.PathValue("serial")
			safeRead := pattern == "GET /devices/{serial}/info" || pattern == "GET /devices/{serial}/status" || pattern == "GET /devices/{serial}/observe"
			v, after, err := s.withDevice(r.Context(), serial, safeRead, func(h *connect.Handle) (any, *device.Snapshot, error) {
				q := r.URL.Query()
				wantAfter := r.Method == http.MethodPost && q.Has("after")
				var (
					afterOpts device.Stable
					beforeFP  uint64
					hasBefore bool
				)
				if wantAfter {
					var err error
					afterOpts, err = stableQuery(q)
					if err != nil {
						return nil, nil, err
					}
					if fp, err := h.TreeFingerprint(r.Context(), afterOpts.Ignore); err == nil {
						beforeFP, hasBefore = fp, true
					}
				}
				v, err := fn(r, h)
				// Attach a settled snapshot when requested.
				var after *device.Snapshot
				if err == nil && wantAfter {
					if hasBefore {
						afterOpts.Before = &beforeFP
					}
					after, err = h.Settle(r.Context(), device.View(q.Get("after")), afterOpts)
				}
				return v, after, err
			})
			if raw, ok := v.([]byte); ok && err == nil {
				ct := "image/png"
				if len(raw) >= 2 && raw[0] == 0xff && raw[1] == 0xd8 {
					ct = "image/jpeg"
				}
				w.Header().Set("Content-Type", ct)
				w.Write(raw)
				return
			}
			if after != nil {
				reply(w, map[string]any{"value": v, "after": after}, nil, true)
				return
			}
			reply(w, v, err, false)
		})
	}

	registerDeviceRoutes(dev)
	registerScreenRoutes(dev)
	registerInputRoutes(dev)
	registerAppRoutes(dev)

	mux.HandleFunc("/devices/{serial}/proxy/{port}", s.handleProxy)
	mux.HandleFunc("/devices/{serial}/proxy/{port}/{path...}", s.handleProxy)
	return s.withSecurityGuards(mux)
}

func (s *Server) withSecurityGuards(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Reject requests carrying a browser Origin.
		if r.Header.Get("Origin") != "" {
			reply(w, nil, apiError{http.StatusForbidden, codeForbidden, errors.New("browser Origin requests are not allowed")}, false)
			return
		}
		// Restrict Host on local listeners to prevent DNS rebinding.
		if !s.AllowRemote && !isLoopbackHostHeader(r.Host) {
			reply(w, nil, apiError{http.StatusForbidden, codeForbidden, fmt.Errorf("non-loopback Host header %q is not allowed", r.Host)}, false)
			return
		}
		if s.Token != "" {
			const prefix = "Bearer "
			auth := r.Header.Get("Authorization")
			if !strings.HasPrefix(auth, prefix) || subtle.ConstantTimeCompare([]byte(auth[len(prefix):]), []byte(s.Token)) != 1 {
				w.Header().Set("WWW-Authenticate", `Bearer realm="rein"`)
				reply(w, nil, apiError{http.StatusUnauthorized, codeUnauthorized, errors.New("missing or invalid bearer token")}, false)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

var ok = struct{}{}

const (
	codeTimeout      = "timeout"
	codeUnauthorized = "unauthorized"
	codeForbidden    = "forbidden"
	maxBodyBytes     = 16 << 20
)

func ms(n int64) time.Duration { return time.Duration(n) * time.Millisecond }

// Parse the stability parameters for an after snapshot.
func stableQuery(q url.Values) (device.Stable, error) {
	var quiet int64
	if v := q.Get("quietMs"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return device.Stable{}, badRequest("bad quietMs %q", v)
		}
		quiet = n
	}
	return stableOptions(quiet, q["ignore"])
}

func stableOptions(quietMs int64, ignore []string) (device.Stable, error) {
	opts, err := device.ParseStable(ms(quietMs), ignore)
	if err != nil {
		return device.Stable{}, badRequest("%v", err)
	}
	return opts, nil
}

func decode(r *http.Request, v any) error {
	if r.ContentLength == 0 {
		return nil
	}
	if r.ContentLength > maxBodyBytes {
		return badRequest("request body too large")
	}
	limited := http.MaxBytesReader(nil, r.Body, maxBodyBytes)
	if err := json.NewDecoder(limited).Decode(v); err != nil {
		return badRequest("bad JSON body: %v", err)
	}
	return nil
}

func decodeSelector(r *http.Request, v any, field *string) (device.Selector, error) {
	if err := decode(r, v); err != nil {
		return device.Selector{}, err
	}
	sel, err := device.ParseSelector(*field)
	if err != nil {
		return device.Selector{}, badRequest("%v", err)
	}
	return sel, nil
}

// reply writes the value envelope or a structured error.
// Already wrapped responses include their own value field.
func reply(w http.ResponseWriter, v any, err error, wrapped bool) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err == nil {
		if fresh, ok := v.(freshValue); ok {
			v = map[string]any{"value": fresh.value, "fresh": true}
		} else if !wrapped {
			v = map[string]any{"value": v}
		}
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		enc.Encode(v)
		return
	}
	status, code := http.StatusInternalServerError, agent.CodeInternal
	var ae apiError
	var agErr *agent.Error
	switch {
	case errors.As(err, &ae):
		status, code = ae.status, ae.code
	case agent.IsConnError(err):
		// Distinguish transport failures from element wait timeouts.
	case errors.Is(err, connect.ErrNotFound), errors.Is(err, device.ErrNotFound):
		status, code = http.StatusNotFound, agent.CodeNotFound
	case errors.Is(err, device.ErrStillPresent), errors.Is(err, device.ErrNoChange), errors.Is(err, device.ErrNotStable):
		status, code = http.StatusRequestTimeout, codeTimeout
	case errors.As(err, &agErr):
		status, code = agErr.Status, agErr.Code
	}
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": err.Error()}})
}
