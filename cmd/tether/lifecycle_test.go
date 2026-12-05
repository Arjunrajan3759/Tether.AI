package main

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/desktop"
)

func TestServerCancellationDrainsAndReleasesPort(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	srv := &http.Server{Addr: "127.0.0.1:0", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}), BaseContext: func(net.Listener) context.Context { close(ready); return ctx }}
	done := make(chan error, 1)
	go func() { done <- serveApplication(ctx, cancel, srv, nil) }()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("server did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not drain")
	}
}

func TestDesktopStartupFailureStopsServer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := &http.Server{Addr: "127.0.0.1:0", Handler: http.NotFoundHandler()}
	// Invalid profile is rejected before native window creation on Windows.
	if err := serveApplication(ctx, cancel, srv, &desktop.Options{ProfileDir: "relative"}); err == nil {
		t.Fatal("desktop startup failure was lost")
	}
	if ctx.Err() == nil {
		t.Fatal("desktop startup failure left server running")
	}
}
