package piwire

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/modelcatalog"
	"github.com/bydlak-ai/bydlak/internal/settings"
)

func TestConfiguredCatalogContext(t *testing.T) {
	dir := isolate(t)
	t.Setenv("BYDLAK_OPENAI_API_KEY", "fixture")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `{"data":[{"id":"listed","context_length":8192,"context_source":"configured","endpoint":"spoof"}]}`)
	}))
	defer server.Close()
	base := server.URL + "/v1"
	id := modelcatalog.EndpointID(base)
	seedSettings(t, dir, settings.Settings{LLMBaseURL: base, DefaultModel: "unlisted", ContextLimits: map[string]map[string]int{id: {"unlisted": 1024}}})
	list, err := LoadConfig().ModelCatalog(t.Context())
	if err != nil || len(list) != 2 {
		t.Fatalf("catalog=%+v err=%v", list, err)
	}
	if list[0].Endpoint != id || list[0].ContextSource != "reported" || list[0].ContextLength != 8192 || list[1].ID != "unlisted" || list[1].ContextSource != "configured" || list[1].ContextLength != 1024 {
		t.Fatal(list)
	}
}
