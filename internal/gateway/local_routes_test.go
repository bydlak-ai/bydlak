package gateway

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/sqlite"
)

func TestLocalRoutes(t *testing.T) {
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	sess, events := sampleTrajectory()
	if err := st.CreateSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	for i := range events {
		if err := st.AppendEvent(t.Context(), &events[i]); err != nil {
			t.Fatal(err)
		}
	}
	h := (&Server{Store: st, Root: t.TempDir()}).Handler()
	for _, tc := range []struct {
		path, site string
		status     int
		content    string
	}{
		{"/api/sessions/sess-traj/trajectory", "same-origin", 200, "application/x-ndjson"},
		{"/api/sessions/sess-traj/trajectory?format=html", "same-origin", 200, "text/html"},
		{"/api/sessions/missing/trajectory", "same-origin", 404, ""},
		{"/api/sessions/sess-traj/trajectory", "cross-site", 403, ""},
		{"/api/ws", "cross-site", 403, ""},
		{"/api/terminals/term/ws", "same-site", 403, ""},
		{"/api/me", "", 404, ""}, {"/api/messenger/state", "", 404, ""}, {"/s/token", "", 404, ""},
	} {
		t.Run(tc.path+"/"+tc.site, func(t *testing.T) {
			r := httptest.NewRequest("GET", tc.path, nil)
			r.Header.Set("Sec-Fetch-Site", tc.site)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status || !strings.HasPrefix(w.Header().Get("Content-Type"), tc.content) {
				t.Fatalf("got %d %q, want %d %q", w.Code, w.Header().Get("Content-Type"), tc.status, tc.content)
			}
			if tc.status == 200 && !strings.Contains(w.Body.String(), "hi there") {
				t.Fatal("trajectory omitted assistant message")
			}
		})
	}
}
