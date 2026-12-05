package attachment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"
	"unicode/utf8"
)

type extractionJob struct {
	conversationID string
	cancel         context.CancelFunc
	done           chan struct{}
}

// EnableExtraction is a startup-only registry freeze. Exactly two workers read
// queued metadata from SQLite; no goroutine or unbounded queue per upload.
func (s *Service) EnableExtraction(ctx context.Context, opts ExtractOptions, extractors ...Extractor) error {
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()
	if s.stop != nil {
		return fmt.Errorf("extraction already configured")
	}
	if opts.MaxPages <= 0 || opts.MaxPages > 1000 || opts.MaxTextBytes < 256 || opts.MaxTextBytes > 1<<20 {
		return fmt.Errorf("invalid extraction limits")
	}
	opts.MaxFileBytes = s.maxBytes
	if opts.MaxImageBytes == 0 {
		opts.MaxImageBytes = DefaultMaxImageBytes
	}
	if opts.MaxImagePixels == 0 {
		opts.MaxImagePixels = DefaultMaxImagePixels
	}
	if opts.MaxImageBytes < 1 || opts.MaxImageBytes > DefaultMaxImageBytes || opts.MaxImagePixels < 1 || opts.MaxImagePixels > DefaultMaxImagePixels {
		return fmt.Errorf("invalid image limits")
	}
	s.extractOptions = opts
	s.extractors = append([]Extractor(nil), extractors...)
	for _, e := range s.extractors {
		if e == nil {
			return fmt.Errorf("nil extractor")
		}
	}
	supported := map[string]bool{}
	for extension, mime := range mediaTypes {
		for _, e := range s.extractors {
			if e.CanHandle(mime, "file"+extension) {
				supported[mime] = true
			}
		}
	}
	for mime := range supported {
		s.extractMimes = append(s.extractMimes, mime)
	}
	sort.Strings(s.extractMimes)
	workerCtx, cancel := context.WithCancel(ctx)
	s.stop = cancel
	for i := 0; i < 2; i++ {
		s.workers.Add(1)
		go s.worker(workerCtx)
	}
	return nil
}

// Close cancels extraction and joins workers before main closes SQLite.
func (s *Service) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	if s.stop != nil {
		s.stop()
	}
	s.release()
	s.workers.Wait()
	return nil
}

