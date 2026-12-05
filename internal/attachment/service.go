package attachment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Service struct {
	root                            string
	repo                            Repository
	maxBytes                        int64
	gate                            chan struct{}
	extractOptions                  ExtractOptions
	extractors                      []Extractor
	extractMimes                    []string
	stop                            context.CancelFunc
	workers                         sync.WaitGroup
	jobs                            map[string]*extractionJob
	stateMu                         sync.Mutex
	wake                            chan struct{}
	removing                        map[string]bool
	clearingFiles                   bool
	limits                          Limits
	limitsConfigured, uploadStarted bool
}

func New(ctx context.Context, dataDir string, repo Repository, maxBytes int64) (*Service, error) {
	if !filepath.IsAbs(dataDir) || repo == nil || maxBytes <= 0 || maxBytes > 1<<40 {
		return nil, fmt.Errorf("resolved data directory, repository and valid file limit are required")
	}
	s := &Service{root: filepath.Join(dataDir, "attachments"), repo: repo, maxBytes: maxBytes, gate: make(chan struct{}, 1), jobs: map[string]*extractionJob{}, removing: map[string]bool{}, wake: make(chan struct{}, 2)}
	s.limits = DefaultLimits()
	if err := os.MkdirAll(s.root, 0700); err != nil {
		return nil, err
	}
	if err := s.checkRoot(); err != nil {
		return nil, err
	}
	// Recover interrupted uploads/deletions before serving requests. Only files
	// within this service's directory are inspected; symlinks are never followed.
	if err := s.recover(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Service) acquire(ctx context.Context) error {
	select {
	case s.gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-s.gate
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (s *Service) release() { <-s.gate }

func validID(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == 16 && strings.ToLower(id) == id
}
func (s *Service) checkRoot() error {
	info, err := os.Lstat(s.root)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("attachment root must be a real directory")
	}
	return nil
}

// Paths are derived here only and checked on every access, including symlink
// components. RelativePath is never accepted from an HTTP caller.
func (s *Service) fullPath(a Attachment) (string, error) {
	if !validID(a.ID) || !validID(a.ConversationID) {
		return "", fmt.Errorf("invalid attachment identifier")
	}
	want := "attachments/" + a.ConversationID + "/" + a.ID + "_" + safeFilename(a.Filename)
	if a.RelativePath != want {
		return "", fmt.Errorf("invalid attachment relative path")
	}
	if err := s.checkRoot(); err != nil {
		return "", err
	}
	dir := filepath.Join(s.root, a.ConversationID)
	info, err := os.Lstat(dir)
	if err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
		return "", fmt.Errorf("attachment directory must not be a symlink")
	}
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	file := filepath.Join(dir, a.ID+"_"+safeFilename(a.Filename))
	if info, err := os.Lstat(file); err == nil && !info.Mode().IsRegular() {
		return "", fmt.Errorf("attachment must be a regular file")
	} else if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return file, nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func (s *Service) Upload(ctx context.Context, conversationID string, in Upload) (result Attachment, err error) {
	if err = s.acquire(ctx); err != nil {
		return
	}
	defer s.release()
	s.uploadStarted = true
	s.stateMu.Lock()
	blocked := s.clearingFiles || s.removing[conversationID]
	s.stateMu.Unlock()
	if blocked {
		return result, &Error{"attachment_busy", "attachments are being deleted"}
	}
	if !validID(conversationID) {
		return result, &Error{"conversation_not_found", "conversation not found"}
	}
	exists, err := s.repo.ConversationExists(ctx, conversationID)
	if err != nil {
		return result, err
	}
	if !exists {
		return result, &Error{"conversation_not_found", "conversation not found"}
	}
	if in.Reader == nil {
		return result, &Error{"invalid_request", "a file is required"}
	}
	if in.Size > s.maxBytes {
		return result, &Error{"file_too_large", "file exceeds the configured byte limit"}
	}
	reader := contextReader{ctx, in.Reader}
	prefix := make([]byte, min(int64(512), s.maxBytes+1))
	n, readErr := io.ReadFull(reader, prefix)
	prefix = prefix[:n]
	if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
		return result, readErr
	}
	if int64(n) > s.maxBytes {
		return result, &Error{"file_too_large", "file exceeds the configured byte limit"}
	}
	media, err := validate(in.Filename, in.Mime, prefix)
	if err != nil {
		return result, err
	}
	imageLimit := DefaultMaxImageBytes
	if s.extractOptions.MaxImageBytes > 0 {
		imageLimit = s.extractOptions.MaxImageBytes
	}
	fileLimit := s.maxBytes
	if IsImage(media) {
		fileLimit = min(fileLimit, imageLimit)
		if in.Size > fileLimit || int64(n) > fileLimit {
			return result, &Error{"image_too_large", "image exceeds the configured encoded-byte limit"}
		}
		files, listErr := s.repo.ListAttachmentFiles(ctx, conversationID)
		if listErr != nil {
			return result, listErr
		}
		count := 0
		for _, a := range files {
			if IsImage(a.Mime) {
				count++
			}
		}
		if count >= MaxImagesPerTurn {
			return result, &Error{"image_limit_exceeded", "remove an image before attaching more than eight images"}
		}
	}
	budget, quotaError, budgetErr := s.uploadBudget(ctx, conversationID, media)
	if budgetErr != nil {
		return result, budgetErr
	}
	if budget < 0 || int64(n) > budget || in.Size > budget {
		return result, quotaError
	}
	quotaLimited := budget < fileLimit
	fileLimit = min(fileLimit, budget)
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return result, err
	}
	result = Attachment{ID: hex.EncodeToString(random[:]), ConversationID: conversationID, Filename: safeFilename(in.Filename), Mime: media, Status: "pending", Extracted: []ContentPart{}, CreatedAt: time.Now().UTC()}
	result.RelativePath = "attachments/" + conversationID + "/" + result.ID + "_" + result.Filename
	file, err := s.fullPath(result)
	if err != nil {
		return result, err
	}
	dir := filepath.Dir(file)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return result, err
	}
	defer func() { _ = os.Remove(dir) }() // Removes empty failed-upload/deleted folders only.
	file, err = s.fullPath(result)
	if err != nil {
		return result, err
	}
	temp, err := os.CreateTemp(dir, ".upload-")
	if err != nil {
		return result, err
	}
	tempPath := temp.Name()
	defer func() { _ = temp.Close(); _ = os.Remove(tempPath) }()
	if _, err = temp.Write(prefix); err != nil {
		return result, err
	}
	copied, err := io.Copy(temp, io.LimitReader(reader, fileLimit-int64(n)))
	if err != nil {
		return result, err
	}
	result.SizeBytes = int64(n) + copied
	// Read the overflow sentinel into memory, never write it to disk. A file
	// one byte over the cap must not be written in full even temporarily.
	var sentinel [1]byte
	extra, readErr := io.ReadFull(reader, sentinel[:])
	if extra > 0 {
		if quotaLimited {
			return result, quotaError
		}
		if IsImage(media) {
			return result, &Error{"image_too_large", "image exceeds the configured encoded-byte limit"}
		}
		return result, &Error{"file_too_large", "file exceeds the configured byte limit"}
	}
	if readErr != io.EOF {
		return result, readErr
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if err = temp.Sync(); err != nil {
		return result, err
	}
	if err = temp.Close(); err != nil {
		return result, err
	}
	if err = os.Rename(tempPath, file); err != nil {
		return result, err
	}
	inserted := false
	defer func() {
		if err != nil {
			if inserted {
				cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				if cleanupErr := s.repo.RemoveAttachment(cleanup, result.ID); cleanupErr != nil {
					err = errors.Join(err, cleanupErr)
					return
				}
			}
			if cleanupErr := os.Remove(file); cleanupErr != nil && !os.IsNotExist(cleanupErr) {
				err = errors.Join(err, cleanupErr)
			}
		}
	}()
	if err = s.repo.InsertAttachment(ctx, result); err != nil {
		return result, err
	}
	inserted = true
	if err = s.repo.SetAttachmentStatus(ctx, result.ID, "processing", ""); err != nil {
		return result, err
	}
	// M1 stages validated files. Extraction workers arrive in M2/M3/M4; there
	// are no background goroutines or raw-byte fallbacks into inference here.
	result.Status = "processing"
	s.notify()
	return result, nil
}

