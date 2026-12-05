package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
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

func TestM3VisionGatedImagePartsOnActualUpstreamHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, model      string
		override         map[string]bool
		advertised, want bool
	}{
		{"M3.1 LLaVA", "llava-demo", nil, false, true},
		{"M3.2 text only", "text-only", nil, false, false},
		{"explicit deny", "llava-denied", map[string]bool{"fixture/llava-denied": false}, false, false},
		{"explicit allow", "custom-camera", map[string]bool{"fixture/custom-camera": true}, false, true},
		{"advertised capability", "advertised-camera", nil, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payloads := make(chan []runtime.Message, 2)
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/models" {
					if tc.advertised {
						fmt.Fprintf(w, `{"data":[{"id":%q,"supports_vision":true}]}`, tc.model)
					} else {
						fmt.Fprintf(w, `{"data":[{"id":%q}]}`, tc.model)
					}
					return
				}
				var packet struct {
					Messages []runtime.Message `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&packet); err != nil {
					t.Error(err)
				}
				payloads <- packet.Messages
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"image answer\"}}]}\n\ndata: [DONE]\n\n")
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
			if err = s.EnableExtraction(context.Background(), attachment.ExtractOptions{MaxPages: 50, MaxTextBytes: 1024}, extractors.Image{}); err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			api := httptest.NewServer(New(Options{Discovery: registry, Resolver: registry, Store: store, Runtime: &runtime.OpenAIClient{}, Attachments: s, VisionSupport: tc.override, Timeout: time.Second}))
			defer api.Close()
			chat := createChat(t, api.URL, "fixture/"+tc.model)
			var source bytes.Buffer
			if err = png.Encode(&source, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
				t.Fatal(err)
			}
			code, data := multipartUpload(t, api.URL+"/api/conversations/"+chat.ID+"/attachments", "picture.png", "image/png", source.String(), false, false)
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
				if a.Status == "ready" || a.Status == "error" {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if a.Status != "ready" {
				t.Fatalf("image preparation=%+v", a)
			}
			for turn := 0; turn < 2; turn++ {
				response := streamChat(t, api.URL, chat.ID)
				body, _ := io.ReadAll(response.Body)
				response.Body.Close()
				if !bytes.Contains(body, []byte("event: done")) {
					t.Fatalf("stream=%s", body)
				}
				select {
				case messages := <-payloads:
					images := 0
					omitted := false
					for _, message := range messages {
						omitted = omitted || strings.Contains(message.Content, "selected model does not support vision")
						for _, part := range message.ContentParts {
							if part.Type == "image_url" {
								images++
								if part.ImageURL == nil || !strings.HasPrefix(part.ImageURL.URL, "data:image/jpeg;base64,") {
									t.Fatal("uncontrolled image wire part")
								}
								imageBytes, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(part.ImageURL.URL, "data:image/jpeg;base64,"))
								if err != nil || len(imageBytes) > attachment.MaxNormalizedImageBytes {
									t.Fatal("unbounded image wire bytes")
								}
							}
						}
					}
					if tc.want && images != 1 {
						t.Fatalf("vision image count=%d", images)
					}
					if !tc.want && (images != 0 || !omitted) {
						t.Fatalf("text-only leak/fallback: images=%d omitted=%v", images, omitted)
					}
					if messages[len(messages)-1].Content != "hello" {
						t.Fatal("current question changed")
					}
				case <-time.After(time.Second):
					t.Fatal("upstream request missing")
				}
			}
			_, history, err := store.Get(context.Background(), chat.ID)
			if err != nil || len(history) != 4 {
				t.Fatalf("history=%+v %v", history, err)
			}
			for _, message := range history {
				if strings.Contains(message.Content, "data:image") {
					t.Fatal("image bytes persisted into conversation messages")
				}
			}
			response, err := http.Get(api.URL + "/api/models")
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var models struct {
				Models []discovery.Model `json:"models"`
			}
			if err = json.NewDecoder(response.Body).Decode(&models); err != nil {
				t.Fatal(err)
			}
			if len(models.Models) != 1 || models.Models[0].Metadata["supports_vision"] != fmt.Sprint(tc.want) {
				t.Fatalf("UI capability differs from chat: %+v", models.Models)
			}
		})
	}
}
