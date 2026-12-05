package desktop

import (
	"path/filepath"
	"testing"
)

func TestDesktopOriginAndProfileValidation(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "webview2")
	for _, origin := range []string{"http://127.0.0.1:8080", "http://[::1]:8080"} {
		if err := (Options{URL: origin, ProfileDir: profile}).validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, origin := range []string{"https://127.0.0.1:8080", "http://0.0.0.0:8080", "http://example.com:8080", "http://127.0.0.1", "http://user@127.0.0.1:8080", "http://127.0.0.1:8080?key=value", "http://127.0.0.1:8080/path"} {
		if err := (Options{URL: origin, ProfileDir: profile}).validate(); err == nil {
			t.Fatalf("invalid desktop origin accepted: %s", origin)
		}
	}
	if err := (Options{URL: "http://127.0.0.1:8080", ProfileDir: "relative"}).validate(); err == nil {
		t.Fatal("relative profile accepted")
	}
}
