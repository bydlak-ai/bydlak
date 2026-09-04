package gateway

import "net/http"

type SkillInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Scope       string `json:"scope"`
	ManualOnly  bool   `json:"manualOnly,omitempty"`
}

func (s *Server) handleSkills(w http.ResponseWriter, _ *http.Request) {
	skills := s.Skills
	if skills == nil {
		skills = []SkillInfo{}
	}
	writeJSON(w, map[string][]SkillInfo{"skills": skills})
}
