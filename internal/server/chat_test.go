package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/config"
	"github.com/tether-ai/tether/internal/conversation"
	"github.com/tether-ai/tether/internal/discovery"
	inference "github.com/tether-ai/tether/internal/runtime"
	"github.com/tether-ai/tether/internal/skills"
)

func chatFixture(t *testing.T, infer http.HandlerFunc, libraries ...skills.Registry) (*httptest.Server, *conversation.SQLiteStore) {
	t.Helper()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, `{"data":[{"id":"echo"}]}`)
			return
		}
		if r.URL.Path == "/v1/chat/completions" {
			infer(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(provider.Close)
	registry := discovery.NewRegistry()
	if err := registry.Register(&discovery.GenericProvider{ProviderName: "fixture", BaseURL: provider.URL}); err != nil {
		t.Fatal(err)
	}
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := conversation.Open(context.Background(), paths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	var library skills.Registry
	if len(libraries) > 0 {
		library = libraries[0]
	}
	api := httptest.NewServer(New(Options{Discovery: registry, Resolver: registry, Store: store, Runtime: &inference.OpenAIClient{}, Timeout: time.Second, Skills: library}))
	t.Cleanup(api.Close)
	return api, store
}

func createChat(t *testing.T, api string, model string) conversation.Conversation {
	t.Helper()
	response, err := http.Post(api+"/api/conversations", "application/json", strings.NewReader(fmt.Sprintf(`{"model_id":%q}`, model)))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 201 {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("create: %d %s", response.StatusCode, body)
	}
	var result conversation.Conversation
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	return result
}

func streamChat(t *testing.T, api, id string) *http.Response {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"conversation_id": id, "message": "hello"})
	response, err := http.Post(api+"/api/chat/stream", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		response.Body.Close()
		t.Fatalf("stream response: %d", response.StatusCode)
	}
	return response
}

