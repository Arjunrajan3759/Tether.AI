package conversation

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/attachment"
)

// M1.1 upgrades an actual v2 database with existing history and tool data.
func TestM1MigrationFromV2PreservesHistory(t *testing.T) {
	s, path := openTestStore(t)
	ctx := context.Background()
	chat, err := s.Create(ctx, "fixture/model", "Custom title")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Append(ctx, chat.ID, Message{Role: "user", Content: "keep message"}); err != nil {
		t.Fatal(err)
	}
	before, messages, err := s.Get(ctx, chat.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`DROP TABLE attachments; PRAGMA user_version=2`); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var version, count int
	if err = reopened.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 3 {
		t.Fatalf("version=%d %v", version, err)
	}
	if err = reopened.db.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE type='table' AND name='attachments'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("attachment table=%d %v", count, err)
	}
	after, history, err := reopened.Get(ctx, chat.ID)
	if err != nil || before != after || !reflect.DeepEqual(messages, history) {
		t.Fatalf("migration changed history: %+v %+v %v", after, history, err)
	}
	if _, err = reopened.db.Exec(`UPDATE conversations SET model_id='fixture/changed' WHERE id=?`, chat.ID); err == nil {
		t.Fatal("migration lost immutable-model trigger")
	}
}

func TestAttachmentStateAndPathConstraints(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	chat, err := s.Create(ctx, "fixture/model", "")
	if err != nil {
		t.Fatal(err)
	}
	a := attachment.Attachment{ID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ConversationID: chat.ID, Filename: "notes.txt", Mime: "text/plain", SizeBytes: 1, RelativePath: "attachments/" + chat.ID + "/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa_notes.txt", Status: "pending", CreatedAt: time.Now().UTC()}
	for _, bad := range []string{"C:/data/secret", "/data/secret", "attachments/../secret", "attachments/a\\secret", "attachments/a/../../secret"} {
		candidate := a
		candidate.RelativePath = bad
		if err = s.InsertAttachment(ctx, candidate); err == nil {
			t.Fatalf("stored invalid path %q", bad)
		}
		if _, err = s.db.Exec(`INSERT INTO attachments(id,conversation_id,filename,mime,size_bytes,relative_path,status,created_at) VALUES(?,?,?,?,?,?,?,?)`, a.ID, chat.ID, a.Filename, a.Mime, 1, bad, "pending", 1); err == nil {
			t.Fatalf("SQL accepted invalid path %q", bad)
		}
	}
	if err = s.InsertAttachment(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err = s.SetAttachmentStatus(ctx, a.ID, "ready", ""); err == nil {
		t.Fatal("pending skipped processing")
	}
	if err = s.SetAttachmentStatus(ctx, a.ID, "processing", ""); err != nil {
		t.Fatal(err)
	}
	if err = s.SetAttachmentStatus(ctx, a.ID, "pending", ""); err == nil {
		t.Fatal("processing moved backward")
	}
	if err = s.SetAttachmentStatus(ctx, a.ID, "error", "deferred failure"); err != nil {
		t.Fatal(err)
	}
	stored, err := s.GetAttachment(ctx, a.ID)
	if err != nil || stored.Status != "error" || stored.Error != "deferred failure" {
		t.Fatalf("state=%+v %v", stored, err)
	}
	if err = s.SetAttachmentStatus(ctx, a.ID, "ready", ""); err == nil {
		t.Fatal("terminal state changed")
	}
	if err = s.Delete(ctx, chat.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.GetAttachment(ctx, a.ID); !errors.Is(err, attachment.ErrNotFound) {
		t.Fatalf("orphan metadata: %v", err)
	}
}

func TestM1MigrationFailureRollsBackV2(t *testing.T) {
	s, _ := openTestStore(t)
	chat, err := s.Create(context.Background(), "fixture/model", "keep")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Append(context.Background(), chat.ID, Message{Role: "user", Content: "original"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`DROP TABLE attachments; CREATE TABLE attachments (conflicting TEXT); PRAGMA user_version=2`); err != nil {
		t.Fatal(err)
	}
	if err = migrate(context.Background(), s.db); err == nil {
		t.Fatal("conflicting v3 migration succeeded")
	}
	var version int
	if err = s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 2 {
		t.Fatalf("failed migration changed version=%d %v", version, err)
	}
	_, history, err := s.Get(context.Background(), chat.ID)
	if err != nil || len(history) != 1 || history[0].Content != "original" {
		t.Fatalf("failed migration changed history=%+v %v", history, err)
	}
}
