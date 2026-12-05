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
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/config"
	"github.com/tether-ai/tether/internal/conversation"
	"github.com/tether-ai/tether/internal/discovery"
	inference "github.com/tether-ai/tether/internal/runtime"
	"github.com/tether-ai/tether/internal/skills"
)

type toolWireRequest struct {
	Model    string              `json:"model"`
	Messages []inference.Message `json:"messages"`
	Tools    []struct {
		Type     string         `json:"type"`
		Function inference.Tool `json:"function"`
	} `json:"tools"`
}

const testToolSkill = `name: echo
description: Echo supplied arguments.
trigger: /echo
system: Respond to supplied text.
tools:
  - name: echo_text
    description: Echo text.
    parameters:
      type: object
      properties:
        text:
          type: string
runner: none
enabled: true
`

func toolFixture(t *testing.T, support *bool, infer http.HandlerFunc) (*httptest.Server, *conversation.SQLiteStore) {
	t.Helper()
	dir := t.TempDir()
	folder := filepath.Join(dir, "echo")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "skill.yaml"), []byte(testToolSkill), 0600); err != nil {
		t.Fatal(err)
	}
	library, err := skills.NewRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, `{"data":[{"id":"echo"}]}`)
			return
		}
		infer(w, r)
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
	t.Cleanup(func() { store.Close() })
	overrides := map[string]bool{}
	if support != nil {
		overrides["fixture/echo"] = *support
	}
	api := httptest.NewServer(New(Options{Store: store, Resolver: registry, Runtime: &inference.OpenAIClient{}, Skills: library, ToolSupport: overrides, Timeout: time.Second}))
	t.Cleanup(api.Close)
	return api, store
}

func postToolMessage(t *testing.T, api, id, message string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"conversation_id": id, "message": message})
	response, err := http.Post(api+"/api/chat/stream", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 || strings.Contains(string(data), "event: error") {
		t.Fatalf("chat: %d %s", response.StatusCode, data)
	}
	return string(data)
}

func TestSlashInterceptAndGracefulToolOmission(t *testing.T) {
	disabled := false
	for _, support := range []*bool{nil, &disabled} {
		requests := make(chan toolWireRequest, 2)
		api, store := toolFixture(t, support, func(w http.ResponseWriter, r *http.Request) {
			var raw map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
				t.Error(err)
			}
			if _, ok := raw["tools"]; ok {
				t.Error("unknown/disabled capability must omit the tools key")
			}
			data, _ := json.Marshal(raw)
			var request toolWireRequest
			json.Unmarshal(data, &request)
			requests <- request
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n\n")
		})
		conv := createChat(t, api.URL, "fixture/echo")
		result := postToolMessage(t, api.URL, conv.ID, "  /echo\thello  world")
		if !strings.Contains(result, "event: done") {
			t.Fatal("plain response did not complete")
		}
		request := <-requests
		if request.Messages[len(request.Messages)-1].Content != "hello  world" {
			t.Fatalf("slash was not intercepted: %+v", request.Messages)
		}
		note := false
		for _, message := range request.Messages {
			note = note || message.Role == "system" && strings.Contains(message.Content, `invoked skill "echo"`)
		}
		if !note {
			t.Fatal("matched skill context missing before inference")
		}
		_, history, err := store.Get(context.Background(), conv.ID)
		if err != nil || history[0].Content != "  /echo\thello  world" {
			t.Fatalf("original command not preserved: %+v %v", history, err)
		}
		postToolMessage(t, api.URL, conv.ID, "/echoes not a command")
		request = <-requests
		if request.Messages[len(request.Messages)-1].Content != "/echoes not a command" {
			t.Fatal("inexact command intercepted")
		}
	}
}

func TestToolsOfferedStreamedPersistedAndReplayed(t *testing.T) {
	supported := true
	requests := make(chan toolWireRequest, 2)
	turn := 0
	api, store := toolFixture(t, &supported, func(w http.ResponseWriter, r *http.Request) {
		var request toolWireRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		requests <- request
		w.Header().Set("Content-Type", "text/event-stream")
		turn++
		if turn == 1 {
			for _, frame := range []string{
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"echo_text","arguments":"{\"text\":"}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"hello\"}"}}]},"finish_reason":"tool_calls"}]}`,
			} {
				fmt.Fprintf(w, "data: %s\n\n", frame)
				w.(http.Flusher).Flush()
			}
		} else {
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"continued\"}}]}\n\n")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	conv := createChat(t, api.URL, "fixture/echo")
	events := postToolMessage(t, api.URL, conv.ID, "/echo hello")
	if !strings.Contains(events, "event: tool_call") || !strings.Contains(events, "event: tool_result") || !strings.Contains(events, "runner_unavailable") || !strings.Contains(events, "event: done") {
		t.Fatalf("tool SSE: %s", events)
	}
	request := <-requests
	if len(request.Tools) != 1 || request.Tools[0].Type != "function" || request.Tools[0].Function.Name != "echo_text" || request.Tools[0].Function.Parameters["type"] != "object" {
		t.Fatalf("tool definitions: %+v", request.Tools)
	}
	_, history, err := store.Get(context.Background(), conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 3 || len(history[1].ToolCalls) != 1 || history[1].ToolCalls[0].Function.Arguments != `{"text":"hello"}` || history[1].Partial || history[2].Role != "tool" || history[2].ToolCallID != "call_1" {
		t.Fatalf("tool history: %+v", history)
	}
	postToolMessage(t, api.URL, conv.ID, "continue")
	request = <-requests
	foundCall, foundResult := false, false
	for _, message := range request.Messages {
		foundCall = foundCall || message.Role == "assistant" && len(message.ToolCalls) == 1
		foundResult = foundResult || message.Role == "tool" && message.ToolCallID == "call_1"
	}
	if !foundCall || !foundResult {
		t.Fatalf("tool protocol not replayed: %+v", request.Messages)
	}
	flattened := replayHistory(history, false)
	for _, message := range flattened {
		if message.Role == "tool" || len(message.ToolCalls) > 0 || message.ToolCallID != "" {
			t.Fatal("disabled capability retained tool wire fields")
		}
	}
}

func TestInterruptedToolCallRemainsPartialAndReplaysAsText(t *testing.T) {
	supported := true
	aborted := make(chan struct{})
	api, store := toolFixture(t, &supported, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"partial_call","type":"function","function":{"name":"echo_text","arguments":"{\"text\":"}}]}}]}`+"\n\n")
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
	response.Body.Close()
	select {
	case <-aborted:
	case <-time.After(time.Second):
		t.Fatal("tool stream did not cancel")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		_, messages, err := store.Get(context.Background(), conv.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(messages) == 2 {
			if !messages[1].Partial || len(messages[1].ToolCalls) != 1 {
				t.Fatalf("partial tool metadata lost: %+v", messages)
			}
			for _, wire := range replayHistory(messages, true) {
				if len(wire.ToolCalls) > 0 || wire.Role == "tool" || wire.ToolCallID != "" {
					t.Fatal("incomplete tool protocol leaked into replay")
				}
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("partial tool transcript not persisted")
}
