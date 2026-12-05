package server

import (
	"github.com/tether-ai/tether/internal/skills"
	"net/http"
)

func (s *Server) skills(w http.ResponseWriter, r *http.Request) {
	result := []skills.Skill{}
	if s.options.Skills != nil {
		result = s.options.Skills.Snapshot()
	}
	writeJSON(w, 200, map[string]any{"skills": result})
}