func (s *Service) Get(ctx context.Context, id string) (Attachment, error) {
	return s.repo.GetAttachment(ctx, id)
}
func (s *Service) List(ctx context.Context, id string) ([]Attachment, error) {
	exists, err := s.repo.ConversationExists(ctx, id)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, &Error{"conversation_not_found", "conversation not found"}
	}
	return s.repo.ListAttachments(ctx, id)
}

func (s *Service) Remove(ctx context.Context, id string) error {
	release, err := s.beginRemoval(ctx, "", id, false)
	if err != nil {
		return err
	}
	defer release()
	a, err := s.repo.GetAttachment(ctx, id)
	if err != nil {
		return err
	}
	return s.removeFiles(ctx, []Attachment{a}, func() error { return s.repo.RemoveAttachment(ctx, id) })
}

func (s *Service) DeleteConversation(ctx context.Context, id string) error {
	release, err := s.beginRemoval(ctx, id, "", false)
	if err != nil {
		return err
	}
	defer release()
	files, err := s.repo.ListAttachmentFiles(ctx, id)
	if err != nil {
		return err
	}
	return s.removeFiles(ctx, files, func() error { return s.repo.DeleteConversation(ctx, id) })
}

func (s *Service) ClearConversations(ctx context.Context) error {
	release, err := s.beginRemoval(ctx, "", "", true)
	if err != nil {
		return err
	}
	defer release()
	files, err := s.repo.ListAttachmentFiles(ctx, "")
	if err != nil {
		return err
	}
	return s.removeFiles(ctx, files, func() error { return s.repo.ClearConversations(ctx) })
}

