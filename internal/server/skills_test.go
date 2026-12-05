package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	inference "github.com/tether-ai/tether/internal/runtime"
	"github.com/tether-ai/tether/internal/skills"
	examples "github.com/tether-ai/tether/skills"
)

func TestExampleSkillsAPIAndSystemInjection(t *testing.T) {
	dir := t.TempDir()
	if err := skills.Bootstrap(dir, examples.Files); err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(dir, "global")
	if err := os.Mkdir(global, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(global, "skill.yaml"), []byte("name: global\ndescription: General instruction\nsystem: Answer the user's request directly.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	disabled := filepath.Join(dir, "disabled")
	if err := os.Mkdir(disabled, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(disabled, "skill.yaml"), []byte("name: disabled\ndescription: Disabled fragment\nenabled: false\nsystem: MUST NOT BE INJECTED\n"), 0600); err != nil {
		t.Fatal(err)
	}
	library, err := skills.NewRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan []inference.Message, 2)
	api, store := chatFixture(t, func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []inference.Message `json:"messages"`
			Tools    []json.RawMessage   `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if len(request.Tools) != 0 {
			t.Error("Phase 6 must not enable tools")
		}
		requests <- request.Messages
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n\n")
	}, library)
	response, err := http.Get(api.URL + "/api/skills")
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Skills []skills.Skill `json:"skills"`
	}
	err = json.NewDecoder(response.Body).Decode(&listed)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Skills) != 3 {
		t.Fatalf("skills API: %+v", listed)
	}
	found := false
	for _, skill := range listed.Skills {
		found = found || skill.Name == "example-echo"
	}
	if !found {
		t.Fatal("example absent from API")
	}
	conv := createChat(t, api.URL, "fixture/echo")
	for turn := 0; turn < 2; turn++ {
		stream := streamChat(t, api.URL, conv.ID)
		data, err := io.ReadAll(stream.Body)
		stream.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "event: done") {
			t.Fatalf("skill chat failed: %s", data)
		}
		messages := <-requests
		count := 0
		for i, message := range messages {
			if message.Role == "system" {
				count++
				if i != 0 || message.Content != "Answer the user's request directly." {
					t.Fatalf("system fragment: %+v", message)
				}
			}
			if strings.Contains(message.Content, "MUST NOT BE INJECTED") {
				t.Fatal("disabled skill injected")
			}
			if strings.Contains(message.Content, "repeat the user's supplied text verbatim") {
				t.Fatal("the example slash skill leaked into ordinary chat")
			}
		}
		if count != 1 || len(messages) != turn*2+2 {
			t.Fatalf("duplicate/lost fragment or history: %+v", messages)
		}
	}
	_, history, err := store.Get(context.Background(), conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 4 {
		t.Fatal("transient skill fragments should not be persisted as history")
	}
}
