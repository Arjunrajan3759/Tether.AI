package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/discovery"
)

func TestRoutes(t *testing.T) {
	for _, dev := range []bool{false, true} {
		handler := New(Options{Dev: dev})
		for _, tc := range []struct {
			method, path string
			status       int
		}{
			{"GET", "/api/health", 200}, {"GET", "/api/models", 200}, {"GET", "/api/skills", 200},
			{"POST", "/api/chat/stream", 503}, {"POST", "/api/conversations", 503},
		} {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.path, nil))
			if recorder.Code != tc.status {
				t.Fatalf("%s: %d", tc.path, recorder.Code)
			}
			var payload map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if tc.status >= 400 && payload["error"] == nil {
				t.Fatal("missing error envelope")
			}
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/debug/status", nil))
		expected := 404
		if dev {
			expected = 200
		}
		if recorder.Code != expected {
			t.Fatal("debug gate failed")
		}
	}
}

type emptyDiscoverer struct{}

func (emptyDiscoverer) Discover(context.Context, time.Duration) ([]discovery.Model, []discovery.ProviderStatus) {
	return nil, nil
}

func TestModelsEmptyEnvelope(t *testing.T) {
	recorder := httptest.NewRecorder()
	New(Options{Discovery: emptyDiscoverer{}}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/models", nil))
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if string(payload["models"]) != "[]" || string(payload["provider_status"]) != "[]" {
		t.Fatalf("empty discovery response: %s", recorder.Body.String())
	}
}