// Stage renames before the metadata transaction; restore on failure. On crash,
// recover uses committed metadata to decide whether to restore or purge files.
func (s *Service) removeFiles(ctx context.Context, files []Attachment, commit func() error) (err error) {
	staged := []string{}
	defer func() {
		if err != nil {
			for _, file := range staged {
				if restoreErr := os.Rename(file+".deleting", file); restoreErr != nil {
					err = errors.Join(err, restoreErr)
				}
			}
		}
	}()
	for _, a := range files {
		if err = ctx.Err(); err != nil {
			return err
		}
		file, pathErr := s.fullPath(a)
		if pathErr != nil {
			return pathErr
		}
		if renameErr := os.Rename(file, file+".deleting"); renameErr != nil {
			if os.IsNotExist(renameErr) {
				continue
			}
			return renameErr
		}
		staged = append(staged, file)
	}
	if err = commit(); err != nil {
		return err
	}
	// Metadata committed: cleanup failures are explicit and startup retries them.
	cleanup := staged
	staged = nil
	for _, file := range cleanup {
		if removeErr := os.Remove(file + ".deleting"); removeErr != nil {
			err = errors.Join(err, removeErr)
		}
		_ = os.Remove(filepath.Dir(file))
	}
	return err
}

func (s *Service) recover(ctx context.Context) error {
	return filepath.WalkDir(s.root, func(file string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink in attachment storage")
		}
		if entry.IsDir() {
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".upload-") {
			return os.Remove(file)
		}
		id, _, ok := strings.Cut(entry.Name(), "_")
		if !ok || !validID(id) {
			return fmt.Errorf("unexpected file in attachment storage")
		}
		a, err := s.repo.GetAttachment(ctx, id)
		if errors.Is(err, ErrNotFound) {
			return os.Remove(file)
		}
		if err != nil {
			return err
		}
		canonical, err := s.fullPath(a)
		if err != nil {
			return err
		}
		if strings.HasSuffix(file, ".deleting") && strings.TrimSuffix(file, ".deleting") == canonical {
			return os.Rename(file, canonical)
		}
		if file != canonical {
			return fmt.Errorf("attachment file does not match metadata")
		}
		if a.Status == "pending" {
			return s.repo.SetAttachmentStatus(ctx, id, "processing", "")
		}
		return nil
	})
}
