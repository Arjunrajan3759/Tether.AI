package conversation

import (
	"context"
	"errors"
	"testing"
)

func TestPermanentDeleteAndClear(t *testing.T) {
	store, path := openTestStore(t)
	ctx := context.Background()
	a, _ := store.Create(ctx, "fixture/a", "")
	b, _ := store.Create(ctx, "fixture/b", "")
	for _, id := range []string{a.ID, b.ID} {
		if err := store.Append(ctx, id, Message{Role: "user", Content: "Private history"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Get(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted conversation can be read")
	}
	if err := store.Append(ctx, a.ID, Message{Role: "assistant", Content: "late response"}); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted history can be recreated")
	}
	var count int
	if err := store.db.QueryRow(`SELECT count(*) FROM messages WHERE conversation_id=?`, a.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("messages survived deletion")
	}
	if _, history, err := store.Get(ctx, b.ID); err != nil || len(history) != 1 {
		t.Fatal("unrelated chat changed")
	}
	if err := store.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.Clear(ctx); err != nil {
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
	list, err := reopened.List(ctx)
	if err != nil || len(list) != 0 {
		t.Fatal("cleared chats returned after reopen")
	}
	if err := reopened.db.QueryRow(`SELECT count(*) FROM messages`).Scan(&count); err != nil || count != 0 {
		t.Fatal("history survived clear")
	}
}
