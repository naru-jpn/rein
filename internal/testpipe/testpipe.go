// Package testpipe serves test requests over in-memory connections.
package testpipe

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"testing"
)

// Listener creates a net.Pipe for each dial.
type Listener struct {
	ch     chan net.Conn
	closed chan struct{}
	once   sync.Once
}

// Listen creates an in-memory listener.
func Listen(t testing.TB) *Listener {
	l := &Listener{
		ch:     make(chan net.Conn),
		closed: make(chan struct{}),
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func (l *Listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *Listener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *Listener) Addr() net.Addr { return pipeAddr{} }

// Dial opens an in-memory connection to this listener.
func (l *Listener) Dial(ctx context.Context) (net.Conn, error) {
	select {
	case <-l.closed:
		return nil, errors.New("connection refused")
	default:
	}
	c1, c2 := net.Pipe()
	select {
	case l.ch <- c2:
		return c1, nil
	case <-l.closed:
		c1.Close()
		c2.Close()
		return nil, errors.New("connection refused")
	case <-ctx.Done():
		c1.Close()
		c2.Close()
		return nil, ctx.Err()
	}
}

// ServeHTTP runs h in memory and returns its dialer and cleanup function.
func ServeHTTP(t testing.TB, h http.Handler) (dial func(context.Context) (net.Conn, error), stop func()) {
	l := Listen(t)
	srv := &http.Server{Handler: h}
	go srv.Serve(l)
	stopFn := func() {
		l.Close()
		srv.Close()
	}
	t.Cleanup(stopFn)
	return l.Dial, stopFn
}

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }
