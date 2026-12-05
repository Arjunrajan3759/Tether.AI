package server

import (
	"net/http"

	"github.com/tether-ai/tether/internal/discovery"
)

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	models := []discovery.Model{}
	statuses := []discovery.ProviderStatus{}
	if s.options.Discovery != nil {
		models, statuses = s.options.Discovery.Discover(r.Context(), s.options.Timeout)
	}
	if models == nil {
		models = []discovery.Model{}
	}
	if statuses == nil {
		statuses = []discovery.ProviderStatus{}
	}
	writeJSON(w, 200, map[string]any{"models": models, "provider_status": statuses})
}
