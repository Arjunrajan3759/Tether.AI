package conversation

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"

	shared "github.com/tether-ai/tether/internal/types"
)

func TestMigrateV1ToolMetadataAndPersistence(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := legacy.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateV1(ctx, tx); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`PRAGMA user_version=1`,
		`INSERT INTO conversations(id,model_id,title,created_at,updated_at) VALUES('legacy','custom/echo','keep',1,1)`,
		`INSERT INTO messages(id,conversation_id,role,content,created_at) VALUES('old-message','legacy','user','original',1)`,
	} {
		if _, err := tx.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	_, messages, err := store.Get(ctx, "legacy")
	if err != nil || len(messages) != 1 || messages[0].Content != "original" || len(messages[0].ToolCalls) != 0 || messages[0].ToolCallID != "" {
		t.Fatalf("migration lost old history: %+v %v", messages, err)
	}
	call := shared.ToolCall{ID: "call_1", Type: "function", Function: shared.ToolFunction{Name: "echo", Arguments: `{"text":"hello"}`}}
	if err := store.Append(ctx, "legacy", Message{Role: "assistant", ToolCalls: []shared.ToolCall{call}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, "legacy", Message{Role: "tool", ToolCallID: call.ID, Content: `{"error":"runner unavailable"}`}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	_, messages, err = reopened.Get(ctx, "legacy")
	if err != nil || len(messages) != 3 || !reflect.DeepEqual(messages[1].ToolCalls, []shared.ToolCall{call}) || messages[2].ToolCallID != call.ID {
		t.Fatalf("tool metadata lost: %+v %v", messages, err)
	}
	var version int
	if err := reopened.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("version=%d %v", version, err)
	}
}
