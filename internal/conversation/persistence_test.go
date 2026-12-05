package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/config"
)

type persistedConversation struct {
	Conversation Conversation
	Messages     []Message
}

// TESTS.MD 3.5: use two distinct OS processes, not just two store objects.
func TestStoreProcessRestart(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	run := func(action, id string) persistedConversation {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, executable, "-test.run=^TestStoreProcessHelper$")
		for _, value := range os.Environ() {
			key, _, _ := strings.Cut(value, "=")
			key = strings.ToUpper(key)
			if key != "TETHER_HOME" && !strings.HasPrefix(key, "TETHER_STORE_TEST_") {
				command.Env = append(command.Env, value)
			}
		}
		command.Env = append(command.Env, "TETHER_HOME="+home, "TETHER_STORE_TEST_ACTION="+action, "TETHER_STORE_TEST_ID="+id)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("store subprocess %s: %v\n%s", action, err, output)
		}
		var snapshot persistedConversation
		// The helper emits JSON before the testing package's trailing PASS output.
		if err := json.NewDecoder(bytes.NewReader(output)).Decode(&snapshot); err != nil {
			t.Fatalf("decode subprocess %s: %v\n%s", action, err, output)
		}
		return snapshot
	}
	written := run("write", "")
	if written.Conversation.ID == "" || len(written.Messages) != 2 {
		t.Fatalf("writer snapshot: %+v", written)
	}
	reopened := run("read", written.Conversation.ID)
	if !reflect.DeepEqual(written, reopened) {
		t.Fatalf("history changed across process restart:\n%+v\n%+v", written, reopened)
	}
}

func TestStoreProcessHelper(t *testing.T) {
	action := os.Getenv("TETHER_STORE_TEST_ACTION")
	if action == "" {
		return
	}
	paths, err := config.ResolvePaths("")
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(context.Background(), paths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id := os.Getenv("TETHER_STORE_TEST_ID")
	if action == "write" {
		conversation, err := store.Create(context.Background(), "ollama/org/echo:latest", "survives process restart")
		if err != nil {
			t.Fatal(err)
		}
		id = conversation.ID
		for _, message := range []Message{{Role: "user", Content: "remember this"}, {Role: "assistant", Content: "partial response", Partial: true}} {
			if err := store.Append(context.Background(), id, message); err != nil {
				t.Fatal(err)
			}
		}
	} else if action != "read" {
		t.Fatalf("unknown helper action %q", action)
	}
	conversation, messages, err := store.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(persistedConversation{conversation, messages}); err != nil {
		t.Fatal(err)
	}
}

// TESTS.MD 3.6: changing the resolved home must not touch the original database.
func TestStoreHomeRelocation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("TETHER_HOME", filepath.Join(root, "original"))
	originalPaths, err := config.ResolvePaths("")
	if err != nil {
		t.Fatal(err)
	}
	original, err := Open(ctx, originalPaths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := original.Create(ctx, "ollama/echo", "original history")
	if err != nil {
		_ = original.Close()
		t.Fatal(err)
	}
	if err := original.Append(ctx, conversation.ID, Message{Role: "user", Content: "keep"}); err != nil {
		_ = original.Close()
		t.Fatal(err)
	}
	if err := original.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(originalPaths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TETHER_HOME", filepath.Join(root, "relocated"))
	movedPaths, err := config.ResolvePaths("")
	if err != nil {
		t.Fatal(err)
	}
	if movedPaths.DBPath == originalPaths.DBPath || filepath.Dir(movedPaths.DBPath) != movedPaths.DataDir {
		t.Fatal("database path did not follow resolved home")
	}
	moved, err := Open(ctx, movedPaths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := moved.List(ctx)
	if err != nil {
		_ = moved.Close()
		t.Fatal(err)
	}
	if len(empty) != 0 {
		_ = moved.Close()
		t.Fatal("new home reused original history")
	}
	if _, err := moved.Create(ctx, "custom/echo", "new home"); err != nil {
		_ = moved.Close()
		t.Fatal(err)
	}
	if err := moved.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(originalPaths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("changing TETHER_HOME modified the original DB")
	}
	reopened, err := Open(ctx, originalPaths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, messages, err := reopened.Get(ctx, conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "original history" || len(messages) != 1 || messages[0].Content != "keep" {
		t.Fatal("original history did not survive home relocation")
	}
}

func TestStoreCloseAndReopen(t *testing.T) {
	store, path := openTestStore(t)
	conversation, err := store.Create(context.Background(), "custom/echo", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.List(context.Background()); err == nil {
		t.Fatal("closed store accepted queries")
	}
	reopened, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, messages, err := reopened.Get(context.Background(), conversation.ID)
	if err != nil || got.ID != conversation.ID || len(messages) != 0 {
		t.Fatalf("reopen: %s %v", fmt.Sprint(got), err)
	}
}