func (s *Service) worker(ctx context.Context) {
	defer s.workers.Done()
	for {
		if ctx.Err() != nil {
			return
		}
		worked, err := s.extractNext(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Warn("attachment extraction unavailable", "error", err)
		}
		if worked {
			continue
		}
		if err != nil {
			timer := time.NewTimer(500 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		}
	}
}

func (s *Service) notify() {
	for i := 0; i < 2; i++ {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

func (s *Service) extractNext(ctx context.Context) (bool, error) {
	if err := s.acquire(ctx); err != nil {
		return false, err
	}
	s.stateMu.Lock()
	clearing := s.clearingFiles
	s.stateMu.Unlock()
	if clearing {
		s.release()
		return false, nil
	}
	queued, err := s.repo.QueuedAttachments(ctx, s.extractMimes, 3)
	if err != nil {
		s.release()
		return false, err
	}
	var selected Attachment
	var extractor Extractor
	s.stateMu.Lock()
	for _, a := range queued {
		if s.jobs[a.ID] != nil || s.removing[a.ID] || s.removing[a.ConversationID] {
			continue
		}
		for _, e := range s.extractors {
			if e.CanHandle(a.Mime, a.Filename) {
				selected = a
				extractor = e
				break
			}
		}
		if extractor != nil {
			break
		}
	}
	if extractor == nil {
		s.stateMu.Unlock()
		s.release()
		return false, nil
	}
	if selected.Status == "pending" {
		if err = s.repo.SetAttachmentStatus(ctx, selected.ID, "processing", ""); err != nil {
			s.stateMu.Unlock()
			s.release()
			return false, err
		}
	}
	jobCtx, cancel := context.WithTimeout(ctx, s.limits.ExtractionTimeout)
	job := &extractionJob{conversationID: selected.ConversationID, cancel: cancel, done: make(chan struct{})}
	s.jobs[selected.ID] = job
	s.stateMu.Unlock()
	file, pathErr := s.fullPath(selected)
	s.release()
	defer func() { s.stateMu.Lock(); delete(s.jobs, selected.ID); close(job.done); s.stateMu.Unlock(); s.notify() }()
	parts := []ContentPart{}
	if pathErr != nil {
		err = pathErr
	} else {
		parts, err = safeExtract(jobCtx, extractor, file, s.extractOptions)
		if err == nil {
			text, image := s.allowances()
			allowance := text
			if IsImage(selected.Mime) {
				allowance = image
			}
			encoded, encodeErr := json.Marshal(parts)
			if encodeErr != nil || int64(len(encoded)) > allowance {
				parts = nil
				err = fmt.Errorf("prepared content exceeds reserved storage allowance")
			}
		}
	}
	cancel()
	// Completion and cancellation get a bounded persistence context independent
	// of the canceled work; deletion waits for this done notification.
	saveCtx, stopSave := context.WithTimeout(context.Background(), 3*time.Second)
	defer stopSave()
	message := ""
	if err != nil {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			message = "Extraction timed out; remove the file and retry with a smaller document."
		case errors.Is(err, context.Canceled):
			message = "Extraction canceled; remove the file and attach it again to retry."
		default:
			message = "Extraction failed: " + err.Error()
		}
		if len(message) > 1024 {
			message = message[:1024]
			for !utf8.ValidString(message) {
				message = message[:len(message)-1]
			}
		}
	}
	if saveErr := s.repo.CompleteAttachment(saveCtx, selected.ID, parts, message); saveErr != nil {
		return false, saveErr
	}
	return true, nil
}

func safeExtract(ctx context.Context, e Extractor, file string, opts ExtractOptions) (parts []ContentPart, err error) {
	defer func() {
		if recover() != nil {
			parts = nil
			err = fmt.Errorf("malformed document")
		}
	}()
	parts, err = e.Extract(ctx, file, opts)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	remaining := opts.MaxTextBytes
	if len(parts) > opts.MaxPages+2 {
		return nil, fmt.Errorf("extractor exceeded content part limit")
	}
	imageCount := 0
	for _, part := range parts {
		if len(part.Meta) > 8 {
			return nil, fmt.Errorf("extractor exceeded metadata limits")
		}
		for key, value := range part.Meta {
			if len(key) > 64 || !utf8.ValidString(value) || (key != "thumbnail" && len(value) > 1024) || (key == "thumbnail" && (part.Type != "image_url" || !validJPEGDataURL(value, MaxThumbnailBytes))) {
				return nil, fmt.Errorf("extractor exceeded metadata limits")
			}
		}
		if part.Type == "image_url" {
			imageCount++
			if imageCount > 1 || part.Text != "" || !validJPEGDataURL(part.ImageURL, MaxNormalizedImageBytes) || !validJPEGDataURL(part.Meta["thumbnail"], MaxThumbnailBytes) {
				return nil, fmt.Errorf("extractor exceeded normalized image limits")
			}
			continue
		}
		if part.Type != "text" || part.ImageURL != "" || !utf8.ValidString(part.Text) || len(part.Text) > remaining {
			return nil, fmt.Errorf("extractor exceeded text-only output limits")
		}
		remaining -= len(part.Text)
	}
	return parts, nil
}

// beginRemoval holds the gate until matching jobs have been canceled, marks
// resources unavailable to new work, then waits without holding the gate.
func (s *Service) beginRemoval(ctx context.Context, conversationID, id string, all bool) (func(), error) {
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	key := id
	if key == "" {
		key = conversationID
	}
	s.stateMu.Lock()
	if s.clearingFiles || s.removing[key] || all && len(s.removing) > 0 {
		s.stateMu.Unlock()
		s.release()
		return nil, &Error{"attachment_busy", "attachment deletion is running"}
	}
	if all {
		s.clearingFiles = true
	} else {
		s.removing[key] = true
	}
	waits := []chan struct{}{}
	for jobID, job := range s.jobs {
		if all || jobID == id || job.conversationID == conversationID {
			job.cancel()
			waits = append(waits, job.done)
		}
	}
	s.stateMu.Unlock()
	s.release()
	clear := func() {
		s.stateMu.Lock()
		if all {
			s.clearingFiles = false
		} else {
			delete(s.removing, key)
		}
		s.stateMu.Unlock()
		s.notify()
	}
	for _, done := range waits {
		select {
		case <-done:
		case <-ctx.Done():
			clear()
			return nil, ctx.Err()
		}
	}
	if err := s.acquire(ctx); err != nil {
		clear()
		return nil, err
	}
	return func() { clear(); s.release() }, nil
}
