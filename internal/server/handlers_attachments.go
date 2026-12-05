package server

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tether-ai/tether/internal/attachment"
)

type AttachmentService interface {
	Upload(context.Context, string, attachment.Upload) (attachment.Attachment, error)
	List(context.Context, string) ([]attachment.Attachment, error)
	Get(context.Context, string) (attachment.Attachment, error)
	Remove(context.Context, string) error
	DeleteConversation(context.Context, string) error
	ClearConversations(context.Context) error
}

// V1 resources remain IPv4-loopback-only even on an explicitly exposed server.
func attachmentLoopback(r *http.Request) bool {
	remote, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || remote != "127.0.0.1" {
		return false
	}
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return false
	}
	host, _, err := net.SplitHostPort(local.String())
	return err == nil && host == "127.0.0.1"
}

func (s *Server) attachments(w http.ResponseWriter, r *http.Request) {
	if !attachmentLoopback(r) {
		writeError(w, 403, "attachments_loopback_only", "attachments require 127.0.0.1")
		return
	}
	service := s.options.Attachments
	if service == nil {
		writeError(w, 503, "attachments_unavailable", "attachment storage is unavailable")
		return
	}
	conversationID, id := chi.URLParam(r, "id"), chi.URLParam(r, "attachmentID")
	if r.Method == http.MethodPost {
		limit := s.options.MaxAttachmentBytes
		if limit == 0 {
			limit = attachment.DefaultMaxFileBytes
		}
		if r.ContentLength > limit+(64<<10) {
			writeError(w, 413, "file_too_large", "upload exceeds the configured byte limit")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit+(64<<10))
		// Stream multipart directly; never let net/http create temporary files
		// outside the resolved data home. Bound slow uploads as well as size.
		controller := http.NewResponseController(w)
		_ = controller.SetReadDeadline(time.Now().Add(30 * time.Second))
		defer controller.SetReadDeadline(time.Time{})
		reader, err := r.MultipartReader()
		if err != nil {
			writeError(w, 400, "invalid_request", "expected multipart/form-data with one file field")
			return
		}
		part, err := reader.NextPart()
		if err != nil {
			var large *http.MaxBytesError
			if errors.As(err, &large) {
				s.attachmentError(w, err)
			} else {
				writeError(w, 400, "invalid_request", "expected one file field named file")
			}
			return
		}
		if part.FormName() != "file" || part.FileName() == "" {
			writeError(w, 400, "invalid_request", "expected one file field named file")
			return
		}
		result, err := service.Upload(r.Context(), conversationID, attachment.Upload{Filename: part.FileName(), Mime: part.Header.Get("Content-Type"), Size: -1, Reader: part})
		if err != nil {
			s.attachmentError(w, err)
			return
		}
		if _, err = reader.NextPart(); err != io.EOF {
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if cleanupErr := service.Remove(cleanup, result.ID); cleanupErr != nil {
				s.attachmentError(w, cleanupErr)
				return
			}
			var large *http.MaxBytesError
			if errors.As(err, &large) {
				s.attachmentError(w, err)
			} else {
				writeError(w, 400, "invalid_request", "upload must contain exactly one file")
			}
			return
		}
		writeJSON(w, 201, result)
		return
	}
	if r.Method == http.MethodDelete {
		if err := service.Remove(r.Context(), id); err != nil {
			s.attachmentError(w, err)
			return
		}
		writeJSON(w, 200, map[string]bool{"deleted": true})
		return
	}
	if id != "" {
		result, err := service.Get(r.Context(), id)
		if err != nil {
			s.attachmentError(w, err)
			return
		}
		writeJSON(w, 200, result)
		return
	}
	result, err := service.List(r.Context(), conversationID)
	if err != nil {
		s.attachmentError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"attachments": result})
}

func (*Server) attachmentError(w http.ResponseWriter, err error) {
	var typed *attachment.Error
	var large *http.MaxBytesError
	if errors.Is(err, attachment.ErrNotFound) {
		writeError(w, 404, "attachment_not_found", "attachment not found")
		return
	}
	if errors.As(err, &large) {
		writeError(w, 413, "file_too_large", "upload exceeds the configured byte limit")
		return
	}
	if errors.As(err, &typed) {
		status := 400
		switch typed.Code {
		case "unsupported_media_type":
			status = 415
		case "file_too_large":
			status = 413
		case "image_too_large":
			status = 413
		case "image_limit_exceeded":
			status = 422
		case "attachment_busy":
			status = 409
		case "attachment_conversation_quota_exceeded", "attachment_total_quota_exceeded":
			status = http.StatusInsufficientStorage
		case "conversation_not_found":
			status = 404
		}
		writeError(w, status, typed.Code, typed.Message)
		return
	}
	writeError(w, 500, "attachment_storage_error", "attachment operation could not be completed")
}
