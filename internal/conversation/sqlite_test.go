package conversation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/config"
)

func openTestStore(t *testing.T) (*SQLiteStore, string) {
	t.Helper()
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(context.Background(), paths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, paths.DBPath
}

// TESTS.MD 3.1: schema, constraints and indexes are versioned on first open.
func TestMigrateEmptyAndReopen(t *testing.T) {
	store, path := openTestStore(t)
	var version int
	if err := store.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion {
		t.Fatalf("version=%d", version)
	}
	for _, name := range []string{"conversations", "messages", "messages_conversation_sequence", "conversations_updated_at", "conversations_model_immutable"} {
		var count int
		if err := store.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name=?", name).Scan(&count); err != nil || count != 1 {
			t.Fatalf("missing schema object %s: %v", name, err)
		}
	}
	for _, tc := range []struct {
		table string
		want  []string
	}{
		{"conversations", []string{"id", "model_id", "title", "created_at", "updated_at"}},
		{"messages", []string{"sequence", "id", "conversation_id", "role", "content", "partial", "created_at", "tool_calls", "tool_call_id"}},
	} {
		rows, err := store.db.Query("PRAGMA table_info(" + tc.table + ")")
		if err != nil {
			t.Fatal(err)
		}
		columns := []string{}
		for rows.Next() {
			var cid, notnull, primary int
			var name, kind string
			var defaultValue any
			if err := rows.Scan(&cid, &name, &kind, &notnull, &defaultValue, &primary); err != nil {
				t.Fatal(err)
			}
			columns = append(columns, name)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(columns, tc.want) {
			t.Fatalf("%s columns=%v", tc.table, columns)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("reopen version=%d: %v", version, err)
	}
}

func TestMigrationRollbackAndFutureSchema(t *testing.T) {
	for _, future := range []bool{false, true} {
		t.Run(fmt.Sprint(future), func(t *testing.T) {
			store, path := openTestStore(t)
			// Reset this test-only database to a conflicting unversioned schema, or mark
			// it as coming from a future binary. Production has no schema-reset operation.
			if !future {
				for _, statement := range []string{"DROP TRIGGER conversations_model_immutable", "DROP TABLE messages", "DROP TABLE conversations", "CREATE TABLE messages (legacy TEXT)", "PRAGMA user_version=0"} {
					if _, err := store.db.Exec(statement); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				if _, err := store.db.Exec(fmt.Sprintf("PRAGMA user_version=%d", SchemaVersion+1)); err != nil {
					t.Fatal(err)
				}
			}
			err := migrate(context.Background(), store.db)
			if err == nil {
				t.Fatal("incompatible schema migrated successfully")
			}
			var version int
			if err := store.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
				t.Fatal(err)
			}
			if future {
				if !errors.Is(err, ErrSchemaTooNew) || version != SchemaVersion+1 {
					t.Fatalf("future schema: %d %v", version, err)
				}
			} else {
				var count int
				if err := store.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='conversations'").Scan(&count); err != nil {
					t.Fatal(err)
				}
				if version != 0 || count != 0 {
					t.Fatal("failed migration left partial schema/version")
				}
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			if reopened, err := Open(context.Background(), path); err == nil {
				_ = reopened.Close()
				t.Fatal("Open accepted incompatible schema")
			}
		})
	}
}

// TESTS.MD 3.2: stable metadata, timestamps, and newest-first list order.
func TestStoreCreateListGet(t *testing.T) {
	store, _ := openTestStore(t)
	ctx := context.Background()
	empty, err := store.List(ctx)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty list: %+v %v", empty, err)
	}
	first, err := store.Create(ctx, "ollama/org/model:latest", "First")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Create(ctx, "custom/echo", "Second")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == "" || first.ID == second.ID || first.CreatedAt.IsZero() || first.UpdatedAt.IsZero() {
		t.Fatalf("invalid metadata: %+v %+v", first, second)
	}
	got, messages, err := store.Get(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got != first || messages == nil || len(messages) != 0 {
		t.Fatalf("round trip: %+v %+v", got, messages)
	}
	list, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("list order: %+v", list)
	}
	if err := store.Append(ctx, first.ID, Message{Role: "user", Content: "move to top"}); err != nil {
		t.Fatal(err)
	}
	list, err = store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if list[0].ID != first.ID || !list[0].UpdatedAt.After(first.UpdatedAt) {
		t.Fatal("append did not update recency")
	}
	if _, _, err := store.Get(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing Get: %v", err)
	}
	for _, id := range []string{"plain", "/raw", "ollama/", "ollama/ ", " ollama/raw"} {
		if _, err := store.Create(ctx, id, ""); !errors.Is(err, ErrInvalidModelID) {
			t.Fatalf("model %q accepted: %v", id, err)
		}
	}
}

// TESTS.MD 3.3: insertion order is independent of caller-provided timestamps.
func TestStoreAppendOrderAndRoles(t *testing.T) {
	store, _ := openTestStore(t)
	ctx := context.Background()
	conv, err := store.Create(ctx, "ollama/echo", "")
	if err != nil {
		t.Fatal(err)
	}
	supplied := time.Date(2020, 1, 2, 3, 4, 5, 123, time.FixedZone("offset", 3600))
	for i, role := range []string{"system", "user", "assistant", "tool"} {
		msg := Message{Role: role, Content: fmt.Sprintf("content %d — hello", i), Partial: role == "assistant"}
		if role == "tool" {
			msg.ID = "supplied-id"
			msg.CreatedAt = supplied
		}
		if err := store.Append(ctx, conv.ID, msg); err != nil {
			t.Fatal(err)
		}
	}
	metadata, messages, err := store.Get(ctx, conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 4 || metadata.ModelID != conv.ModelID || !metadata.UpdatedAt.After(conv.UpdatedAt) {
		t.Fatalf("append metadata: %+v %+v", metadata, messages)
	}
	for i, role := range []string{"system", "user", "assistant", "tool"} {
		msg := messages[i]
		if msg.ID == "" || msg.CreatedAt.IsZero() || msg.Role != role || msg.Content != fmt.Sprintf("content %d — hello", i) || msg.Partial != (role == "assistant") {
			t.Fatalf("message %d: %+v", i, msg)
		}
	}
	if messages[3].ID != "supplied-id" || !messages[3].CreatedAt.Equal(supplied) {
		t.Fatal("explicit message metadata lost")
	}
}

// TESTS.MD 3.4: the database itself rejects model mutation, even via raw SQL.
func TestModelIDImmutable(t *testing.T) {
	store, _ := openTestStore(t)
	ctx := context.Background()
	for _, role := range []string{"", "system", "user", "assistant"} {
		conv, err := store.Create(ctx, "ollama/original", role)
		if err != nil {
			t.Fatal(err)
		}
		if role != "" {
			if err := store.Append(ctx, conv.ID, Message{Role: role, Content: "message"}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := store.db.ExecContext(ctx, "UPDATE conversations SET model_id=? WHERE id=?", "custom/replacement", conv.ID); err == nil {
			t.Fatalf("model changed after role %q", role)
		}
		got, _, err := store.Get(ctx, conv.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.ModelID != "ollama/original" {
			t.Fatal("original model lost")
		}
	}
}

func TestAppendTransactionRollbackAndForeignKeys(t *testing.T) {
	store, _ := openTestStore(t)
	ctx := context.Background()
	conv, err := store.Create(ctx, "ollama/echo", "")
	if err != nil {
		t.Fatal(err)
	}
	msg := Message{ID: "duplicate", Role: "user", Content: "first"}
	if err := store.Append(ctx, conv.ID, msg); err != nil {
		t.Fatal(err)
	}
	before, _, err := store.Get(ctx, conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, conv.ID, msg); err == nil {
		t.Fatal("duplicate message inserted")
	}
	after, messages, err := store.Get(ctx, conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after != before || len(messages) != 1 {
		t.Fatal("failed insert did not roll back metadata and messages together")
	}
	if err := store.Append(ctx, "missing", Message{Role: "user"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing append: %v", err)
	}
	if err := store.Append(ctx, conv.ID, Message{Role: "invalid"}); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("invalid role: %v", err)
	}
	if _, err := store.db.Exec(`INSERT INTO messages(id,conversation_id,role,content,created_at) VALUES('orphan','missing','user','x',0)`); err == nil {
		t.Fatal("foreign key not enforced")
	}
}

func TestStoreConcurrentAppend(t *testing.T) {
	store, _ := openTestStore(t)
	ctx := context.Background()
	conv, err := store.Create(ctx, "custom/echo", "")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	failures := make(chan error, 24)
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			failures <- store.Append(ctx, conv.ID, Message{Role: "user", Content: fmt.Sprint(i)})
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	_, messages, err := store.Get(ctx, conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 24 {
		t.Fatalf("lost appends: %d", len(messages))
	}
	seen := map[string]bool{}
	for _, message := range messages {
		if seen[message.Content] {
			t.Fatal("duplicate append")
		}
		seen[message.Content] = true
	}
}

func TestStoreCancellationAndInvalidFiles(t *testing.T) {
	store, _ := openTestStore(t)
	base := context.Background()
	conv, err := store.Create(base, "custom/echo", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(base)
	cancel()
	if _, err := store.Create(ctx, "custom/echo", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("Create cancellation: %v", err)
	}
	if _, err := store.List(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("List cancellation: %v", err)
	}
	if _, _, err := store.Get(ctx, conv.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("Get cancellation: %v", err)
	}
	if err := store.Append(ctx, conv.ID, Message{Role: "user"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Append cancellation: %v", err)
	}
	paths, err := config.ResolvePaths(filepath.Join(t.TempDir(), "new"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, paths.DBPath); !errors.Is(err, context.Canceled) {
		t.Fatalf("Open cancellation: %v", err)
	}
	if _, err := os.Stat(paths.DataDir); !os.IsNotExist(err) {
		t.Fatal("canceled open created directories")
	}
	for _, path := range []string{"", ":memory:", "relative.db", "bad\x00path"} {
		if opened, err := Open(base, path); err == nil {
			_ = opened.Close()
			t.Fatalf("invalid path accepted: %q", path)
		}
	}
	corrupt := filepath.Join(t.TempDir(), "corrupt.db")
	original := []byte("this is not a database")
	if err := os.WriteFile(corrupt, original, 0600); err != nil {
		t.Fatal(err)
	}
	if opened, err := Open(base, corrupt); err == nil {
		_ = opened.Close()
		t.Fatal("corrupt database accepted")
	}
	after, err := os.ReadFile(corrupt)
	if err != nil || !bytes.Equal(after, original) {
		t.Fatal("corrupt database overwritten")
	}
}

func TestDatabaseSpecialPath(t *testing.T) {
	paths, err := config.ResolvePaths(filepath.Join(t.TempDir(), "home # % + ü"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(context.Background(), paths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Create(context.Background(), "custom/echo", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(paths.DBPath); err != nil {
		t.Fatal("URI created a database at the wrong filename")
	}
}
