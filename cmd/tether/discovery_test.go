package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/attachment"
	"github.com/tether-ai/tether/internal/config"
	"github.com/tether-ai/tether/internal/conversation"
	"github.com/tether-ai/tether/internal/discovery"
	inference "github.com/tether-ai/tether/internal/runtime"
	"github.com/tether-ai/tether/internal/skills"
	examples "github.com/tether-ai/tether/skills"
	"gopkg.in/yaml.v3"
)

// TESTS.MD 2.7: actual config -> startup registrations -> HTTP model envelope.
// LM Studio and the custom provider intentionally expose the same raw ID.
func TestConfiguredDiscoveryBinary(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			var payload struct {
				Messages []inference.Message `json:"messages"`
				Tools    []json.RawMessage   `json:"tools"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			attachmentBlocks := 0
			for _, message := range payload.Messages {
				if strings.Contains(message.Content, "staged attachment only") {
					attachmentBlocks++
					if !strings.Contains(message.Content, "[Attachment: notes.txt") {
						t.Error("attachment source marker missing")
					}
				}
			}
			last := ""
			if len(payload.Messages) > 0 {
				last = payload.Messages[len(payload.Messages)-1].Content
			}
			if last == "image check" || last == "image plain check" {
				imageParts := 0
				omitted := false
				for _, message := range payload.Messages {
					omitted = omitted || strings.Contains(message.Content, "selected model does not support vision")
					for _, part := range message.ContentParts {
						if part.Type == "image_url" {
							imageParts++
						}
					}
				}
				if last == "image check" && imageParts != 1 {
					t.Errorf("compiled binary omitted vision image: %d", imageParts)
				}
				if last == "image plain check" && (imageParts != 0 || !omitted) {
					t.Error("compiled binary sent image to text-only model or omitted fallback")
				}
			} else if last == "office check" {
				found := false
				for _, message := range payload.Messages {
					if strings.Contains(message.Content, "OFFICE_ORCHID") {
						found = message.Role == "user" && strings.Contains(message.Content, "[Attachment: notes.docx")
					}
				}
				if !found {
					t.Error("compiled binary omitted marked Office content")
				}
			} else if attachmentBlocks != 1 {
				t.Errorf("expected one ready attachment block, got %d", attachmentBlocks)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			if len(payload.Messages) > 0 && payload.Messages[len(payload.Messages)-1].Content == "request tool" {
				if len(payload.Tools) != 1 {
					t.Error("configured model did not receive the tool definition")
				}
				_, _ = w.Write([]byte("data: " + `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_curl","type":"function","function":{"name":"echo_text","arguments":"{\"text\":\"hello\"}"}}]},"finish_reason":"tool_calls"}]}` + "\n\ndata: [DONE]\n\n"))
				return
			}
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Hello from fixture\"}}]}\n\ndata: [DONE]\n\n"))
			return
		}
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"echo"}]}`))
	}))
	defer fixture.Close()
	root := t.TempDir()
	binary := filepath.Join(root, "tether")
	goBinary := filepath.Join(runtime.GOROOT(), "bin", "go")
	if runtime.GOOS == "windows" {
		binary += ".exe"
		goBinary += ".exe"
	}
	buildCtx, cancelBuild := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancelBuild()
	build := exec.CommandContext(buildCtx, goBinary, "build", "-o", binary, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build binary: %v\n%s", err, output)
	}
	home := filepath.Join(root, "home")
	paths, err := config.ResolvePaths(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Attachments.MaxConversationBytes = 1 << 20
	cfg.Attachments.MaxTotalBytes = 16 << 20
	cfg.Providers.Ollama = ""
	cfg.Providers.LMStudio = fixture.URL
	cfg.Providers.LlamaCPP, cfg.Providers.LocalAI, cfg.Providers.TextGen = "", "", ""
	cfg.Providers.KoboldCPP, cfg.Providers.TabbyAPI = "", ""
	cfg.Providers.Custom = []config.ProviderConfig{{Name: "custom", URL: fixture.URL + "/v1"}}
	cfg.ToolSupport = map[string]bool{"custom/echo": true}
	cfg.VisionSupport = map[string]bool{"custom/echo": true}
	if err := skills.Bootstrap(paths.SkillsDir, examples.Files); err != nil {
		t.Fatal(err)
	}
	toolDir := filepath.Join(paths.SkillsDir, "tool-surface")
	if err := os.Mkdir(toolDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(toolDir, "skill.yaml"), []byte("name: tool-surface\ndescription: Preview a tool request\ntools:\n  - name: echo_text\n    description: Echo text\n    parameters:\n      type: object\n"), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ConfigFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, "--listen", address)
	command.Dir = root
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		if !strings.HasPrefix(strings.ToUpper(key), "TETHER_") {
			command.Env = append(command.Env, value)
		}
	}
	command.Env = append(command.Env, "TETHER_HOME="+home, "TETHER_DEV=0")
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	stop := func() { once.Do(func() { _ = command.Process.Kill(); _ = command.Wait() }) }
	t.Cleanup(func() {
		stop()
		if t.Failed() {
			t.Log(output.String())
		}
	})
	client := &http.Client{Timeout: 2 * time.Second}
	ready := false
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		response, err := client.Get("http://" + address + "/api/health")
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
		t.Fatal("Tether binary did not become healthy")
	}
	response, err := client.Get("http://" + address + "/api/models")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 {
		t.Fatalf("models: %d %s", response.StatusCode, body)
	}
	if bytes.Contains(body, []byte(fixture.URL)) {
		t.Fatal("internal endpoint leaked in API response")
	}
	var result struct {
		Models   []discovery.Model          `json:"models"`
		Statuses []discovery.ProviderStatus `json:"provider_status"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Models) != 2 || result.Models[0].ID != "lmstudio/echo" || result.Models[1].ID != "custom/echo" {
		t.Fatalf("configured models: %+v", result.Models)
	}
	if len(result.Statuses) != 2 || !result.Statuses[0].OK || !result.Statuses[1].OK {
		t.Fatalf("configured statuses: %+v", result.Statuses)
	}
	// Exercise the shipped binary's backend with curl before frontend work.
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Fatal("curl is required for the backend acceptance gate")
	}
	runCurl := func(path string, payload string) []byte {
		t.Helper()
		args := []string{"--silent", "--show-error", "--fail", "--no-buffer", "--max-time", "5"}
		if payload != "" {
			file := filepath.Join(root, "request.json")
			if err := os.WriteFile(file, []byte(payload), 0600); err != nil {
				t.Fatal(err)
			}
			args = append(args, "-H", "Content-Type: application/json", "--data-binary", "@"+file)
		}
		args = append(args, "http://"+address+path)
		call := exec.CommandContext(ctx, curl, args...)
		data, err := call.CombinedOutput()
		if err != nil {
			t.Fatalf("curl %s: %v\n%s", path, err, data)
		}
		return data
	}
	created := runCurl("/api/conversations", `{"model_id":"custom/echo"}`)
	healthJSON := runCurl("/api/health", "")
	if !bytes.Contains(healthJSON, []byte(`"dev":false`)) {
		t.Fatalf("production health flag: %s", healthJSON)
	}
	var conv conversation.Conversation
	if err := json.Unmarshal(created, &conv); err != nil || conv.ID == "" {
		t.Fatalf("curl create: %s %v", created, err)
	}
	// M1 shipped-binary acceptance: staged attachments must not change existing
	// string-message/tool inference. Files and DB are confined to this temp home.
	attachmentFile := filepath.Join(root, "notes.txt")
	if err := os.WriteFile(attachmentFile, []byte("staged attachment only"), 0600); err != nil {
		t.Fatal(err)
	}
	uploadCall := exec.CommandContext(ctx, curl, "--silent", "--show-error", "--fail", "--max-time", "5", "-F", "file=@"+attachmentFile+";type=text/plain", "http://"+address+"/api/conversations/"+conv.ID+"/attachments")
	uploaded, err := uploadCall.CombinedOutput()
	if err != nil {
		t.Fatalf("curl attachment upload: %v %s", err, uploaded)
	}
	var staged attachment.Attachment
	if err = json.Unmarshal(uploaded, &staged); err != nil || staged.ID == "" || staged.Status != "processing" {
		t.Fatalf("curl attachment metadata: %s %v", uploaded, err)
	}
	extractedReady := false
	for attempt := 0; attempt < 60; attempt++ {
		metadata := runCurl("/api/attachments/"+staged.ID, "")
		if err = json.Unmarshal(metadata, &staged); err != nil {
			t.Fatal(err)
		}
		if staged.Status == "error" {
			t.Fatalf("attachment extraction failed: %s", metadata)
		}
		if staged.Status == "ready" {
			extractedReady = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !extractedReady {
		t.Fatal("attachment did not become ready")
	}
	attachmentsJSON := runCurl("/api/conversations/"+conv.ID+"/attachments", "")
	if !bytes.Contains(attachmentsJSON, []byte(staged.ID)) {
		t.Fatalf("curl attachment list: %s", attachmentsJSON)
	}
	quotaCall := exec.CommandContext(ctx, curl, "--silent", "--show-error", "--max-time", "5", "--write-out", "\n%{http_code}", "-F", "file=@"+attachmentFile+";type=text/plain", "http://"+address+"/api/conversations/"+conv.ID+"/attachments")
	quotaReply, quotaErr := quotaCall.CombinedOutput()
	if quotaErr != nil || !bytes.HasSuffix(quotaReply, []byte("507")) || !bytes.Contains(quotaReply, []byte(`"code":"attachment_conversation_quota_exceeded"`)) {
		t.Fatalf("compiled quota rejection: %v %s", quotaErr, quotaReply)
	}
	chatBody, _ := json.Marshal(map[string]string{"conversation_id": conv.ID, "message": "hello"})
	stream := runCurl("/api/chat/stream", string(chatBody))
	if !bytes.Contains(stream, []byte("event: token")) || !bytes.Contains(stream, []byte("event: done")) {
		t.Fatalf("curl stream: %s", stream)
	}
	history := runCurl("/api/conversations/"+conv.ID, "")
	var detail struct {
		Messages []conversation.Message `json:"messages"`
	}
	if err := json.Unmarshal(history, &detail); err != nil || len(detail.Messages) != 2 {
		t.Fatalf("curl history: %s %v", history, err)
	}
	skillsJSON := runCurl("/api/skills", "")
	if !bytes.Contains(skillsJSON, []byte(`"name":"example-echo"`)) {
		t.Fatalf("bootstrapped skill API: %s", skillsJSON)
	}
	toolBody, _ := json.Marshal(map[string]string{"conversation_id": conv.ID, "message": "request tool"})
	toolStream := runCurl("/api/chat/stream", string(toolBody))
	if !bytes.Contains(toolStream, []byte("event: tool_call")) || !bytes.Contains(toolStream, []byte("event: tool_result")) || !bytes.Contains(toolStream, []byte("runner_unavailable")) {
		t.Fatalf("curl tool surface: %s", toolStream)
	}
	deleteCall := exec.CommandContext(ctx, curl, "--silent", "--show-error", "--fail", "--max-time", "5", "-X", "DELETE", "http://"+address+"/api/attachments/"+staged.ID)
	if deleted, err := deleteCall.CombinedOutput(); err != nil || !bytes.Contains(deleted, []byte(`"deleted":true`)) {
		t.Fatalf("curl attachment delete: %v %s", err, deleted)
	}
	// M4: the shipped executable extracts Office content before UI work begins.
	var office bytes.Buffer
	archive := zip.NewWriter(&office)
	for name, content := range map[string]string{
		"[Content_Types].xml": `<Types><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<Relationships><Relationship Id="main" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   `<document><p><t>OFFICE_ORCHID</t></p></document>`,
	} {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(entry, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	officeFile := filepath.Join(root, "notes.docx")
	if err := os.WriteFile(officeFile, office.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	call := exec.CommandContext(ctx, curl, "--silent", "--show-error", "--fail", "--max-time", "5", "-F", "file=@"+officeFile+";type=application/vnd.openxmlformats-officedocument.wordprocessingml.document", "http://"+address+"/api/conversations/"+conv.ID+"/attachments")
	data, err = call.CombinedOutput()
	if err != nil {
		t.Fatalf("curl Office upload: %v %s", err, data)
	}
	var document attachment.Attachment
	if err = json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 60; attempt++ {
		data = runCurl("/api/attachments/"+document.ID, "")
		if err = json.Unmarshal(data, &document); err != nil {
			t.Fatal(err)
		}
		if document.Status == "ready" || document.Status == "error" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if document.Status != "ready" {
		t.Fatalf("compiled Office extraction failed: %s", data)
	}
	officeRequest, _ := json.Marshal(map[string]string{"conversation_id": conv.ID, "message": "office check"})
	if reply := runCurl("/api/chat/stream", string(officeRequest)); !bytes.Contains(reply, []byte("event: done")) {
		t.Fatalf("Office stream: %s", reply)
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	pictureFile := filepath.Join(root, "picture.png")
	if err := os.WriteFile(pictureFile, picture.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ model, message string }{{"custom/echo", "image check"}, {"lmstudio/echo", "image plain check"}} {
		created := runCurl("/api/conversations", `{"model_id":"`+tc.model+`"}`)
		var imageConversation conversation.Conversation
		if err := json.Unmarshal(created, &imageConversation); err != nil {
			t.Fatal(err)
		}
		call := exec.CommandContext(ctx, curl, "--silent", "--show-error", "--fail", "--max-time", "5", "-F", "file=@"+pictureFile+";type=image/png", "http://"+address+"/api/conversations/"+imageConversation.ID+"/attachments")
		data, err := call.CombinedOutput()
		if err != nil {
			t.Fatalf("curl image upload: %v %s", err, data)
		}
		var photo attachment.Attachment
		if err = json.Unmarshal(data, &photo); err != nil {
			t.Fatal(err)
		}
		for attempt := 0; attempt < 60; attempt++ {
			data = runCurl("/api/attachments/"+photo.ID, "")
			if err = json.Unmarshal(data, &photo); err != nil {
				t.Fatal(err)
			}
			if photo.Status == "ready" || photo.Status == "error" {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if photo.Status != "ready" || len(photo.Extracted) != 1 || photo.Extracted[0].Meta["thumbnail"] == "" {
			t.Fatalf("compiled image preparation failed: %s", data)
		}
		request, _ := json.Marshal(map[string]string{"conversation_id": imageConversation.ID, "message": tc.message})
		reply := runCurl("/api/chat/stream", string(request))
		if !bytes.Contains(reply, []byte("event: done")) {
			t.Fatalf("curl vision stream=%s", reply)
		}
	}
}
