package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientStreamsIncrementally(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var request struct {
			Model    string    `json:"model"`
			Stream   bool      `json:"stream"`
			Messages []Message `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if request.Model != "echo" || !request.Stream || len(request.Messages) != 1 {
			t.Errorf("request: %+v", request)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hello\"}}]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\" world\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer fixture.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	chunks, err := (&OpenAIClient{}).ChatCompletion(ctx, ChatRequest{Endpoint: fixture.URL + "/v1", Model: "echo", Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case chunk := <-chunks:
		if chunk.Content != "Hello" {
			t.Fatalf("first chunk: %+v", chunk)
		}
	case <-time.After(time.Second):
		t.Fatal("first token was buffered")
	}
	release <- struct{}{}
	content := ""
	done := false
	for chunk := range chunks {
		if chunk.Err != nil {
			t.Fatal(chunk.Err)
		}
		content += chunk.Content
		done = done || chunk.Done
	}
	if content != " world" || !done {
		t.Fatalf("content=%q done=%v", content, done)
	}
}

func TestClientCancellationAbortsUpstream(t *testing.T) {
	aborted := make(chan struct{})
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(aborted)
	}))
	defer fixture.Close()
	ctx, cancel := context.WithCancel(context.Background())
	chunks, err := (&OpenAIClient{}).ChatCompletion(ctx, ChatRequest{Endpoint: fixture.URL, Model: "echo"})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	cancel()
	select {
	case <-aborted:
	case <-time.After(time.Second):
		t.Fatal("upstream request was not canceled")
	}
	select {
	case _, ok := <-chunks:
		if ok {
			t.Fatal("canceled channel should close")
		}
	case <-time.After(time.Second):
		t.Fatal("stream goroutine did not exit")
	}
}

func TestClientStreamErrors(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"status500", "", 500},
		{"bad-json", "data: {\n\n", 200},
		{"truncated", "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n", 200},
		{"provider-error", "data: {\"error\":{\"message\":\"failed\"}}\n\n", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer fixture.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			chunks, err := (&OpenAIClient{}).ChatCompletion(ctx, ChatRequest{Endpoint: fixture.URL, Model: "echo"})
			if tc.status != 200 {
				if err == nil {
					t.Fatal("provider status accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			failed := false
			for chunk := range chunks {
				if chunk.Done {
					t.Fatal("broken stream reported done")
				}
				failed = failed || chunk.Err != nil
			}
			if !failed {
				t.Fatal("broken stream did not yield an error")
			}
		})
	}
}
