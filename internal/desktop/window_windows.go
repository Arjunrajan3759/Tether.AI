//go:build windows

package desktop

import (
	"context"
	"fmt"
	"os"
	"runtime"

	webview "github.com/jchv/go-webview2"
)

// Run owns the native message loop on one OS thread. Closing its window returns
// to main, which cancels inference and drains the HTTP server before closing DB.
func Run(ctx context.Context, options Options) error {
	if err := options.validate(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(options.ProfileDir, 0700); err != nil {
		return fmt.Errorf("create desktop profile: %w", err)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	window := webview.NewWithOptions(webview.WebViewOptions{
		DataPath:      options.ProfileDir,
		AutoFocus:     true,
		WindowOptions: webview.WindowOptions{Title: "Tether.AI", Width: 1200, Height: 820, Center: true},
	})
	if window == nil {
		return fmt.Errorf("cannot create desktop window; install the Microsoft Edge WebView2 Runtime or run without --desktop")
	}
	defer window.Destroy()
	window.SetSize(760, 560, webview.HintMin)
	// The only native binding closes this window; no filesystem or execution API.
	if err := window.Bind("tetherCloseWindow", func() { window.Dispatch(window.Destroy) }); err != nil {
		return fmt.Errorf("initialize desktop window: %w", err)
	}
	window.Navigate(options.URL)
	finished := make(chan struct{})
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		select {
		case <-ctx.Done():
			window.Terminate()
		case <-finished:
		}
	}()
	window.Run()
	close(finished)
	<-joined
	return nil
}
