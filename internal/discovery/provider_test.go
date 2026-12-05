package discovery

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProviders(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"echo","size":42,"details":{"family":"test"}}]}`))
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"echo"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer fixture.Close()
	providers := []Provider{
		&OllamaProvider{BaseURL: fixture.URL},
		&GenericProvider{ProviderName: "custom", BaseURL: fixture.URL},
		&LMStudioProvider{GenericProvider{ProviderName: "lmstudio", BaseURL: fixture.URL}},
		&LlamaCPPProvider{GenericProvider{ProviderName: "llamacpp", BaseURL: fixture.URL}},
		&LocalAIProvider{GenericProvider{ProviderName: "localai", BaseURL: fixture.URL}},
	}
	for _, p := range providers {
		t.Run(p.Name(), func(t *testing.T) {
			models, err := p.Discover(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(models) != 1 || models[0].ID != p.Name()+"/echo" {
				t.Fatalf("models: %+v", models)
			}
			data, err := json.Marshal(models)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), fixture.URL) {
				t.Fatal("endpoint leaked")
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if _, err := p.Discover(ctx); err == nil {
				t.Fatal("ignored cancellation")
			}
		})
	}
}

func TestDiscoveryPartialResultsAndTimeout(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer slow.Close()
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"data":[{"id":"echo"}]}`)) }))
	defer fast.Close()
	models, status := discover(context.Background(), []Provider{
		&GenericProvider{ProviderName: "slow", BaseURL: slow.URL},
		&GenericProvider{ProviderName: "fast", BaseURL: fast.URL},
	}, 100*time.Millisecond)
	if len(models) != 1 || len(status) != 2 || status[0].OK || !status[1].OK {
		t.Fatalf("models=%+v status=%+v", models, status)
	}
}
