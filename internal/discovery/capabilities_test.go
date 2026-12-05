package discovery

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOllamaToolCapabilities(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"models":[{"name":"supports","capabilities":["completion","tools"]},{"name":"disabled","capabilities":["completion"]},{"name":"unknown"}]}`)
	}))
	defer fixture.Close()
	models, err := (&OllamaProvider{BaseURL: fixture.URL}).Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 3 || !models[0].SupportsTools() || models[1].SupportsTools() || models[2].SupportsTools() {
		t.Fatalf("capabilities: %+v", models)
	}
}

func TestVisionMetadataAndUnknownExtensionsDoNotBreakDiscovery(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			fmt.Fprint(w, `{"models":[{"name":"camera","capabilities":["completion","vision"]}]}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"advertised","capabilities":["vision"]},{"id":"explicit","supports_vision":true},{"id":"odd-extension","supports_vision":"unknown","capabilities":{"future":true}},{"id":"ordinary"}]}`)
	}))
	defer fixture.Close()
	models, err := (&GenericProvider{ProviderName: "fixture", BaseURL: fixture.URL}).Discover(context.Background())
	if err != nil || len(models) != 4 || models[0].Metadata["supports_vision"] != "true" || models[1].Metadata["supports_vision"] != "true" || models[2].Metadata["supports_vision"] != "false" || models[3].Metadata["supports_vision"] != "" {
		t.Fatalf("generic capability metadata=%+v %v", models, err)
	}
	models, err = (&OllamaProvider{BaseURL: fixture.URL}).Discover(context.Background())
	if err != nil || len(models) != 1 || models[0].Metadata["supports_vision"] != "true" || models[0].SupportsTools() {
		t.Fatalf("Ollama capability metadata=%+v %v", models, err)
	}
}
