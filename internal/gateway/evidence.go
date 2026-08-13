package gateway

import "net/http"

type CheckEvidence struct {
	Status  string   `json:"status"`
	Tree    string   `json:"tree,omitempty"`
	Command []string `json:"command,omitempty"`
	Reason  string   `json:"reason,omitempty"`
}

func (s *Server) handleCheckEvidence(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, s.CheckEvidence(r.Context()))
}
