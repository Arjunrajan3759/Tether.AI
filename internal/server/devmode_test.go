package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestDevelopmentProxyAndProductionIsolation(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "live frontend") }))
	defer upstream.Close()
	live, err := DevelopmentStaticAt(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	embedded := Static(fstest.MapFS{"index.html": {Data: []byte("embedded frontend")}})
	for _, dev := range []bool{false, true} {
		assets := embedded
		if dev {
			assets = live
		}
		api := httptest.NewServer(New(Options{Dev: dev, Static: assets}))
		for _, path := range []string{"/api/health", "/api/debug/status", "/api/debug/missing", "/"} {
			response, err := http.Get(api.URL + path)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(response.Body)
			response.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			switch path {
			case "/api/health":
				var info struct {
					Dev bool `json:"dev"`
				}
				if err := json.Unmarshal(body, &info); err != nil || info.Dev != dev {
					t.Fatalf("health dev flag: %s %v", body, err)
				}
			case "/api/debug/status":
				wanted := 404
				if dev {
					wanted = 200
				}
				if response.StatusCode != wanted {
					t.Fatalf("debug gate: %d", response.StatusCode)
				}
			case "/api/debug/missing":
				if response.StatusCode != 404 {
					t.Fatal("unknown debug route leaked into frontend proxy")
				}
			case "/":
				expected := "embedded frontend"
				if dev {
					expected = "live frontend"
				}
				if string(body) != expected {
					t.Fatalf("static mode: %q", body)
				}
			}
		}
		api.Close()
	}
	for _, bad := range []string{"", "relative", "file:///tmp/ui", "http://user:secret@localhost", "http://localhost?secret=1"} {
		if _, err := DevelopmentStaticAt(bad); err == nil {
			t.Fatalf("invalid frontend target accepted: %q", bad)
		}
	}
}
