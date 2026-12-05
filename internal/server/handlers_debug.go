package server

import "net/http"

func (s *Server) debug(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]bool{"dev": true})
}
