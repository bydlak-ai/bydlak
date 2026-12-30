package piwire

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/modelcatalog"
	"github.com/bydlak-ai/bydlak/internal/settings"
)

func TestProviderModelCatalogQuery(t *testing.T) {
	for _, envPinned := range []bool{false, true} {
		t.Run(fmt.Sprintf("envPinned=%v", envPinned), func(t *testing.T) {
			dir := isolate(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/models" || r.URL.RawQuery != "client_version=cpa&tag=a%2Bb" || r.Header.Get("Authorization") != "Bearer fixture" {
					t.Errorf("unexpected catalog request: %s", r.URL.RequestURI())
					http.Error(w, "unexpected catalog request", http.StatusBadRequest)
					return
				}
				_, _ = fmt.Fprint(w, `{"models":[{"slug":"astra","display_name":"Astra","context_window":272000,"max_context_window":872000}]}`)
			}))
			defer server.Close()
			base := server.URL + "/v1/"
			t.Setenv("BYDLAK_OPENAI_API_KEY", "fixture")
			t.Setenv("BYDLAK_MODEL", "astra")
			active := "fixture"
			if envPinned {
				t.Setenv("BYDLAK_PROVIDER", "openai")
				t.Setenv("BYDLAK_OPENAI_BASE_URL", base)
				active = "other"
			}
			seedSettings(t, dir, settings.Settings{ActiveProviderID: active, Providers: []settings.ProviderEntry{
				{ID: "fixture", ProviderName: "openai", Endpoint: base, ModelCatalogQuery: "client_version=cpa&tag=a%2Bb"},
				{ID: "other", ProviderName: "openai", Endpoint: "https://other.invalid/v1", ModelCatalogQuery: "other=1"},
			}})
			cfg := LoadConfig()
			if cfg.BaseURL != base {
				t.Fatalf("unexpected API base: %s", cfg.BaseURL)
			}
			catalog := cachedCatalog(cfg.ModelCatalog)
			list, err := catalog(t.Context())
			if err != nil || len(list) != 1 {
				t.Fatalf("catalog=%+v err=%v", list, err)
			}
			if m := list[0]; m.ID != "astra" || m.Name != "Astra" || m.ContextLength != 272000 || m.ContextSource != "reported" || m.Endpoint != modelcatalog.EndpointID(base) {
				t.Fatal(m)
			}
			window := cfg.contextWindow(catalog)
			if got := window(t.Context(), "astra"); got != list[0].ContextLength {
				t.Fatalf("engine window=%d, catalog window=%d", got, list[0].ContextLength)
			}
			if got := window(t.Context(), "unlisted"); got != 0 {
				t.Fatalf("unknown catalog window = %d", got)
			}
			cfg.ContextLimits = map[string]map[string]int{modelcatalog.EndpointID(base): {"unlisted": 80000}}
			if got := cfg.contextWindow(nil)(t.Context(), "unlisted"); got != 80000 {
				t.Fatalf("offline configured window = %d", got)
			}
			if envPinned {
				t.Setenv("BYDLAK_OPENAI_BASE_URL", "https://unconfigured.invalid/v1")
				if got := LoadConfig().ModelCatalogQuery; got != "" {
					t.Fatalf("query leaked to another endpoint: %q", got)
				}
			}
		})
	}
}
