package discovery

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGenericBaseURLsAndRawIDs(t *testing.T) {
	for _, suffix := range []string{"", "/", "/v1", "/v1/", "/prefix/v1"} {
		t.Run(suffix, func(t *testing.T) {
			expected := "/v1/models"
			if strings.HasPrefix(suffix, "/prefix") {
				expected = "/prefix/v1/models"
			}
			fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != expected {
					t.Errorf("path=%s, want %s", r.URL.Path, expected)
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write([]byte(`{"data":[{"id":"org/model:latest"},{"id":"org/model:latest"}]}`))
			}))
			defer fixture.Close()
			p := &GenericProvider{ProviderName: "custom", BaseURL: fixture.URL + suffix}
			models, err := p.Discover(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(models) != 1 || models[0].ID != "custom/org/model:latest" || models[0].endpoint != strings.TrimSuffix(fixture.URL+expected, "/models") {
				t.Fatalf("models=%+v", models)
			}
		})
	}
}

func TestProviderHTTPFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"http500", `{"error":"failed"}`, 500},
		{"html", "<html>not a provider</html>", 200},
		{"malformed", "{", 200},
		{"wrong-shape", "{}", 200},
		{"null-arrays", `{"data":null,"models":null}`, 200},
		{"empty-id", `{"data":[{"id":""}],"models":[{"name":""}]}`, 200},
		{"trailing-data", `{"data":[],"models":[]} garbage`, 200},
		{"oversized", strings.Repeat(" ", maxDiscoveryResponseBytes+1), 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer fixture.Close()
			providers := []Provider{&OllamaProvider{BaseURL: fixture.URL}, &GenericProvider{ProviderName: "generic", BaseURL: fixture.URL}, &LMStudioProvider{GenericProvider{BaseURL: fixture.URL}}}
			for _, p := range append(providers, additionalProviders(fixture.URL)...) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				models, err := p.Discover(ctx)
				cancel()
				if err == nil || len(models) != 0 {
					t.Fatalf("%s accepted invalid response: %v %+v", p.Name(), err, models)
				}
			}
		})
	}
}

func TestProviderRejectsInvalidURLsAndRedirects(t *testing.T) {
	for _, base := range []string{"", "://bad", "file:///tmp/models", "http://user:secret@example.invalid", "http://example.invalid?key=secret", "http://example.invalid#fragment"} {
		if _, err := (&GenericProvider{ProviderName: "custom", BaseURL: base}).Discover(context.Background()); err == nil {
			t.Fatalf("invalid URL accepted: %q", base)
		}
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("provider redirect was followed") }))
	defer target.Close()
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, http.StatusFound) }))
	defer fixture.Close()
	if _, err := (&GenericProvider{ProviderName: "custom", BaseURL: fixture.URL}).Discover(context.Background()); err == nil {
		t.Fatal("redirect reported as success")
	}
}
