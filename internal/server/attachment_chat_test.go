package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/attachment"
	"github.com/tether-ai/tether/internal/attachment/extractors"
	"github.com/tether-ai/tether/internal/config"
	"github.com/tether-ai/tether/internal/conversation"
	"github.com/tether-ai/tether/internal/discovery"
	"github.com/tether-ai/tether/internal/runtime"
)

// M2.3 captures the real HTTP request made by the shared runtime client. Text
// stays transient user content, before the question and after normal history.
func TestM2ReadyAttachmentsReachUpstreamWithProvenance(t *testing.T) {
	payloads := make(chan []runtime.Message, 2)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, `{"data":[{"id":"echo"}]}`)
			return
		}
		var payload struct {
			Messages []runtime.Message `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		payloads <- payload.Messages
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"answer\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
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
	defer store.Close()
	s, err := attachment.New(context.Background(), paths.DataDir, store, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.EnableExtraction(context.Background(), attachment.ExtractOptions{MaxPages: 50, MaxTextBytes: 1024}, extractors.Text{}, extractors.PDF{}); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	api := httptest.NewServer(New(Options{Store: store, Resolver: registry, Runtime: &runtime.OpenAIClient{}, Attachments: s, MaxAttachmentBytes: 4096, MaxAttachmentPromptBytes: 1024, Timeout: time.Second}))
	defer api.Close()
	chat := createChat(t, api.URL, "fixture/echo")
	code, data := multipartUpload(t, api.URL+"/api/conversations/"+chat.ID+"/attachments", "notes.txt", "text/plain", "The project codename is ORCHID.", false, false)
	if code != 201 {
		t.Fatalf("upload=%d %s", code, data)
	}
	var a attachment.Attachment
	if err = json.Unmarshal(data, &a); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		a, err = s.Get(context.Background(), a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if a.Status == "ready" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if a.Status != "ready" {
		t.Fatalf("not ready: %+v", a)
	}
	for turn := 0; turn < 2; turn++ {
		response := streamChat(t, api.URL, chat.ID)
		_, _ = io.Copy(io.Discard, response.Body)
		response.Body.Close()
		select {
		case messages := <-payloads:
			blocks := 0
			for _, message := range messages {
				if strings.Contains(message.Content, "ORCHID") {
					blocks++
					if message.Role != "user" || !strings.HasPrefix(message.Content, "[Attachment: notes.txt") || !strings.Contains(message.Content, "[End attachment]") {
						t.Fatalf("unmarked/system attachment: %+v", message)
					}
				}
			}
			if blocks != 1 || messages[len(messages)-1].Content != "hello" {
				t.Fatalf("assembly=%+v", messages)
			}
		case <-time.After(time.Second):
			t.Fatal("no upstream payload")
		}
	}
	_, history, err := store.Get(context.Background(), chat.ID)
	if err != nil || len(history) != 4 {
		t.Fatalf("history=%+v %v", history, err)
	}
	for _, message := range history {
		if strings.Contains(message.Content, "ORCHID") {
			t.Fatal("extracted text was persisted as user history")
		}
	}
	other, err := store.Create(context.Background(), "fixture/echo", "")
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.List(context.Background(), other.ID)
	if err != nil || len(list) != 0 {
		t.Fatal("attachments moved to another conversation")
	}
}
