package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckEvidenceRoute(t *testing.T) {
	calls := 0
	s := &Server{CheckEvidence: func(context.Context) CheckEvidence {
		calls++
		return CheckEvidence{Status: "blocked", Reason: "not a Git worktree"}
	}}
	h := s.Handler()
	for _, tc := range []struct {
		method, site string
		want         int
	}{
		{http.MethodPost, "same-origin", http.StatusMethodNotAllowed},
		{http.MethodGet, "cross-site", http.StatusForbidden},
		{http.MethodGet, "same-origin", http.StatusOK},
	} {
		req := httptest.NewRequest(tc.method, "/api/evidence", nil)
		req.Header.Set("Sec-Fetch-Site", tc.site)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("%s %s: got %d, want %d", tc.method, tc.site, w.Code, tc.want)
		}
		if tc.want == http.StatusOK && (w.Header().Get("Cache-Control") != "no-store" || w.Body.String() != "{\"status\":\"blocked\",\"reason\":\"not a Git worktree\"}\n") {
			t.Fatalf("unexpected evidence response: %v %s", w.Header(), w.Body)
		}
	}
	if calls != 1 {
		t.Fatalf("read evidence %d times, want 1", calls)
	}
}
