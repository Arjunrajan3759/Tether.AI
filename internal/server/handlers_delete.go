package server

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tether-ai/tether/internal/conversation"
)

func (s *Server) deleteConversations(w http.ResponseWriter, r *http.Request) {
	store, ok := s.options.Store.(conversation.Deleter)
	if !ok {
		writeError(w, 503, "store_unavailable", "conversation deletion is unavailable")
		return
	}
	id := chi.URLParam(r, "id")
	s.activeMu.Lock()
	if s.clearing || s.deleting[id] || id == "" && len(s.deleting) > 0 {
		s.activeMu.Unlock()
		writeError(w, 409, "conversation_busy", "another deletion is running")
		return
	}
	if id == "" {
		s.clearing = true
		s.generation++
	} else {
		s.deleting[id] = true
	}
	activities := []*chatActivity{}
	for key, activity := range s.active {
		if id == "" || key == id {
			activities = append(activities, activity)
		}
	}
	s.activeMu.Unlock()
	defer func() {
		s.activeMu.Lock()
		if id == "" {
			s.clearing = false
		} else {
			delete(s.deleting, id)
		}
		s.activeMu.Unlock()
	}()
	for _, activity := range activities {
		activity.cancel()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	for _, activity := range activities {
		select {
		case <-activity.done:
		case <-ctx.Done():
			writeError(w, 503, "delete_busy", "could not finish cancelling the response; retry deletion")
			return
		}
	}
	// No new matching stream may enter until deletion commits. Completed partial
	// saves therefore cannot recreate history after this response.
	var err error
	if s.options.Attachments != nil {
		if id == "" {
			err = s.options.Attachments.ClearConversations(ctx)
		} else {
			err = s.options.Attachments.DeleteConversation(ctx, id)
		}
	} else if id == "" {
		err = store.Clear(ctx)
	} else {
		err = store.Delete(ctx, id)
	}
	if err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"deleted": true})
}
