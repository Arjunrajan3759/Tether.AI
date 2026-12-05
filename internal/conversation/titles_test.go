package conversation

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestContentTitleAndStableCustomNames(t *testing.T) {
	store, _ := openTestStore(t)
	ctx := context.Background()
	for _, title := range []string{"", "New chat", "model:latest", "provider/model:latest", "My custom title"} {
		conv, err := store.Create(ctx, "provider/model:latest", title)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Append(ctx, conv.ID, Message{Role: "system", Content: "Not the title"}); err != nil {
			t.Fatal(err)
		}
		if err := store.Append(ctx, conv.ID, Message{Role: "user", Content: "  Help me plan\n a weekend trip  "}); err != nil {
			t.Fatal(err)
		}
		if err := store.Append(ctx, conv.ID, Message{Role: "user", Content: "A later subject"}); err != nil {
			t.Fatal(err)
		}
		got, messages, err := store.Get(ctx, conv.ID)
		if err != nil {
			t.Fatal(err)
		}
		wanted := "Help me plan a weekend trip"
		if title == "My custom title" {
			wanted = title
		}
		if got.Title != wanted || got.ModelID != conv.ModelID || messages[1].Content != "  Help me plan\n a weekend trip  " {
			t.Fatalf("unexpected title/model/history: %+v %+v", got, messages)
		}
	}
	long := titleFromMessage(strings.Repeat("旅行の計画 ", 30))
	if !utf8.ValidString(long) || len([]rune(long)) > 60 || !strings.HasSuffix(long, "…") {
		t.Fatalf("bad Unicode title: %q", long)
	}
	if titleFromMessage(" \n\t") != "New chat" {
		t.Fatal("empty message needs a placeholder")
	}
}

func TestLegacyTitleRepairPreservesHistoryAndRecency(t *testing.T) {
	store, path := openTestStore(t)
	ctx := context.Background()
	conv, err := store.Create(ctx, "provider/org/model:latest", "New chat")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, conv.ID, Message{Role: "user", Content: "Explain black holes"}); err != nil {
		t.Fatal(err)
	}
	// Emulate an older client's saved model-name title.
	if _, err := store.db.Exec(`UPDATE conversations SET title=? WHERE id=?`, "org/model:latest", conv.ID); err != nil {
		t.Fatal(err)
	}
	before, messages, err := store.Get(ctx, conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	after, saved, err := store.Get(ctx, conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	before.Title = "Explain black holes"
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(messages, saved) {
		t.Fatalf("repair modified other data: %+v %+v", before, after)
	}
	if err := repairTitles(ctx, store.db); err != nil {
		t.Fatal(err)
	}
	again, _, err := store.Get(ctx, conv.ID)
	if err != nil || !reflect.DeepEqual(after, again) {
		t.Fatal("title repair is not idempotent")
	}
}

func TestFailedFirstAppendRollsBackTitle(t *testing.T) {
	store, _ := openTestStore(t)
	ctx := context.Background()
	first, err := store.Create(ctx, "provider/model", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, first.ID, Message{ID: "duplicate", Role: "user", Content: "First chat"}); err != nil {
		t.Fatal(err)
	}
	second, err := store.Create(ctx, "provider/model", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, second.ID, Message{ID: "duplicate", Role: "user", Content: "Must not become a title"}); err == nil {
		t.Fatal("duplicate insert succeeded")
	}
	after, messages, err := store.Get(ctx, second.ID)
	if err != nil || !reflect.DeepEqual(second, after) || len(messages) != 0 {
		t.Fatal("failed append changed title or metadata")
	}
}
