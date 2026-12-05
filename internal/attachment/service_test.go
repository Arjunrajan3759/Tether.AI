package attachment_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/tether-ai/tether/internal/attachment"
	"github.com/tether-ai/tether/internal/config"
	"github.com/tether-ai/tether/internal/conversation"
)

func fixture(t *testing.T, limit int64) (*attachment.Service, *conversation.SQLiteStore, config.Paths, string) {
	t.Helper()
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := conversation.Open(context.Background(), paths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service, err := attachment.New(context.Background(), paths.DataDir, store, limit)
	if err != nil {
		t.Fatal(err)
	}
	chat, err := store.Create(context.Background(), "fixture/model", "Keep")
	if err != nil {
		t.Fatal(err)
	}
	return service, store, paths, chat.ID
}

func upload(t *testing.T, service *attachment.Service, id string) attachment.Attachment {
	t.Helper()
	a, err := service.Upload(context.Background(), id, attachment.Upload{Filename: "notes.txt", Mime: "text/plain", Size: -1, Reader: strings.NewReader("portable attachment")})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func regularFiles(t *testing.T, dir string) []string {
	t.Helper()
	result := []string{}
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			result = append(result, path)
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return result
}

// M1.2 and M1.5: actual filesystem plus SQLite, not an in-memory repository.
func TestM1UploadAndDelete(t *testing.T) {
	s, store, paths, id := fixture(t, attachment.DefaultMaxFileBytes)
	a := upload(t, s, id)
	stored, err := store.GetAttachment(context.Background(), a.ID)
	if err != nil || stored.Status != "processing" || stored.SizeBytes != 19 || stored.ConversationID != id {
		t.Fatalf("metadata=%+v %v", stored, err)
	}
	if filepath.IsAbs(stored.RelativePath) || strings.Contains(stored.RelativePath, ":") || !strings.HasPrefix(stored.RelativePath, "attachments/"+id+"/") {
		t.Fatalf("nonportable path %q", stored.RelativePath)
	}
	file := filepath.Join(paths.DataDir, filepath.FromSlash(stored.RelativePath))
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "portable attachment" {
		t.Fatalf("file=%q %v", data, err)
	}
	list, err := s.List(context.Background(), id)
	if err != nil || len(list) != 1 || list[0].ID != a.ID {
		t.Fatalf("list=%+v %v", list, err)
	}
	if err = s.Remove(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.GetAttachment(context.Background(), a.ID); !errors.Is(err, attachment.ErrNotFound) {
		t.Fatalf("row survived: %v", err)
	}
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("file survived: %v", err)
	}
	if files := regularFiles(t, filepath.Join(paths.DataDir, "attachments")); len(files) != 0 {
		t.Fatalf("orphan files: %v", files)
	}
}

// M1.3/M1.4 exercise known and untrusted/unknown lengths and a streaming reader.
func TestM1RejectedUploadsLeaveNoFiles(t *testing.T) {
	s, store, paths, id := fixture(t, 1024)
	for _, tc := range []struct {
		name, filename, mime, body, code string
		size                             int64
	}{
		{"extension", "bad.exe", "application/octet-stream", "MZprogram", "unsupported_media_type", -1},
		{"spoofed type", "bad.txt", "image/png", "hello", "unsupported_media_type", -1},
		{"spoofed content", "bad.pdf", "application/pdf", "not a PDF", "unsupported_media_type", -1},
		{"binary text", "bad.txt", "text/plain", "a\x00b", "unsupported_media_type", -1},
		{"audio disabled", "clip.wav", "audio/wav", "RIFF", "unsupported_media_type", -1},
		{"known oversize", "large.txt", "text/plain", "small", "file_too_large", 1025},
		{"unknown oversize", "large.txt", "text/plain", strings.Repeat("a", 4096), "file_too_large", -1},
		{"lying length", "large.txt", "text/plain", strings.Repeat("a", 4096), "file_too_large", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &countReader{Reader: strings.NewReader(tc.body)}
			_, err := s.Upload(context.Background(), id, attachment.Upload{Filename: tc.filename, Mime: tc.mime, Size: tc.size, Reader: reader})
			var typed *attachment.Error
			if !errors.As(err, &typed) || typed.Code != tc.code {
				t.Fatalf("error=%v", err)
			}
			if tc.size == 1025 && reader.count != 0 {
				t.Fatal("known oversized upload was read")
			}
			if reader.count > 1025 {
				t.Fatalf("oversize upload fully read: %d", reader.count)
			}
			if files := regularFiles(t, filepath.Join(paths.DataDir, "attachments")); len(files) != 0 {
				t.Fatalf("rejected upload wrote files: %v", files)
			}
			list, err := store.ListAttachments(context.Background(), id)
			if err != nil || len(list) != 0 {
				t.Fatalf("rejected upload stored rows: %+v %v", list, err)
			}
		})
	}
}

type countReader struct {
	io.Reader
	count int
}

func (r *countReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.count += n
	return n, err
}

// M1.6: copy the complete closed home, remove the old location, then use only
// newly resolved paths and the same IDs. Merely changing HOME is not relocation.
func TestM1HomeRelocation(t *testing.T) {
	s, store, paths, id := fixture(t, 4096)
	a := upload(t, s, id)
	if err := store.Append(context.Background(), id, conversation.Message{Role: "user", Content: "retain history"}); err != nil {
		t.Fatal(err)
	}
	before, messages, err := store.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "moved home spaces % #")
	source := filepath.Dir(paths.DataDir)
	err = filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
	// Both paths are explicit t.TempDir children, checked before this test move.
	if err = os.Rename(source, source+"-unavailable"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Rename(source+"-unavailable", source) })
	t.Setenv("TETHER_HOME", destination)
	relocated, err := config.ResolvePaths("")
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := conversation.Open(context.Background(), relocated.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	service, err := attachment.New(context.Background(), relocated.DataDir, reopened, 4096)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := service.Get(context.Background(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(relocated.DataDir, filepath.FromSlash(stored.RelativePath)))
	if err != nil || string(data) != "portable attachment" {
		t.Fatalf("relocation lost content: %q %v", data, err)
	}
	after, history, err := reopened.Get(context.Background(), id)
	if err != nil || after != before || len(history) != len(messages) || history[0].Content != "retain history" {
		t.Fatalf("relocation changed conversation: %+v %+v %v", after, history, err)
	}
	if err = service.Remove(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
}

func TestCancellationAndReadFailureCleanUp(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(map[bool]string{false: "reader error", true: "canceled"}[cancelled], func(t *testing.T) {
			s, store, paths, id := fixture(t, 4096)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			reader := &interruptReader{cancel: cancel, cancelled: cancelled}
			_, err := s.Upload(ctx, id, attachment.Upload{Filename: "cancel.txt", Mime: "text/plain", Size: -1, Reader: reader})
			if err == nil {
				t.Fatal("interrupted upload succeeded")
			}
			if files := regularFiles(t, filepath.Join(paths.DataDir, "attachments")); len(files) != 0 {
				t.Fatalf("interrupted upload left files: %v", files)
			}
			list, listErr := store.ListAttachments(context.Background(), id)
			if listErr != nil || len(list) != 0 {
				t.Fatalf("interrupted upload left rows: %v %v", list, listErr)
			}
		})
	}
}

type interruptReader struct {
	once      bool
	cancel    context.CancelFunc
	cancelled bool
}

func (r *interruptReader) Read(p []byte) (int, error) {
	if !r.once {
		r.once = true
		for i := range p {
			p[i] = 'a'
		}
		return len(p), nil
	}
	if r.cancelled {
		r.cancel()
		return 0, context.Canceled
	}
	return 0, io.ErrUnexpectedEOF
}

type failingRepository struct {
	attachment.Repository
	failInsert, failTransition, failRemove bool
}

func (r *failingRepository) InsertAttachment(ctx context.Context, a attachment.Attachment) error {
	if r.failInsert {
		return errors.New("insert failure")
	}
	return r.Repository.InsertAttachment(ctx, a)
}
func (r *failingRepository) SetAttachmentStatus(ctx context.Context, id, status, message string) error {
	if r.failTransition {
		return errors.New("transition failure")
	}
	return r.Repository.SetAttachmentStatus(ctx, id, status, message)
}
func (r *failingRepository) RemoveAttachment(ctx context.Context, id string) error {
	if r.failRemove {
		return errors.New("remove failure")
	}
	return r.Repository.RemoveAttachment(ctx, id)
}

func TestStorageFailuresAndDeleteRollback(t *testing.T) {
	for _, stage := range []string{"insert", "transition", "remove"} {
		t.Run(stage, func(t *testing.T) {
			_, store, paths, id := fixture(t, 4096)
			repo := &failingRepository{Repository: store, failInsert: stage == "insert", failTransition: stage == "transition"}
			s, err := attachment.New(context.Background(), paths.DataDir, repo, 4096)
			if err != nil {
				t.Fatal(err)
			}
			a, err := s.Upload(context.Background(), id, attachment.Upload{Filename: "notes.txt", Mime: "text/plain", Size: -1, Reader: strings.NewReader("keep")})
			if stage != "remove" {
				if err == nil {
					t.Fatal("failed write succeeded")
				}
				if files := regularFiles(t, filepath.Join(paths.DataDir, "attachments")); len(files) != 0 {
					t.Fatalf("orphan files: %v", files)
				}
				list, err := store.ListAttachments(context.Background(), id)
				if err != nil || len(list) != 0 {
					t.Fatalf("orphan rows: %v %v", list, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			repo.failRemove = true
			if err = s.Remove(context.Background(), a.ID); err == nil {
				t.Fatal("failed removal succeeded")
			}
			files := regularFiles(t, filepath.Join(paths.DataDir, "attachments"))
			if len(files) != 1 || strings.HasSuffix(files[0], ".deleting") {
				t.Fatalf("file not restored: %v", files)
			}
			if data, err := os.ReadFile(files[0]); err != nil || string(data) != "keep" {
				t.Fatalf("restored content %q %v", data, err)
			}
			if _, err = store.GetAttachment(context.Background(), a.ID); err != nil {
				t.Fatal("metadata lost")
			}
		})
	}
}

func TestRecoveryUsesCommittedMetadata(t *testing.T) {
	s, store, paths, id := fixture(t, 4096)
	retained, removed := upload(t, s, id), upload(t, s, id)
	for _, a := range []attachment.Attachment{retained, removed} {
		file := filepath.Join(paths.DataDir, filepath.FromSlash(a.RelativePath))
		if err := os.Rename(file, file+".deleting"); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RemoveAttachment(context.Background(), removed.ID); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(paths.DataDir, "attachments", id, ".upload-interrupted")
	if err := os.WriteFile(orphan, []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := attachment.New(context.Background(), paths.DataDir, store, 4096); err != nil {
		t.Fatal(err)
	}
	files := regularFiles(t, filepath.Join(paths.DataDir, "attachments"))
	if len(files) != 1 || files[0] != filepath.Join(paths.DataDir, filepath.FromSlash(retained.RelativePath)) {
		t.Fatalf("recovery files=%v", files)
	}
}

func TestConcurrentUploadsAndConversationCleanup(t *testing.T) {
	s, store, paths, id := fixture(t, 4096)
	other, err := store.Create(context.Background(), "fixture/other", "")
	if err != nil {
		t.Fatal(err)
	}
	kept := upload(t, s, other.ID)
	var wg sync.WaitGroup
	errorsFound := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Upload(context.Background(), id, attachment.Upload{Filename: "notes.txt", Mime: "text/plain", Size: -1, Reader: bytes.NewBufferString("content")})
			errorsFound <- err
		}()
	}
	wg.Wait()
	close(errorsFound)
	for err := range errorsFound {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = s.DeleteConversation(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	files := regularFiles(t, filepath.Join(paths.DataDir, "attachments"))
	if len(files) != 1 {
		t.Fatalf("conversation cleanup=%v", files)
	}
	if _, err = s.Get(context.Background(), kept.ID); err != nil {
		t.Fatal("unrelated attachment removed")
	}
	if err = s.ClearConversations(context.Background()); err != nil {
		t.Fatal(err)
	}
	if files = regularFiles(t, filepath.Join(paths.DataDir, "attachments")); len(files) != 0 {
		t.Fatalf("clear left files: %v", files)
	}
}

func TestFileLimitBoundaryAndSanitizedPaths(t *testing.T) {
	s, store, paths, id := fixture(t, 1024)
	a, err := s.Upload(context.Background(), id, attachment.Upload{Filename: `../../folder\notes.txt`, Mime: "text/plain; charset=utf-8", Size: 1024, Reader: strings.NewReader(strings.Repeat("x", 1024))})
	if err != nil || a.SizeBytes != 1024 || a.Filename != "notes.txt" {
		t.Fatalf("boundary/path=%+v %v", a, err)
	}
	stored, err := store.GetAttachment(context.Background(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.RelativePath != "attachments/"+id+"/"+a.ID+"_notes.txt" {
		t.Fatalf("unsafe path=%q", stored.RelativePath)
	}
	if data, err := os.ReadFile(filepath.Join(paths.DataDir, filepath.FromSlash(stored.RelativePath))); err != nil || len(data) != 1024 {
		t.Fatalf("boundary content=%d %v", len(data), err)
	}
	if attachment.DefaultMaxFileBytes != 80<<20 {
		t.Fatal("default file limit changed")
	}
}
