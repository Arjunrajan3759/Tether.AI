package discovery_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/discovery"
	"github.com/tether-ai/tether/internal/server"
)

type modelsResponse struct {
	Models   []discovery.Model          `json:"models"`
	Statuses []discovery.ProviderStatus `json:"provider_status"`
}

func requestModels(t *testing.T, registry *discovery.Registry) modelsResponse {
	t.Helper()
	api := httptest.NewServer(server.New(server.Options{Discovery: registry, Timeout: discovery.DefaultTimeout}))
	defer api.Close()
	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Get(api.URL + "/api/models")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("models returned %d", response.StatusCode)
	}
	var result modelsResponse
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Models == nil || result.Statuses == nil {
		t.Fatal("models endpoint returned null arrays")
	}
	return result
}

// TESTS.MD 2.5 is opt-in so a regular regression run never requires user services.
// The phase cannot be marked complete without explicitly running this test.
func TestLiveOllamaModelsAPI(t *testing.T) {
	endpoint := os.Getenv("TETHER_TEST_OLLAMA_URL")
	if endpoint == "" {
		t.Skip("set TETHER_TEST_OLLAMA_URL to run required live acceptance test 2.5")
	}
	registry := discovery.NewRegistry()
	if err := registry.Register(&discovery.OllamaProvider{BaseURL: endpoint}); err != nil {
		t.Fatal(err)
	}
	result := requestModels(t, registry)
	if len(result.Models) == 0 || len(result.Statuses) != 1 || !result.Statuses[0].OK || result.Statuses[0].Name != "ollama" {
		t.Fatalf("live Ollama discovery failed: %+v", result)
	}
	for _, model := range result.Models {
		if model.Provider != "ollama" || !strings.HasPrefix(model.ID, "ollama/") {
			t.Fatalf("invalid live model: %+v", model)
		}
	}
	t.Logf("discovered %d models from the running Ollama service", len(result.Models))
}

// TESTS.MD 2.6: start and stop an owned Ollama daemon with isolated data. Never
// stop or reconfigure the user's existing Ollama service.
func TestStoppedOllamaModelsAPI(t *testing.T) {
	executable := os.Getenv("TETHER_TEST_OLLAMA_BIN")
	if executable == "" {
		t.Skip("set TETHER_TEST_OLLAMA_BIN to run required stopped-service acceptance test 2.6")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "http://" + listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	daemon := exec.CommandContext(ctx, executable, "serve")
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		key = strings.ToUpper(key)
		if !strings.HasPrefix(key, "OLLAMA_") && key != "HOME" && key != "USERPROFILE" {
			daemon.Env = append(daemon.Env, value)
		}
	}
	daemon.Env = append(daemon.Env, "OLLAMA_HOST="+endpoint, "OLLAMA_MODELS="+filepath.Join(root, "models"), "HOME="+root, "USERPROFILE="+root, "OLLAMA_NOPRUNE=1", "OLLAMA_VULKAN=false")
	var output bytes.Buffer
	daemon.Stdout = &output
	daemon.Stderr = &output
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	stop := func() { once.Do(func() { _ = daemon.Process.Kill(); _ = daemon.Wait() }) }
	t.Cleanup(func() {
		stop()
		if t.Failed() {
			t.Log(output.String())
		}
	})
	client := &http.Client{Timeout: 250 * time.Millisecond}
	ready := false
	deadline := time.Now().Add(50 * time.Second)
	for time.Now().Before(deadline) {
		response, err := client.Get(endpoint + "/api/tags")
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == 200 {
				ready = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatal("isolated Ollama daemon did not become ready")
	}
	stop()
	// Another provider remains reachable while the actual Ollama daemon is stopped.
	generic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"data":[{"id":"echo"}]}`)) }))
	defer generic.Close()
	registry := discovery.NewRegistry()
	for _, p := range []discovery.Provider{&discovery.OllamaProvider{BaseURL: endpoint}, &discovery.GenericProvider{ProviderName: "survivor", BaseURL: generic.URL}} {
		if err := registry.Register(p); err != nil {
			t.Fatal(err)
		}
	}
	result := requestModels(t, registry)
	if len(result.Models) != 1 || result.Models[0].ID != "survivor/echo" || len(result.Statuses) != 2 || result.Statuses[0].OK || result.Statuses[0].Error == "" || !result.Statuses[1].OK {
		t.Fatalf("stopped provider blocked partial results: %+v", result)
	}
}

func TestModelsAPIContextCancellation(t *testing.T) {
	registry := discovery.NewRegistry()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer slow.Close()
	if err := registry.Register(&discovery.GenericProvider{ProviderName: "slow", BaseURL: slow.URL}); err != nil {
		t.Fatal(err)
	}
	handler := server.New(server.Options{Discovery: registry, Timeout: time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request := httptest.NewRequest(http.MethodGet, "/api/models", nil).WithContext(ctx)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	var result modelsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Statuses[0].OK || result.Statuses[0].Error != context.Canceled.Error() {
		t.Fatalf("request cancellation not propagated: %+v", result)
	}
}
