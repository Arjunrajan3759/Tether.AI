package discovery

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func additionalProviders(base string) []Provider {
	return []Provider{
		(&LlamaCPPProvider{}).WithEndpoint(base),
		(&LocalAIProvider{}).WithEndpoint(base),
		(&TextGenProvider{}).WithEndpoint(base),
		(&KoboldCPPProvider{}).WithEndpoint(base),
		(&TabbyAPIProvider{}).WithEndpoint(base),
	}
}

func TestAdditionalProvidersRegisteredAndConfigurable(t *testing.T) {
	defaultRegistry.mu.Lock()
	registered := append([]Provider(nil), defaultRegistry.providers...)
	defaultRegistry.mu.Unlock()
	for _, wanted := range additionalProviders("") {
		t.Run(wanted.Name(), func(t *testing.T) {
			var original Provider
			for _, candidate := range registered {
				if candidate.Name() == wanted.Name() {
					original = candidate
				}
			}
			if original == nil {
				t.Fatal("provider did not register via init")
			}
			fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/prefix/v1/models" {
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write([]byte(`{"data":[{"id":"org/model:latest"}]}`))
			}))
			defer fixture.Close()
			registry := NewRegistry()
			if err := registry.Register(original); err != nil {
				t.Fatal(err)
			}
			if err := registry.ConfigureEndpoint(wanted.Name(), fixture.URL+"/prefix/v1/"); err != nil {
				t.Fatal(err)
			}
			models, statuses := registry.Discover(context.Background(), time.Second)
			if len(models) != 1 || models[0].ID != wanted.Name()+"/org/model:latest" || models[0].RawID() != "org/model:latest" || !statuses[0].OK {
				t.Fatalf("discovery: %+v %+v", models, statuses)
			}
			if err := registry.ConfigureEndpoint(wanted.Name(), ""); err == nil {
				t.Fatal("configuration changed after freeze")
			}
			for _, base := range []string{fixture.URL + "/missing", "file:///invalid"} {
				broken := NewRegistry()
				if err := broken.Register(original.(EndpointProvider).WithEndpoint(base)); err != nil {
					t.Fatal(err)
				}
				models, status := broken.Discover(context.Background(), time.Second)
				if len(models) != 0 || len(status) != 1 || status[0].OK || status[0].Error == "" {
					t.Fatalf("missing clear failure: %+v %+v", models, status)
				}
			}
			removed := NewRegistry()
			_ = removed.Register(original)
			if err := removed.ConfigureEndpoint(wanted.Name(), ""); err != nil {
				t.Fatal(err)
			}
			models, status := removed.Discover(context.Background(), time.Second)
			if len(models) != 0 || len(status) != 0 {
				t.Fatal("disabled provider was probed")
			}
		})
	}
}

func TestAdditionalProviderTimeouts(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer fixture.Close()
	models, status := discover(context.Background(), additionalProviders(fixture.URL), 100*time.Millisecond)
	if len(models) != 0 || len(status) != 5 {
		t.Fatalf("unexpected result: %+v %+v", models, status)
	}
	for _, item := range status {
		if item.OK || !strings.Contains(item.Error, "deadline exceeded") {
			t.Fatalf("missing timeout status: %+v", item)
		}
	}
}
