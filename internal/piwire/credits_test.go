package piwire

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/gatewayoauth"
	"github.com/bydlak-ai/bydlak/internal/secret"
	"github.com/bydlak-ai/bydlak/internal/settings"
)

func TestCreditsFetcherOAuthGateway(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer live-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/me":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"email":                  "u@bydlak.dev",
				"credit_balance_cents":   500,
				"total_quota_usd_micros": 10_000_000,
				"plan":                   map[string]any{"name": "Pilot"},
			})
		case "/api/v1/usage":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"monthly_budget": map[string]any{"max_limit": 10.0, "current_usage": 2.5},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	vault, err := secret.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open vault: %v", err)
	}
	encoded, err := gatewayoauth.EncodeTokenSet(gatewayoauth.TokenSet{
		AccessToken: "live-token",
		ExpiresAt:   time.Now().UTC().Add(time.Hour),
		TokenURL:    srv.URL + "/token",
		ClientID:    gatewayoauth.DefaultClientID,
	})
	if err != nil {
		t.Fatalf("encode token set: %v", err)
	}
	if err := vault.Set(secret.Entry{Name: "LLM_KEY_cloud", Hosts: []string{u.Hostname()}}, encoded); err != nil {
		t.Fatalf("vault set: %v", err)
	}

	cfg := resolveConfig(settings.Settings{
		ActiveProviderID: "cloud",
		Providers: []settings.ProviderEntry{{
			ID:           "cloud",
			Label:        "Bydlak Cloud",
			ProviderName: "openai",
			Endpoint:     srv.URL + "/v1",
			KeyVaultName: "LLM_KEY_cloud",
			AuthMode:     gatewayoauth.AuthModeOAuth,
		}},
	}, vault)

	fetcher := cfg.CreditsFetcher()
	if fetcher == nil {
		t.Fatal("CreditsFetcher returned nil for OAuth gateway provider")
	}
	ci, err := fetcher(context.Background())
	if err != nil {
		t.Fatalf("CreditsFetcher: %v", err)
	}
	if ci.TotalCredits != 10 || ci.TotalUsage != 2.5 || ci.WalletUSD != 5 || ci.Period != "monthly" || ci.Label != "Pilot · monthly budget" {
		t.Fatalf("unexpected CreditsInfo: %+v", ci)
	}

	plain := Config{ProviderName: "openai", BaseURL: srv.URL + "/v1", HasLLM: true}
	if plain.CreditsFetcher() != nil {
		t.Fatal("expected nil CreditsFetcher for non-OpenRouter non-OAuth provider")
	}
}
