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
	views := make([]discovery.Model, len(models))
	copy(views, models)
	for i, model := range models {
		metadata := make(map[string]string, len(model.Metadata)+1)
		for key, value := range model.Metadata {
			metadata[key] = value
		}
		metadata["supports_vision"] = "false"
		if s.vision.Capable(model.ID, model) {
			metadata["supports_vision"] = "true"
		}
		views[i].Metadata = metadata
	}
	writeJSON(w, 200, map[string]any{"models": views, "provider_status": statuses})
}
