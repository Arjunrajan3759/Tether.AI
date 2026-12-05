package server

import (
	"context"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/tether-ai/tether/internal/attachment/vision"
	"github.com/tether-ai/tether/internal/conversation"
	"github.com/tether-ai/tether/internal/discovery"
	"github.com/tether-ai/tether/internal/runtime"
	"github.com/tether-ai/tether/internal/skills"
	"net/http"
	"sync"
	"time"
)

type Discoverer interface {
	Discover(context.Context, time.Duration) ([]discovery.Model, []discovery.ProviderStatus)
}
type ModelResolver interface {
	Resolve(context.Context, string, time.Duration) (discovery.Model, error)
}
type Options struct {
	Dev                      bool
	Timeout                  time.Duration
	Discovery                Discoverer
	Skills                   skills.Registry
	Static                   http.Handler
	Store                    conversation.Store
	Resolver                 ModelResolver
	Runtime                  runtime.Client
	ToolSupport              map[string]bool
	VisionSupport            map[string]bool
	Attachments              AttachmentService
	MaxAttachmentBytes       int64
	MaxAttachmentPromptBytes int
}
type Server struct {
	options    Options
	activeMu   sync.Mutex
	active     map[string]*chatActivity
	deleting   map[string]bool
	clearing   bool
	generation uint64
	vision     *vision.Registry
}

type chatActivity struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func New(options Options) http.Handler {
	if options.ToolSupport != nil {
		copy := make(map[string]bool, len(options.ToolSupport))
		for key, value := range options.ToolSupport {
			copy[key] = value
		}
		options.ToolSupport = copy
	}
	s := &Server{options: options, active: map[string]*chatActivity{}, deleting: map[string]bool{}, vision: vision.New(options.VisionSupport)}
	r := chi.NewRouter()
	r.Get("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"status": "ok", "name": "Tether.AI", "dev": options.Dev})
	})
	r.Get("/api/models", s.models)
	r.Get("/api/conversations", s.conversations)
	r.Post("/api/conversations", s.conversations)
	r.Get("/api/conversations/{id}", s.conversations)
	r.Delete("/api/conversations/{id}", s.deleteConversations)
	r.Delete("/api/conversations", s.deleteConversations)
	r.Post("/api/chat/stream", s.chat)
	r.Post("/api/conversations/{id}/attachments", s.attachments)
	r.Get("/api/conversations/{id}/attachments", s.attachments)
	r.Get("/api/attachments/{attachmentID}", s.attachments)
	r.Delete("/api/attachments/{attachmentID}", s.attachments)
	r.Get("/api/skills", s.skills)
	if options.Dev {
		r.Get("/api/debug/status", s.debug)
	}
	r.NotFound(func(w http.ResponseWriter, r *http.Request) { writeError(w, 404, "not_found", "route not found") })
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, 405, "method_not_allowed", "method not allowed")
	})
	if options.Static != nil {
		r.Get("/*", func(w http.ResponseWriter, r *http.Request) {
			if len(r.URL.Path) >= 5 && r.URL.Path[:5] == "/api/" {
				writeError(w, 404, "not_found", "route not found")
				return
			}
			options.Static.ServeHTTP(w, r)
		})
	}
	return r
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}
