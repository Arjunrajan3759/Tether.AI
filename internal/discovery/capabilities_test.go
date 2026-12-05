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