func TestChatSSEAndPersistence(t *testing.T) {
	api, _ := chatFixture(t, func(w http.ResponseWriter, r *http.Request) {
		var req inference.ChatRequest
		var wire struct {
			Model    string              `json:"model"`
			Messages []inference.Message `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
			t.Error(err)
		}
		req.Model = wire.Model
		if req.Model != "echo" || len(wire.Messages) != 1 || wire.Messages[0].Content != "hello" {
			t.Errorf("upstream: %+v", wire)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hello\"}}]}\n\n")
		w.(http.Flusher).Flush()
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\" world\"}}]}\n\ndata: [DONE]\n\n")
	})
	conv := createChat(t, api.URL, "fixture/echo")
	response := streamChat(t, api.URL, conv.ID)
	data, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), "event: token") != 2 || !strings.Contains(string(data), "event: done") {
		t.Fatalf("SSE: %s", data)
	}
	detail, err := http.Get(api.URL + "/api/conversations/" + conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer detail.Body.Close()
	var result struct {
		Conversation conversation.Conversation `json:"conversation"`
		Messages     []conversation.Message    `json:"messages"`
	}
	if err := json.NewDecoder(detail.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Conversation.ModelID != "fixture/echo" || len(result.Messages) != 2 || result.Messages[0].Role != "user" || result.Messages[1].Content != "Hello world" || result.Messages[1].Partial {
		t.Fatalf("history: %+v", result)
	}
}

func TestChatDisconnectCancelsAndPersistsPartial(t *testing.T) {
	aborted := make(chan struct{})
	api, store := chatFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(aborted)
	})
	conv := createChat(t, api.URL, "fixture/echo")
	response := streamChat(t, api.URL, conv.ID)
	scanner := bufio.NewScanner(response.Body)
	for scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), "data:") {
			break
		}
	}
	_ = response.Body.Close()
	select {
	case <-aborted:
	case <-time.After(time.Second):
		t.Fatal("disconnect did not cancel provider")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, messages, err := store.Get(context.Background(), conv.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(messages) == 2 && messages[1].Partial && messages[1].Content == "partial" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("partial response was not persisted after disconnect")
}

func TestChatProviderErrorsAreSSE(t *testing.T) {
	for _, kind := range []string{"500", "truncated"} {
		t.Run(kind, func(t *testing.T) {
			api, store := chatFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if kind == "500" {
					w.WriteHeader(500)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"part\"}}]}\n\n")
			})
			conv := createChat(t, api.URL, "fixture/echo")
			response := streamChat(t, api.URL, conv.ID)
			data, err := io.ReadAll(response.Body)
			response.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), "event: error") || !strings.Contains(string(data), `"code":"provider_error"`) || strings.Contains(string(data), "event: done") {
				t.Fatalf("error SSE: %s", data)
			}
			_, messages, err := store.Get(context.Background(), conv.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(messages) != 2 || !messages[1].Partial {
				t.Fatalf("partial history: %+v", messages)
			}
		})
	}
}

func TestLiveChat(t *testing.T) {
	endpoint := os.Getenv("TETHER_TEST_OLLAMA_URL")
	if endpoint == "" {
		t.Skip("set TETHER_TEST_OLLAMA_URL for the Phase 4 real-provider check")
	}
	registry := discovery.NewRegistry()
	if err := registry.Register(&discovery.OllamaProvider{BaseURL: endpoint}); err != nil {
		t.Fatal(err)
	}
	models, status := registry.Discover(context.Background(), discovery.DefaultTimeout)
	if len(models) == 0 || !status[0].OK {
		t.Fatal("live Ollama model unavailable")
	}
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := conversation.Open(context.Background(), paths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	api := httptest.NewServer(New(Options{Resolver: registry, Store: store, Runtime: &inference.OpenAIClient{}}))
	defer api.Close()
	conv := createChat(t, api.URL, models[0].ID)
	body, _ := json.Marshal(map[string]string{"conversation_id": conv.ID, "message": "Say hello in one short sentence. Do not explain."})
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, "POST", api.URL+"/api/chat/stream", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "event: token") || !strings.Contains(string(data), "event: done") || strings.Contains(string(data), "event: error") {
		t.Fatalf("live stream: %s", data)
	}
	_, history, err := store.Get(context.Background(), conv.ID)
	if err != nil || len(history) != 2 || history[1].Content == "" || history[1].Partial {
		t.Fatalf("live persistence: %+v %v", history, err)
	}
}

type fixedModelResolver struct{ model discovery.Model }

func (f fixedModelResolver) Resolve(context.Context, string, time.Duration) (discovery.Model, error) {
	return f.model, nil
}

func TestChatConnectionRefusedIsSSE(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"data":[{"id":"echo"}]}`) }))
	registry := discovery.NewRegistry()
	if err := registry.Register(&discovery.GenericProvider{ProviderName: "fixture", BaseURL: fixture.URL}); err != nil {
		t.Fatal(err)
	}
	model, err := registry.Resolve(context.Background(), "fixture/echo", time.Second)
	fixture.Close()
	if err != nil {
		t.Fatal(err)
	}
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := conversation.Open(context.Background(), paths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	conv, err := store.Create(context.Background(), model.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(New(Options{Store: store, Resolver: fixedModelResolver{model}, Runtime: &inference.OpenAIClient{}}))
	defer api.Close()
	response := streamChat(t, api.URL, conv.ID)
	data, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"code":"provider_error"`) || !strings.Contains(string(data), "event: error") {
		t.Fatalf("connection refusal: %s", data)
	}
}

func TestConversationValidationAndBusyGuard(t *testing.T) {
	api, _ := chatFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	for _, tc := range []struct {
		path, body string
		status     int
	}{
		{"/api/conversations", `{"model_id":"missing/raw"}`, 422},
		{"/api/conversations", `{"model_id":"fixture/echo","endpoint":"http://untrusted"}`, 400},
		{"/api/chat/stream", `{"message":"no conversation"}`, 400},
	} {
		response, err := http.Post(api.URL+tc.path, "application/json", strings.NewReader(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != tc.status {
			t.Fatalf("%s: %d", tc.path, response.StatusCode)
		}
	}
	conv := createChat(t, api.URL, "fixture/echo")
	first := streamChat(t, api.URL, conv.ID)
	defer first.Body.Close()
	body, _ := json.Marshal(map[string]string{"conversation_id": conv.ID, "message": "second"})
	response, err := http.Post(api.URL+"/api/chat/stream", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 409 {
		t.Fatalf("simultaneous stream accepted: %d", response.StatusCode)
	}
}

// Repeat cancellation so a leaked per-stream worker cannot hide within a
// generous one-request goroutine-count tolerance.
func TestRepeatedDisconnectCleanup(t *testing.T) {
	aborted := make(chan struct{}, 8)
	api, store := chatFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		aborted <- struct{}{}
	})
	conv := createChat(t, api.URL, "fixture/echo")
	baseline := goruntime.NumGoroutine()
	for attempt := 0; attempt < 8; attempt++ {
		response := streamChat(t, api.URL, conv.ID)
		scanner := bufio.NewScanner(response.Body)
		for scanner.Scan() {
			if strings.HasPrefix(scanner.Text(), "data:") {
				break
			}
		}
		response.Body.Close()
		select {
		case <-aborted:
		case <-time.After(time.Second):
			t.Fatal("provider goroutine remained active")
		}
		deadline := time.Now().Add(time.Second)
		saved := false
		for time.Now().Before(deadline) {
			_, messages, err := store.Get(context.Background(), conv.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(messages) == 2*(attempt+1) {
				saved = true
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !saved {
			t.Fatal("canceled handler did not finish persistence")
		}
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if goruntime.NumGoroutine() <= baseline+3 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("goroutine cleanup smoke: before=%d after=%d", baseline, goruntime.NumGoroutine())
}
