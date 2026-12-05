package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/config"
	"github.com/tether-ai/tether/internal/conversation"
	"github.com/tether-ai/tether/internal/discovery"
	"gopkg.in/yaml.v3"
)

// TESTS.MD 9.1/9.2/9.4/9.6: a copied standalone executable and home tree,
// launched outside the source checkout, retain models, skills and SQLite history.
func TestBinaryRelocationAndConfiguredProviders(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/prefix/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"org/echo:latest"}]}`)
		case "/prefix/v1/chat/completions":
			var payload struct {
				Model    string                           `json:"model"`
				Messages []struct{ Role, Content string } `json:"messages"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			if payload.Model != "org/echo:latest" || len(payload.Messages) < 2 || payload.Messages[0].Role != "system" || payload.Messages[0].Content != "Portable skill context." {
				t.Errorf("incorrect routing or missing portable skill: %+v", payload)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"portable reply\"}}]}\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer fixture.Close()
	root := t.TempDir()
	source := filepath.Join(root, "original bundle")
	destination := filepath.Join(root, "copied bundle % # 日本語")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	name := "tether"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binary := filepath.Join(source, name)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	goCommand := filepath.Join(runtime.GOROOT(), "bin", "go")
	if runtime.GOOS == "windows" {
		goCommand += ".exe"
	}
	build := exec.CommandContext(ctx, goCommand, "build", "-o", binary, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	info, err := buildinfo.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	cgo := ""
	for _, setting := range info.Settings {
		if setting.Key == "CGO_ENABLED" {
			cgo = setting.Value
		}
	}
	if cgo != "0" {
		t.Fatalf("binary CGO_ENABLED=%q", cgo)
	}
	paths, err := config.ResolvePaths(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Providers.Ollama = ""
	base := fixture.URL + "/prefix/v1/"
	cfg.Providers.LMStudio, cfg.Providers.LlamaCPP, cfg.Providers.LocalAI = base, base, base
	cfg.Providers.TextGen, cfg.Providers.KoboldCPP, cfg.Providers.TabbyAPI = base, base, base
	cfg.Providers.Custom = []config.ProviderConfig{{Name: "configured-only", URL: base}}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ConfigFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(paths.SkillsDir, "portable")
	if err := os.Mkdir(skillDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "skill.yaml"), []byte("name: portable\ndescription: Original location\nsystem: Portable skill context.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	call := func(origin, path, payload string) []byte {
		t.Helper()
		method := http.MethodGet
		if payload != "" {
			method = http.MethodPost
		}
		request, err := http.NewRequest(method, origin+path, strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode < 200 || response.StatusCode >= 300 {
			t.Fatalf("%s: %d %s %v", path, response.StatusCode, body, err)
		}
		return body
	}
	chat := func(origin, provider string) string {
		t.Helper()
		created := call(origin, "/api/conversations", fmt.Sprintf(`{"model_id":%q}`, provider+"/org/echo:latest"))
		var conv conversation.Conversation
		if err := json.Unmarshal(created, &conv); err != nil || conv.ID == "" {
			t.Fatalf("create: %s %v", created, err)
		}
		body := call(origin, "/api/chat/stream", fmt.Sprintf(`{"conversation_id":%q,"message":"relocation check"}`, conv.ID))
		if !bytes.Contains(body, []byte("portable reply")) || !bytes.Contains(body, []byte("event: done")) || bytes.Contains(body, []byte("event: error")) {
			t.Fatalf("stream: %s", body)
		}
		return conv.ID
	}
	origin, stop := startPortableBinary(t, binary, source, root)
	id := chat(origin, "configured-only")
	before := call(origin, "/api/conversations/"+id, "")
	stop()
	copyPortableTree(t, source, destination)
	archived := filepath.Join(root, "unavailable original bundle")
	if err := os.Rename(source, archived); err != nil {
		t.Fatal(err)
	}
	sourceDigest := portableTreeDigest(t, archived)
	if err := os.WriteFile(filepath.Join(destination, "skills", "portable", "skill.yaml"), []byte("name: portable\ndescription: Relocated library\nsystem: Portable skill context.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	origin, stop = startPortableBinary(t, filepath.Join(destination, name), destination, root)
	defer stop()
	if after := call(origin, "/api/conversations/"+id, ""); !bytes.Equal(before, after) {
		t.Fatalf("history changed after relocation:\n%s\n%s", before, after)
	}
	if body := call(origin, "/api/skills", ""); !bytes.Contains(body, []byte("Relocated library")) {
		t.Fatalf("wrong skills location: %s", body)
	}
	var models struct {
		Models   []discovery.Model          `json:"models"`
		Statuses []discovery.ProviderStatus `json:"provider_status"`
	}
	if err := json.Unmarshal(call(origin, "/api/models", ""), &models); err != nil {
		t.Fatal(err)
	}
	if len(models.Models) != 7 || len(models.Statuses) != 7 {
		t.Fatalf("discovery after relocation: %+v", models)
	}
	seen := map[string]bool{}
	for _, item := range models.Models {
		seen[item.ID] = true
	}
	for _, name := range []string{"lmstudio", "llamacpp", "localai", "textgen", "koboldcpp", "tabbyapi", "configured-only"} {
		if !seen[name+"/org/echo:latest"] {
			t.Fatalf("missing namespace %s", name)
		}
		chat(origin, name)
	}
	for _, status := range models.Statuses {
		if !status.OK {
			t.Fatalf("provider failed: %+v", status)
		}
	}
	if body := call(origin, "/", ""); !bytes.Contains(body, []byte("/assets/")) {
		t.Fatal("embedded frontend unavailable without source tree/Node")
	}
	stop()
	if !reflect.DeepEqual(sourceDigest, portableTreeDigest(t, archived)) {
		t.Fatal("relocated process changed original bundle")
	}
}

func startPortableBinary(t *testing.T, binary, home, cwd string) (string, func()) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	command := exec.CommandContext(ctx, binary, "--listen", address)
	command.Dir = cwd
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(strings.ToUpper(key), "TETHER_") && !strings.EqualFold(key, "PATH") {
			command.Env = append(command.Env, entry)
		}
	}
	command.Env = append(command.Env, "TETHER_HOME="+home, "TETHER_DEV=0", "PATH=")
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	if err := command.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	var once sync.Once
	stop := func() { once.Do(func() { cancel(); _ = command.Wait() }) }
	t.Cleanup(stop)
	client := &http.Client{Timeout: time.Second}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		response, err := client.Get("http://" + address + "/api/health")
		if err == nil {
			response.Body.Close()
			if response.StatusCode == 200 {
				return "http://" + address, stop
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	stop()
	t.Fatalf("portable binary unavailable: %s", output.String())
	return "", stop
}

func copyPortableTree(t *testing.T, source, destination string) {
	t.Helper()
	err := filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected file type: %s", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0700)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func portableTreeDigest(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	result := map[string][32]byte{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		result[relative] = sha256.Sum256(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
