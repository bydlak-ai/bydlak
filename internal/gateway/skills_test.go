package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSkillsEndpoint(t *testing.T) {
	s := &Server{}
	h := s.Handler()
	get := func(site string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/skills", nil)
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	if w := get(""); w.Code != http.StatusOK || w.Body.String() != "{\"skills\":[]}\n" {
		t.Fatalf("empty response: %d %s", w.Code, w.Body)
	}
	s.Skills = []SkillInfo{
		{Name: "shared", Description: "From user config", Scope: "global"},
		{Name: "review", Description: "From project", Scope: "local", ManualOnly: true},
	}
	const want = "{\"skills\":[{\"name\":\"shared\",\"description\":\"From user config\",\"scope\":\"global\"},{\"name\":\"review\",\"description\":\"From project\",\"scope\":\"local\",\"manualOnly\":true}]}\n"
	if w := get("same-origin"); w.Code != http.StatusOK || w.Body.String() != want {
		t.Fatalf("skills response: %d %s", w.Code, w.Body)
	}
	if w := get("cross-site"); w.Code != http.StatusForbidden {
		t.Fatalf("cross-site status = %d, want forbidden", w.Code)
	}
}
