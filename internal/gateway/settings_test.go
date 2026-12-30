package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/settings"
)

func TestHostMotionSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	open := func() http.Handler {
		t.Helper()
		store, err := settings.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return (&Server{HostSettings: store}).Handler()
	}
	h := open()
	request := func(method, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, "/api/settings", strings.NewReader(body)))
		if w.Code != status {
			t.Fatalf("%s: status = %d, want %d: %s", method, w.Code, status, w.Body)
		}
		return w
	}
	check := func(focus bool, juice, model string) {
		t.Helper()
		var got struct {
			Focus bool   `json:"focus"`
			Juice string `json:"juice"`
			Model string `json:"subagent_model"`
		}
		if err := json.Unmarshal(request(http.MethodGet, "", http.StatusOK).Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Focus != focus || got.Juice != juice || got.Model != model {
			t.Fatalf("settings = %+v, want focus=%t juice=%q model=%q", got, focus, juice, model)
		}
	}
	check(false, "wild", "")
	request(http.MethodPut, `{"focus":true,"juice":"calm","subagent_model":"helper"}`, http.StatusNoContent)
	h = open()
	check(true, "calm", "helper")
	request(http.MethodPut, `{"focus":false,"juice":"off","subagent_model":"helper"}`, http.StatusNoContent)
	h = open()
	check(false, "off", "helper")
	request(http.MethodPut, `{"juice":"maximum"}`, http.StatusBadRequest)
	check(false, "off", "helper")
}
