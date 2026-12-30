package gatewayoauth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/secret"
)

func TestDeviceAuthPollAndPickDefaultModel(t *testing.T) {
	var polls atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/realms/llm-gateway/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(Discovery{
				DeviceAuthorizationEndpoint: srv.URL + "/device",
				TokenEndpoint:               srv.URL + "/token",
			})
		case "/device":
			if err := r.ParseForm(); err != nil {
				t.Fatalf("parse form: %v", err)
			}
			if r.FormValue("client_id") != "llm-gateway-cli" {
				t.Errorf("client_id = %q, want llm-gateway-cli", r.FormValue("client_id"))
			}
			_ = json.NewEncoder(w).Encode(DeviceAuth{
				DeviceCode:              "dev-123",
				UserCode:                "ABCD-EFGH",
				VerificationURI:         srv.URL + "/verify",
				VerificationURIComplete: srv.URL + "/verify?user_code=ABCD-EFGH",
				ExpiresIn:               300,
				Interval:                5,
			})
		case "/token":
			n := polls.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "authorization_pending"})
				return
			}
			if n == 2 {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "slow_down"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "access-tok-1",
				"refresh_token": "refresh-tok-1",
				"expires_in":    600,
			})
		case "/v1/models":
			if r.Header.Get("Authorization") != "Bearer access-tok-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "anthropic/claude-sonnet-4"},
					{"id": "openai/gpt-4.1-mini"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	da, err := StartDeviceAuth(ctx, srv.URL+"/realms/llm-gateway", "")
	if err != nil {
		t.Fatalf("StartDeviceAuth: %v", err)
	}
	if da.UserCode != "ABCD-EFGH" || da.DeviceCode != "dev-123" {
		t.Fatalf("unexpected DeviceAuth: %+v", da)
	}

	if _, pending, err := PollDeviceToken(ctx, da.TokenEndpoint, DefaultClientID, da.DeviceCode); err != nil || pending != "authorization_pending" {
		t.Fatalf("poll 1 = (%q, %v), want authorization_pending", pending, err)
	}
	if _, pending, err := PollDeviceToken(ctx, da.TokenEndpoint, DefaultClientID, da.DeviceCode); err != nil || pending != "slow_down" {
		t.Fatalf("poll 2 = (%q, %v), want slow_down", pending, err)
	}
	ts, pending, err := PollDeviceToken(ctx, da.TokenEndpoint, DefaultClientID, da.DeviceCode)
	if err != nil || pending != "" {
		t.Fatalf("poll 3 = (%q, %v), want token", pending, err)
	}
	if ts.AccessToken != "access-tok-1" || ts.RefreshToken != "refresh-tok-1" {
		t.Fatalf("unexpected token set: %+v", ts)
	}

	if got := PickDefaultModel(ctx, srv.URL+"/v1", ts.AccessToken, "gpt-5"); got != "anthropic/claude-sonnet-4" {
		t.Errorf("PickDefaultModel(missing fallback) = %q, want anthropic/claude-sonnet-4", got)
	}
	if got := PickDefaultModel(ctx, srv.URL+"/v1", ts.AccessToken, "openai/gpt-4.1-mini"); got != "openai/gpt-4.1-mini" {
		t.Errorf("PickDefaultModel(present fallback) = %q, want openai/gpt-4.1-mini", got)
	}
}

func TestTokenProviderPassthroughAndRefresh(t *testing.T) {
	var refreshCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshCalls.Add(1)
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		if r.FormValue("grant_type") != "refresh_token" || r.FormValue("refresh_token") != "old-refresh" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "fresh-access",
			"refresh_token": "rotated-refresh",
			"expires_in":    900,
		})
	}))
	defer srv.Close()

	vault, err := secret.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open vault: %v", err)
	}

	// 1. Plain static API key passes through untouched.
	if err := vault.Set(secret.Entry{Name: "API_KEY", Hosts: []string{"llm.bydlak.dev"}}, "sk-static-123"); err != nil {
		t.Fatalf("set api key: %v", err)
	}
	tp := NewTokenProvider(vault)
	val, err := tp.Resolve(context.Background(), core.SecretRef{Name: "API_KEY"})
	if err != nil {
		t.Fatalf("resolve static key: %v", err)
	}
	if got := string(val.Expose()); got != "sk-static-123" {
		t.Errorf("static key = %q, want sk-static-123", got)
	}
	val.Destroy()

	// 2. Expiring OAuth token refreshes and persists rotated refresh token.
	expired, err := EncodeTokenSet(TokenSet{
		AccessToken:  "stale-access",
		RefreshToken: "old-refresh",
		ExpiresAt:    time.Now().UTC().Add(10 * time.Second), // inside 60s skew
		TokenURL:     srv.URL + "/token",
		ClientID:     DefaultClientID,
	})
	if err != nil {
		t.Fatalf("encode token set: %v", err)
	}
	if err := vault.Set(secret.Entry{Name: "LLM_KEY_CLOUD", Hosts: []string{"llm.bydlak.dev"}}, expired); err != nil {
		t.Fatalf("set oauth token: %v", err)
	}

	val, err = tp.Resolve(context.Background(), core.SecretRef{Name: "LLM_KEY_CLOUD"})
	if err != nil {
		t.Fatalf("resolve oauth token: %v", err)
	}
	if got := string(val.Expose()); got != "fresh-access" {
		t.Errorf("refreshed access token = %q, want fresh-access", got)
	}
	val.Destroy()
	if refreshCalls.Load() != 1 {
		t.Errorf("refreshCalls = %d, want 1", refreshCalls.Load())
	}

	// Subsequent resolve uses persisted fresh token without another refresh call.
	val, err = tp.Resolve(context.Background(), core.SecretRef{Name: "LLM_KEY_CLOUD"})
	if err != nil {
		t.Fatalf("second resolve oauth token: %v", err)
	}
	if got := string(val.Expose()); got != "fresh-access" {
		t.Errorf("cached access token = %q, want fresh-access", got)
	}
	val.Destroy()
	if refreshCalls.Load() != 1 {
		t.Errorf("refreshCalls after cached resolve = %d, want 1", refreshCalls.Load())
	}
}

func TestFetchBudget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-xyz" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/me":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"email":                  "dev@bydlak.dev",
				"credit_balance_cents":   1500,
				"total_quota_usd_micros": 10_000_000,
				"plan":                   map[string]any{"name": "Bydlak Trial"},
			})
		case "/api/v1/usage":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"monthly_budget": map[string]any{"max_limit": 10.0, "current_usage": 3.42},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	snap, err := FetchBudget(context.Background(), srv.URL, func(_ context.Context, req *http.Request) error {
		req.Header.Set("Authorization", "Bearer tok-xyz")
		return nil
	})
	if err != nil {
		t.Fatalf("FetchBudget: %v", err)
	}
	if snap.PlanName != "Bydlak Trial" || snap.TotalCredits != 10 || snap.TotalUsage != 3.42 || snap.WalletUSD != 15 {
		t.Fatalf("unexpected BudgetSnapshot: %+v", snap)
	}
	if got := OriginFromEndpoint("https://llm.bydlak.dev/v1"); got != "https://llm.bydlak.dev" {
		t.Errorf("OriginFromEndpoint = %q, want https://llm.bydlak.dev", got)
	}
}
