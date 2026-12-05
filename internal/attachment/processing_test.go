package attachment_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/attachment"
	"github.com/tether-ai/tether/internal/attachment/extractors"
)

func waitAttachment(t *testing.T, s *attachment.Service, id, status string) attachment.Attachment {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		a, err := s.Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if a.Status == status {
			return a
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("attachment %s never became %s", id, status)
	return attachment.Attachment{}
}

type delayedCancelExtractor struct {
	entered, canceled, release chan struct{}
	startOnce, cancelOnce      sync.Once
}

func (*delayedCancelExtractor) Name() string                  { return "delayed" }
func (*delayedCancelExtractor) CanHandle(mime, _ string) bool { return mime == "text/plain" }
func (e *delayedCancelExtractor) Extract(ctx context.Context, _ string, _ attachment.ExtractOptions) ([]attachment.ContentPart, error) {
	e.startOnce.Do(func() { close(e.entered) })
	<-ctx.Done()
	e.cancelOnce.Do(func() { close(e.canceled) })
	<-e.release
	return nil, ctx.Err()
}

type gatedUploadReader struct {
	entered, release chan struct{}
	reader           io.Reader
	once             sync.Once
}

func (r *gatedUploadReader) Read(p []byte) (int, error) {
	r.once.Do(func() { close(r.entered); <-r.release })
	return r.reader.Read(p)
}

func TestCanceledDeletionReleasesFlagsDuringUnrelatedUpload(t *testing.T) {
	s, store, _, id := fixture(t, 4096)
	upload(t, s, id)
	other, err := store.Create(context.Background(), "fixture/other", "")
	if err != nil {
		t.Fatal(err)
	}
	e := &delayedCancelExtractor{entered: make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{})}
	if err = s.EnableExtraction(context.Background(), attachment.ExtractOptions{MaxPages: 50, MaxTextBytes: 1024}, e); err != nil {
		t.Fatal(err)
	}
	releaseExtract := sync.OnceFunc(func() { close(e.release) })
	defer func() { releaseExtract(); _ = s.Close() }()
	select {
	case <-e.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	deleted := make(chan error, 1)
	go func() { deleted <- s.DeleteConversation(ctx, id) }()
	select {
	case <-e.canceled:
	case <-time.After(time.Second):
		t.Fatal("deletion did not cancel extractor")
	}
	r := &gatedUploadReader{entered: make(chan struct{}), release: make(chan struct{}), reader: strings.NewReader("unrelated")}
	releaseUpload := sync.OnceFunc(func() { close(r.release) })
	defer releaseUpload()
	uploadDone := make(chan error, 1)
	go func() {
		_, err := s.Upload(context.Background(), other.ID, attachment.Upload{Filename: "other.txt", Mime: "text/plain", Size: -1, Reader: r})
		uploadDone <- err
	}()
	select {
	case <-r.entered:
	case <-time.After(time.Second):
		t.Fatal("unrelated upload did not start")
	}
	select {
	case err := <-deleted:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("delete=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled deletion waited on unrelated upload")
	}
	releaseExtract()
	releaseUpload()
	if err = <-uploadDone; err != nil {
		t.Fatal(err)
	}
	if _, err = s.Upload(context.Background(), id, attachment.Upload{Filename: "retry.txt", Mime: "text/plain", Size: -1, Reader: strings.NewReader("retry")}); err != nil {
		t.Fatalf("deletion left conversation blocked: %v", err)
	}
}

func TestM2WorkersResumeM1AndPersistReadyText(t *testing.T) {
	s, store, _, id := fixture(t, 4096)
	a := upload(t, s, id) // staged before extraction is configured, as in an M1 home
	if err := s.EnableExtraction(context.Background(), attachment.ExtractOptions{MaxPages: 50, MaxTextBytes: 1024}, extractors.Text{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	ready := waitAttachment(t, s, a.ID, "ready")
	if len(ready.Extracted) != 1 || ready.Extracted[0].Text != "portable attachment" {
		t.Fatalf("ready=%+v", ready)
	}
	stored, err := store.GetAttachment(context.Background(), a.ID)
	if err != nil || stored.Extracted[0].Text != "portable attachment" {
		t.Fatalf("not persisted: %+v %v", stored, err)
	}
	if err = s.EnableExtraction(context.Background(), attachment.ExtractOptions{MaxPages: 50, MaxTextBytes: 1024}, extractors.Text{}); err == nil {
		t.Fatal("registry mutated after startup")
	}
}

type blockingExtractor struct {
	entered      chan struct{}
	active, peak atomic.Int32
}

func (*blockingExtractor) Name() string                  { return "blocking" }
func (*blockingExtractor) CanHandle(mime, _ string) bool { return mime == "text/plain" }
func (e *blockingExtractor) Extract(ctx context.Context, _ string, _ attachment.ExtractOptions) ([]attachment.ContentPart, error) {
	n := e.active.Add(1)
	for old := e.peak.Load(); n > old; old = e.peak.Load() {
		if e.peak.CompareAndSwap(old, n) {
			break
		}
	}
	defer e.active.Add(-1)
	e.entered <- struct{}{}
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestM2DeletingProcessingFilesCancelsAndJoins(t *testing.T) {
	s, store, paths, id := fixture(t, 4096)
	a, b, c := upload(t, s, id), upload(t, s, id), upload(t, s, id)
	e := &blockingExtractor{entered: make(chan struct{}, 3)}
	if err := s.EnableExtraction(context.Background(), attachment.ExtractOptions{MaxPages: 50, MaxTextBytes: 1024}, e); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for i := 0; i < 2; i++ {
		select {
		case <-e.entered:
		case <-time.After(3 * time.Second):
			t.Fatal("worker did not start")
		}
	}
	if e.peak.Load() != 2 {
		t.Fatalf("worker bound=%d", e.peak.Load())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.Remove(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetAttachment(context.Background(), a.ID); !errors.Is(err, attachment.ErrNotFound) {
		t.Fatalf("late row after delete: %v", err)
	}
	if err := s.ClearConversations(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if e.active.Load() != 0 || e.peak.Load() > 2 {
		t.Fatalf("extractors leaked: active=%d peak=%d", e.active.Load(), e.peak.Load())
	}
	for _, file := range []attachment.Attachment{b, c} {
		if _, err := s.Get(context.Background(), file.ID); !errors.Is(err, attachment.ErrNotFound) {
			t.Fatal("deleted attachment returned")
		}
	}
	if files := regularFiles(t, paths.DataDir+"/attachments"); len(files) != 0 {
		t.Fatalf("processing delete left files=%v", files)
	}
}

func TestM2PromptReadyOnlyAndBudget(t *testing.T) {
	files := []attachment.Attachment{
		{Filename: "pending.txt", Status: "processing", Extracted: []attachment.ContentPart{{Type: "text", Text: "do not send pending"}}},
		{Filename: "broken.txt", Status: "error", Extracted: []attachment.ContentPart{{Type: "text", Text: "do not send error"}}},
		{Filename: "picture.png", Status: "ready", Extracted: []attachment.ContentPart{{Type: "image_url", ImageURL: "data:image/png;base64,AA=="}}},
		{Filename: "report.pdf", Status: "ready", Extracted: []attachment.ContentPart{{Type: "text", Text: strings.Repeat("界", 5000), Meta: map[string]string{"page": "2"}}}},
	}
	text := attachment.Prompt(files, 256)
	if len(text) > 256 || !strings.Contains(text, "[Attachment: report.pdf") || !strings.Contains(text, "page 2") || !strings.Contains(text, "Truncated") || strings.Contains(text, "do not send") || strings.Contains(text, "base64") {
		t.Fatalf("prompt=%q", text)
	}
}
