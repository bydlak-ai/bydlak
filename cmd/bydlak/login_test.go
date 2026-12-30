package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/gateway"
	"github.com/bydlak-ai/bydlak/internal/gatewayoauth"
	"github.com/bydlak-ai/bydlak/internal/secret"
	"github.com/bydlak-ai/bydlak/internal/settings"
)

func TestOAuthSessionStoreAndPersistence(t *testing.T) {
	var polls atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/realm/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(gatewayoauth.Discovery{
				DeviceAuthorizationEndpoint: srv.URL + "/device",
				TokenEndpoint:               srv.URL + "/token",
			})
		case "/device":
			_ = json.NewEncoder(w).Encode(gatewayoauth.DeviceAuth{
				DeviceCode:      "dev-secret",
				UserCode:        "ABCD-9999",
				VerificationURI: srv.URL + "/verify",
				ExpiresIn:       300,
				Interval:        5,
			})
		case "/token":
			if polls.Add(1) == 1 {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "slow_down"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "tok-1",
				"refresh_token": "ref-1",
				"expires_in":    600,
			})
		case "/v1/models":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"id": "claude-sonnet"}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	st, err := settings.Open(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("open settings: %v", err)
	}
	vault, err := secret.Open(filepath.Join(dir, "secrets"))
	if err != nil {
		t.Fatalf("open vault: %v", err)
	}

	// Pre-existing static API key entry for the same endpoint must not be overwritten.
	if err := st.AddProvider(settings.ProviderEntry{
		ID:           "static-1",
		Label:        "Static Cloud",
		ProviderName: "openai",
		Endpoint:     srv.URL + "/v1",
		KeyVaultName: "LLM_KEY_static-1",
	}); err != nil {
		t.Fatalf("add static provider: %v", err)
	}

	store := newOAuthSessionStore(st, vault, func() error { return nil })
	started, err := store.start(context.Background(), gateway.OAuthStartRequest{
		Endpoint: srv.URL + "/v1",
		Issuer:   srv.URL + "/realm",
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if started.UserCode != "ABCD-9999" || started.SessionID == "" {
		t.Fatalf("unexpected start response: %+v", started)
	}

	p1, err := store.poll(context.Background(), started.SessionID)
	if err != nil || p1.Status != gateway.OAuthPollPending || p1.Interval != 10 {
		t.Fatalf("poll 1 = (%+v, %v), want pending interval 10", p1, err)
	}
	p2, err := store.poll(context.Background(), started.SessionID)
	if err != nil || p2.Status != gateway.OAuthPollComplete {
		t.Fatalf("poll 2 = (%+v, %v), want complete", p2, err)
	}

	got := st.Get()
	if len(got.Providers) != 2 {
		t.Fatalf("providers = %d, want 2 (static entry must stay intact)", len(got.Providers))
	}
	act, ok := got.Active()
	if !ok || act.AuthMode != gatewayoauth.AuthModeOAuth || act.DefaultModel != "claude-sonnet" {
		t.Fatalf("active provider = %+v", act)
	}

	// Re-signing in preserves ModelCatalogQuery and custom Label when not explicitly overridden.
	act.Label = "Custom Cloud"
	act.ModelCatalogQuery = "tier=pro"
	if err := st.UpdateProvider(act); err != nil {
		t.Fatalf("update provider: %v", err)
	}
	if err := saveOAuthProvider(context.Background(), st, vault, oauthTarget{
		Endpoint: srv.URL + "/v1",
		Issuer:   srv.URL + "/realm",
		Label:    gatewayoauth.DefaultLabel,
	}, gatewayoauth.TokenSet{
		AccessToken: "tok-2",
		ExpiresAt:   time.Now().UTC().Add(time.Hour),
		TokenURL:    srv.URL + "/token",
		ClientID:    gatewayoauth.DefaultClientID,
	}); err != nil {
		t.Fatalf("re-save oauth provider: %v", err)
	}
	act2, _ := st.Get().Active()
	if act2.ID != act.ID || act2.Label != "Custom Cloud" || act2.ModelCatalogQuery != "tier=pro" {
		t.Fatalf("re-sign-in clobbered provider metadata: %+v", act2)
	}
}
