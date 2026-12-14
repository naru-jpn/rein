package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
)

// Proxy HTTP and WebSocket traffic to a device-local port.
// Avoid opMu so long-lived streams do not block other device operations.
func (s *Server) handleProxy(w http.ResponseWriter, r *http.Request) {
	serial := r.PathValue("serial")
	portStr := r.PathValue("port")
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		reply(w, nil, badRequest("invalid port %q", portStr), false)
		return
	}
	c, err := s.conn(serial)
	if err != nil {
		reply(w, nil, err, false)
		return
	}
	targetPath := "/" + strings.TrimPrefix(r.PathValue("path"), "/")
	targetURL := &url.URL{
		Scheme: "http",
		Host:   fmt.Sprintf("127.0.0.1:%d", port),
	}
	h := c.h
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(targetURL)
			pr.Out.URL.Path = targetPath
			pr.Out.URL.RawPath = ""
			pr.Out.URL.RawQuery = pr.In.URL.RawQuery
			pr.Out.Host = targetURL.Host
		},
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return h.DialPort(ctx, port)
			},
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			reply(w, nil, apiError{http.StatusBadGateway, "proxy_error", err}, false)
		},
	}
	proxy.ServeHTTP(w, r)
}
