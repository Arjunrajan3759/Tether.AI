package attachment_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tether-ai/tether/internal/attachment"
	"github.com/tether-ai/tether/internal/attachment/extractors"
)

func TestM3ImageAdmissionCapsLeaveNoOrphans(t *testing.T) {
	s, store, paths, id := fixture(t, 1<<20)
	if err := s.EnableExtraction(context.Background(), attachment.ExtractOptions{MaxPages: 50, MaxTextBytes: 1024, MaxImageBytes: 256}, extractors.Image{}); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var source bytes.Buffer
	if err := png.Encode(&source, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	_, err := s.Upload(context.Background(), id, attachment.Upload{Filename: "oversize.png", Mime: "image/png", Size: -1, Reader: bytes.NewReader(append(source.Bytes(), bytes.Repeat([]byte{1}, 1024)...))})
	var typed *attachment.Error
	if !errors.As(err, &typed) || typed.Code != "image_too_large" {
		t.Fatalf("image cap bypass=%v", err)
	}
	if files := regularFiles(t, filepath.Join(paths.DataDir, "attachments")); len(files) != 0 {
		t.Fatalf("oversize image left files %v", files)
	}
	list, err := store.ListAttachments(context.Background(), id)
	if err != nil || len(list) != 0 {
		t.Fatalf("oversize image left metadata %v %v", list, err)
	}
}

func TestM3EightImageLimit(t *testing.T) {
	s, store, paths, id := fixture(t, 4096)
	var source bytes.Buffer
	if err := png.Encode(&source, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		if _, err := s.Upload(context.Background(), id, attachment.Upload{Filename: "picture.png", Mime: "image/png", Size: -1, Reader: bytes.NewReader(source.Bytes())}); err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.Upload(context.Background(), id, attachment.Upload{Filename: "ninth.png", Mime: "image/png", Size: -1, Reader: bytes.NewReader(source.Bytes())})
	var typed *attachment.Error
	if !errors.As(err, &typed) || typed.Code != "image_limit_exceeded" {
		t.Fatalf("image count bypass=%v", err)
	}
	if files := regularFiles(t, filepath.Join(paths.DataDir, "attachments")); len(files) != 8 {
		t.Fatalf("unexpected image file count=%d", len(files))
	}
	list, err := store.ListAttachments(context.Background(), id)
	if err != nil || len(list) != 8 {
		t.Fatalf("unexpected image rows=%d %v", len(list), err)
	}
}

func TestM3PreparedImageSurvivesServiceReopenAndDeletion(t *testing.T) {
	s, store, paths, id := fixture(t, 4096)
	if err := s.EnableExtraction(context.Background(), attachment.ExtractOptions{MaxPages: 50, MaxTextBytes: 1024}, extractors.Image{}); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	a, err := s.Upload(context.Background(), id, attachment.Upload{Filename: "image.png", Mime: "image/png", Size: -1, Reader: bytes.NewReader(raw.Bytes())})
	if err != nil {
		t.Fatal(err)
	}
	a = waitAttachment(t, s, a.ID, "ready")
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := attachment.New(context.Background(), paths.DataDir, store, 4096)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := reopened.Get(context.Background(), a.ID)
	if err != nil || len(stored.Extracted) != 1 || stored.Extracted[0].ImageURL != a.Extracted[0].ImageURL {
		t.Fatalf("prepared image not portable/persistent: %v", err)
	}
	_, images, err := attachment.ImagePlan([]attachment.Attachment{stored}, true)
	if err != nil || len(images) != 1 {
		t.Fatal("reopened image unavailable")
	}
	if err = reopened.Remove(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.GetAttachment(context.Background(), a.ID); !errors.Is(err, attachment.ErrNotFound) {
		t.Fatal("image metadata survived removal")
	}
	if files := regularFiles(t, filepath.Join(paths.DataDir, "attachments")); len(files) != 0 {
		t.Fatalf("image file survived removal: %v", files)
	}
	if strings.Contains(stored.RelativePath, ":") {
		t.Fatal("absolute image path stored")
	}
}
