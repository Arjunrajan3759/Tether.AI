package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/tether-ai/tether/internal/conversation"
)

func decodeRequest(w http.ResponseWriter, r *http.Request, value any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("expected one JSON object")
	}
	return nil
}

func (s *Server) conversations(w http.ResponseWriter, r *http.Request) {
	if s.options.Store == nil {
		writeError(w, 503, "store_unavailable", "conversation store is unavailable")
		return
	}
	if r.Method == http.MethodPost {
		s.activeMu.Lock()
		generation, clearing := s.generation, s.clearing
		s.activeMu.Unlock()
		if clearing {
			writeError(w, 409, "conversation_busy", "chat history is being cleared")
			return
		}
		var request struct {
			ModelID string `json:"model_id"`
			Title   string `json:"title"`
		}
		if err := decodeRequest(w, r, &request); err != nil || strings.TrimSpace(request.ModelID) == "" {
			writeError(w, 400, "invalid_request", "a model_id and a valid JSON object are required")
			return
		}
		if s.options.Resolver == nil {
			writeError(w, 503, "provider_unavailable", "model resolver is unavailable")
			return
		}
		if _, err := s.options.Resolver.Resolve(r.Context(), request.ModelID, s.options.Timeout); err != nil {
			writeError(w, 422, "model_unavailable", "the selected model is not available")
			return
		}
		s.activeMu.Lock()
		if s.clearing || generation != s.generation {
			s.activeMu.Unlock()
			writeError(w, 409, "conversation_busy", "chat history is being cleared")
			return
		}
		result, err := s.options.Store.Create(r.Context(), request.ModelID, strings.TrimSpace(request.Title))
		s.activeMu.Unlock()
		if err != nil {
			s.storeError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, result)
		return
	}
	if id := chi.URLParam(r, "id"); id != "" {
		metadata, messages, err := s.options.Store.Get(r.Context(), id)
		if err != nil {
			s.storeError(w, err)
			return
		}
		if messages == nil {
			messages = []conversation.Message{}
		}
		writeJSON(w, 200, map[string]any{"conversation": metadata, "messages": messages})
		return
	}
	list, err := s.options.Store.List(r.Context())
	if err != nil {
		s.storeError(w, err)
		return
	}
	if list == nil {
		list = []conversation.Conversation{}
	}
	writeJSON(w, 200, map[string]any{"conversations": list})
}

func (*Server) storeError(w http.ResponseWriter, err error) {
	if errors.Is(err, conversation.ErrNotFound) {
		writeError(w, 404, "conversation_not_found", "conversation was not found")
		return
	}
	if errors.Is(err, conversation.ErrInvalidModelID) || errors.Is(err, conversation.ErrInvalidMessage) {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	writeError(w, 500, "storage_error", "conversation storage failed")
}
