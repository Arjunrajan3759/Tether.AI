package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestContentPartsKeepTextWireAndStreamContract(t *testing.T) {
	text := Message{Role: "user", Content: "ordinary text"}
	encoded, err := json.Marshal(text)
	if err != nil || string(encoded) != `{"role":"user","content":"ordinary text"}` {
		t.Fatalf("text wire changed: %s %v", encoded, err)
	}
	url := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString([]byte{255, 216, 255, 217})
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Messages []Message `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if len(payload.Messages) != 2 || payload.Messages[0].Content != "ordinary text" || len(payload.Messages[1].ContentParts) != 2 || payload.Messages[1].ContentParts[1].ImageURL.URL != url {
			t.Errorf("messages=%+v", payload.Messages)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"image reply\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer fixture.Close()
	chunks, err := (&OpenAIClient{}).ChatCompletion(context.Background(), ChatRequest{Endpoint: fixture.URL, Model: "generic", Messages: []Message{text, {Role: "user", ContentParts: []ContentPart{{Type: "text", Text: "inspect source image"}, {Type: "image_url", ImageURL: &ImageURL{URL: url}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	var reply strings.Builder
	done := false
	for chunk := range chunks {
		if chunk.Err != nil {
			t.Fatal(chunk.Err)
		}
		reply.WriteString(chunk.Content)
		done = done || chunk.Done
	}
	if reply.String() != "image reply" || !done {
		t.Fatal("stream contract changed")
	}
}

func TestInvalidImagePartsNeverReachProvider(t *testing.T) {
	calls := 0
	fixture := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer fixture.Close()
	prefix := "data:image/jpeg;base64,"
	for _, url := range []string{"http://127.0.0.1/secret", prefix + "not base64", prefix + base64.StdEncoding.EncodeToString([]byte("not a JPEG")), prefix + base64.StdEncoding.EncodeToString(make([]byte, MaxImageBytes+1))} {
		_, err := (&OpenAIClient{}).ChatCompletion(context.Background(), ChatRequest{Endpoint: fixture.URL, Model: "generic", Messages: []Message{{Role: "user", ContentParts: []ContentPart{{Type: "image_url", ImageURL: &ImageURL{URL: url}}}}}})
		if err == nil {
			t.Fatalf("invalid image accepted: %.40s", url)
		}
	}
	parts := make([]ContentPart, 9)
	for i := range parts {
		parts[i] = ContentPart{Type: "image_url", ImageURL: &ImageURL{URL: prefix + "/9j/2Q=="}}
	}
	if err := validateContent([]Message{{Role: "user", ContentParts: parts}}); err == nil {
		t.Fatal("ninth image accepted")
	}
	if calls != 0 {
		t.Fatal("invalid image reached provider")
	}
}
