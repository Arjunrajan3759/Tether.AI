package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/attachment"
)

func TestM5HTTPQuotaCodesAndRemovalRecovery(t *testing.T) {
	_, store, paths, id := attachmentFixture(t)
	s, err := attachment.New(context.Background(), paths.DataDir, store, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ConfigureLimits(context.Background(), attachment.Limits{MaxConversationBytes: 1 << 20, MaxTotalBytes: 2 << 20, ExtractionTimeout: time.Second}); err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(New(Options{Store: store, Attachments: s, MaxAttachmentBytes: 1 << 20}))
	defer api.Close()
	upload := func(id string) (int, []byte) {
		return multipartUpload(t, api.URL+"/api/conversations/"+id+"/attachments", "notes.txt", "text/plain", "tiny", false, true)
	}
	code, data := upload(id)
	if code != 201 {
		t.Fatalf("first upload %d %s", code, data)
	}
	var first attachment.Attachment
	if err = json.Unmarshal(data, &first); err != nil {
		t.Fatal(err)
	}
	code, data = upload(id)
	if code != 507 || !strings.Contains(string(data), `"code":"attachment_conversation_quota_exceeded"`) {
		t.Fatalf("quota %d %s", code, data)
	}
	other, err := store.Create(context.Background(), "fixture/model", "")
	if err != nil {
		t.Fatal(err)
	}
	if code, data = upload(other.ID); code != 201 {
		t.Fatalf("second chat %d %s", code, data)
	}
	third, err := store.Create(context.Background(), "fixture/model", "")
	if err != nil {
		t.Fatal(err)
	}
	code, data = upload(third.ID)
	if code != 507 || !strings.Contains(string(data), `"code":"attachment_total_quota_exceeded"`) {
		t.Fatalf("global quota %d %s", code, data)
	}
	if err = s.Remove(context.Background(), first.ID); err != nil {
		t.Fatal(err)
	}
	if code, data = upload(third.ID); code != 201 {
		t.Fatalf("quota not released %d %s", code, data)
	}
}
