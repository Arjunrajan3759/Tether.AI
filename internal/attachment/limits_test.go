package attachment_test

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/attachment"
)

func quotaLimits() attachment.Limits {
	return attachment.Limits{MaxConversationBytes: 1 << 20, MaxTotalBytes: 2 << 20, ExtractionTimeout: time.Second}
}
func quotaError(t *testing.T, err error, code string) {
	t.Helper()
	var typed *attachment.Error
	if !errors.As(err, &typed) || typed.Code != code || !strings.Contains(typed.Message, "remove") {
		t.Fatalf("wanted actionable %s, got %v", code, err)
	}
}
func quotaUpload(s *attachment.Service, id string, reader io.Reader, size int64) (attachment.Attachment, error) {
	return s.Upload(context.Background(), id, attachment.Upload{Filename: "notes.txt", Mime: "text/plain", Size: size, Reader: reader})
}

func TestM5ConversationGlobalQuotasAndReopen(t *testing.T) {
	s, store, paths, id := fixture(t, 1<<20)
	ctx := context.Background()
	if err := s.ConfigureLimits(ctx, quotaLimits()); err != nil {
		t.Fatal(err)
	}
	a, err := quotaUpload(s, id, strings.NewReader(""), 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = quotaUpload(s, id, strings.NewReader(""), 0)
	quotaError(t, err, "attachment_conversation_quota_exceeded")
	other, err := store.Create(ctx, "fixture/model", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = quotaUpload(s, other.ID, strings.NewReader("tiny"), 4)
	if err != nil {
		t.Fatal(err)
	}
	third, err := store.Create(ctx, "fixture/model", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = quotaUpload(s, third.ID, strings.NewReader("tiny"), 4)
	quotaError(t, err, "attachment_total_quota_exceeded")
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := attachment.New(ctx, paths.DataDir, store, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err = reopened.ConfigureLimits(ctx, quotaLimits()); err != nil {
		t.Fatal(err)
	}
	_, err = quotaUpload(reopened, third.ID, strings.NewReader("tiny"), 4)
	quotaError(t, err, "attachment_total_quota_exceeded")
	if err = reopened.Remove(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = quotaUpload(reopened, third.ID, strings.NewReader("tiny"), 4); err != nil {
		t.Fatal(err)
	}
	if err = reopened.DeleteConversation(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = quotaUpload(reopened, id, strings.NewReader("tiny"), 4); err != nil {
		t.Fatal(err)
	}
	if err = reopened.ClearConversations(ctx); err != nil {
		t.Fatal(err)
	}
	if files := regularFiles(t, paths.DataDir+"/attachments"); len(files) != 0 {
		t.Fatalf("quota rejection/deletion left files: %v", files)
	}
}

func TestM5StreamedQuotaAndFailedAdmissionLeaveNoCharge(t *testing.T) {
	for _, size := range []int64{-1, 1, 400000} {
		t.Run(strconv.FormatInt(size, 10), func(t *testing.T) {
			s, store, paths, id := fixture(t, 1<<20)
			if err := s.ConfigureLimits(context.Background(), quotaLimits()); err != nil {
				t.Fatal(err)
			}
			reader := &countingQuotaReader{reader: strings.NewReader(strings.Repeat("x", 400000))}
			_, err := quotaUpload(s, id, reader, size)
			quotaError(t, err, "attachment_conversation_quota_exceeded")
			if reader.read >= 400000 {
				t.Fatal("quota overflow was fully consumed")
			}
			files, err := store.ListAttachments(context.Background(), id)
			if err != nil || len(files) != 0 {
				t.Fatalf("failed upload kept rows: %+v %v", files, err)
			}
			if files := regularFiles(t, paths.DataDir+"/attachments"); len(files) != 0 {
				t.Fatal(files)
			}
			if _, err = quotaUpload(s, id, strings.NewReader("small"), 5); err != nil {
				t.Fatalf("failed stream consumed quota: %v", err)
			}
		})
	}
	s, store, paths, id := fixture(t, 4096)
	_ = s.Close()
	repo := &failingRepository{Repository: store, failInsert: true}
	failing, err := attachment.New(context.Background(), paths.DataDir, repo, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if err = failing.ConfigureLimits(context.Background(), quotaLimits()); err != nil {
		t.Fatal(err)
	}
	if _, err = quotaUpload(failing, id, strings.NewReader("small"), 5); err == nil {
		t.Fatal("injected failure missing")
	}
	repo.failInsert = false
	if _, err = quotaUpload(failing, id, strings.NewReader("small"), 5); err != nil {
		t.Fatalf("rollback charged quota: %v", err)
	}
}

type countingQuotaReader struct {
	reader io.Reader
	read   int
}

func (r *countingQuotaReader) Read(p []byte) (int, error) {
	n, e := r.reader.Read(p)
	r.read += n
	return n, e
}

type concurrentQuotaReader struct {
	reader       io.Reader
	active, peak *atomic.Int32
}

func (r concurrentQuotaReader) Read(p []byte) (int, error) {
	n := r.active.Add(1)
	for old := r.peak.Load(); n > old; old = r.peak.Load() {
		if r.peak.CompareAndSwap(old, n) {
			break
		}
	}
	defer r.active.Add(-1)
	time.Sleep(time.Millisecond)
	return r.reader.Read(p)
}

func TestM5ConcurrentQuotaAdmissionsAndWorkerBound(t *testing.T) {
	s, store, paths, id := fixture(t, 4096)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.ConfigureLimits(ctx, quotaLimits()); err != nil {
		t.Fatal(err)
	}
	e := &blockingExtractor{entered: make(chan struct{}, 2)}
	if err := s.EnableExtraction(ctx, attachment.ExtractOptions{MaxPages: 50, MaxTextBytes: attachment.DefaultMaxTextBytes}, e); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ids := []string{id}
	for i := 0; i < 2; i++ {
		c, err := store.Create(ctx, "fixture/model", "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	var wg sync.WaitGroup
	var accepted, active, peak atomic.Int32
	errorsOut := make(chan error, 18)
	for i := 0; i < 18; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.Upload(ctx, ids[i%len(ids)], attachment.Upload{Filename: "notes.txt", Mime: "text/plain", Size: -1, Reader: concurrentQuotaReader{strings.NewReader("small"), &active, &peak}})
			if err == nil {
				accepted.Add(1)
			} else {
				errorsOut <- err
			}
		}(i)
	}
	wg.Wait()
	close(errorsOut)
	for err := range errorsOut {
		var typed *attachment.Error
		if !errors.As(err, &typed) || (typed.Code != "attachment_conversation_quota_exceeded" && typed.Code != "attachment_total_quota_exceeded") {
			t.Fatalf("concurrency failure: %v", err)
		}
	}
	if accepted.Load() != 2 || peak.Load() != 1 {
		t.Fatalf("quota/IO bound: accepted=%d peak=%d", accepted.Load(), peak.Load())
	}
	for i := 0; i < 2; i++ {
		select {
		case <-e.entered:
		case <-ctx.Done():
			t.Fatal("extraction deadlock")
		}
	}
	if e.peak.Load() != 2 {
		t.Fatalf("worker count=%d", e.peak.Load())
	}
	if err := s.ClearConversations(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if e.active.Load() != 0 || e.peak.Load() > 2 {
		t.Fatal("extractor leak/unbounded concurrency")
	}
	files, err := store.ListAttachments(context.Background(), "")
	if err != nil || len(files) != 0 || len(regularFiles(t, paths.DataDir+"/attachments")) != 0 {
		t.Fatalf("late rows/files: %+v %v", files, err)
	}
}

func TestM5ExtractionDeadlineIsVisibleAndReleasesWorkers(t *testing.T) {
	s, _, _, id := fixture(t, 4096)
	limits := attachment.DefaultLimits()
	limits.ExtractionTimeout = 100 * time.Millisecond
	if err := s.ConfigureLimits(context.Background(), limits); err != nil {
		t.Fatal(err)
	}
	e := &blockingExtractor{entered: make(chan struct{}, 3)}
	if err := s.EnableExtraction(context.Background(), attachment.ExtractOptions{MaxPages: 50, MaxTextBytes: 1024}, e); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for i := 0; i < 3; i++ {
		a, err := quotaUpload(s, id, strings.NewReader("small"), 5)
		if err != nil {
			t.Fatal(err)
		}
		result := waitAttachment(t, s, a.ID, "error")
		if !strings.Contains(result.Error, "timed out") || len(result.Extracted) != 0 {
			t.Fatalf("timeout hidden: %+v", result)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if e.active.Load() != 0 {
		t.Fatal("deadline left active worker")
	}
	if err := s.ConfigureLimits(context.Background(), limits); err == nil {
		t.Fatal("limits changed after startup")
	}
}

func TestM5LegacyPreparedBytesAreChargedAndCleanupOmitsContent(t *testing.T) {
	s, store, _, id := fixture(t, 4096)
	if err := s.ConfigureLimits(context.Background(), quotaLimits()); err != nil {
		t.Fatal(err)
	}
	a, err := quotaUpload(s, id, strings.NewReader("small"), 5)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.CompleteAttachment(context.Background(), a.ID, []attachment.ContentPart{{Type: "text", Text: strings.Repeat("x", 2<<20)}}, ""); err != nil {
		t.Fatal(err)
	}
	usage, err := store.AttachmentUsage(context.Background(), id, 1, 1)
	if err != nil || usage.ConversationBytes < 2<<20 || usage.TotalBytes != usage.ConversationBytes {
		t.Fatalf("prepared bytes not charged: %+v %v", usage, err)
	}
	files, err := store.ListAttachmentFiles(context.Background(), id)
	if err != nil || len(files) != 1 || files[0].ID != a.ID || len(files[0].Extracted) != 0 {
		t.Fatalf("cleanup loaded content: %+v %v", files, err)
	}
	_, err = quotaUpload(s, id, strings.NewReader("small"), 5)
	quotaError(t, err, "attachment_conversation_quota_exceeded")
	if err = s.ClearConversations(context.Background()); err != nil {
		t.Fatal(err)
	}
}
