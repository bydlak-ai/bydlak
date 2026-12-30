package gatewayoauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/ports"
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

	if got := PickDefaultModel(ctx, srv.URL+"/v1", ts.AccessToken); got != "anthropic/claude-sonnet-4" {
		t.Errorf("PickDefaultModel = %q, want anthropic/claude-sonnet-4", got)
	}
}

func TestDiscoverAndStartDeviceAuthValidation(t *testing.T) {
	badHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Discovery{
			DeviceAuthorizationEndpoint: "https://evil.example/device",
			TokenEndpoint:               "https://evil.example/token",
		})
	}))
	defer badHost.Close()
	if _, err := Discover(context.Background(), badHost.URL); err == nil {
		t.Fatal("Discover should reject cross-host endpoints")
	}

	var badURI *httptest.Server
	badURI = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(Discovery{
				DeviceAuthorizationEndpoint: badURI.URL + "/device",
				TokenEndpoint:               badURI.URL + "/token",
			})
		case "/device":
			_ = json.NewEncoder(w).Encode(DeviceAuth{
				DeviceCode:      "dev-1",
				UserCode:        "CODE-1",
				VerificationURI: "file:///etc/passwd",
			})
		}
	}))
	defer badURI.Close()
	if _, err := StartDeviceAuth(context.Background(), badURI.URL, ""); err == nil {
		t.Fatal("StartDeviceAuth should reject non-http(s) verification_uri")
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

	expired, err := EncodeTokenSet(TokenSet{
		AccessToken:  "stale-access",
		RefreshToken: "old-refresh",
		ExpiresAt:    time.Now().UTC().Add(tokenRefreshSkew / 2),
		TokenURL:     srv.URL + "/token",
		ClientID:     DefaultClientID,
	})
	if err != nil {
		t.Fatalf("encode token set: %v", err)
	}
	if err := vault.Set(secret.Entry{Name: "LLM_KEY_CLOUD", Hosts: []string{"llm.bydlak.dev"}}, expired); err != nil {
		t.Fatalf("set oauth token: %v", err)
	}

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, rerr := tp.Resolve(context.Background(), core.SecretRef{Name: "LLM_KEY_CLOUD"})
			if rerr != nil {
				t.Errorf("resolve oauth token: %v", rerr)
				return
			}
			if got := string(v.Expose()); got != "fresh-access" {
				t.Errorf("refreshed access token = %q, want fresh-access", got)
			}
			v.Destroy()
		}()
	}
	wg.Wait()
	if refreshCalls.Load() != 1 {
		t.Errorf("refreshCalls = %d, want 1", refreshCalls.Load())
	}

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

	t.Run("expired refresh returns non-retryable ProviderError", func(t *testing.T) {
		failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
		}))
		defer failSrv.Close()
		v2, err := secret.Open(t.TempDir())
		if err != nil {
			t.Fatalf("open vault: %v", err)
		}
		exp, _ := EncodeTokenSet(TokenSet{
			AccessToken:  "old",
			RefreshToken: "dead",
			ExpiresAt:    time.Now().UTC().Add(-time.Minute),
			TokenURL:     failSrv.URL + "/token",
			ClientID:     DefaultClientID,
		})
		if err := v2.Set(secret.Entry{Name: "CLOUD", Hosts: []string{"llm.bydlak.dev"}}, exp); err != nil {
			t.Fatalf("set: %v", err)
		}
		_, err = NewTokenProvider(v2).Resolve(context.Background(), core.SecretRef{Name: "CLOUD"})
		var pe *ports.ProviderError
		if !errors.As(err, &pe) || pe.Retryable() || !errors.Is(err, ErrSessionExpired) {
			t.Fatalf("expected non-retryable ErrSessionExpired ProviderError, got %T: %v", err, err)
		}
	})

	t.Run("refresh preserves secrets added by another process", func(t *testing.T) {
		dir := t.TempDir()
		vA, err := secret.Open(dir)
		if err != nil {
			t.Fatalf("open vA: %v", err)
		}
		exp, _ := EncodeTokenSet(TokenSet{
			AccessToken:  "stale",
			RefreshToken: "old-refresh",
			ExpiresAt:    time.Now().UTC().Add(-time.Minute),
			TokenURL:     srv.URL + "/token",
			ClientID:     DefaultClientID,
		})
		if err := vA.Set(secret.Entry{Name: "CLOUD", Hosts: []string{"llm.bydlak.dev"}}, exp); err != nil {
			t.Fatalf("set CLOUD: %v", err)
		}
		vB, err := secret.Open(dir)
		if err != nil {
			t.Fatalf("open vB: %v", err)
		}
		if err := vB.Set(secret.Entry{Name: "OTHER_TOKEN", Hosts: []string{"api.github.com"}}, "ghp_keepme"); err != nil {
			t.Fatalf("set OTHER_TOKEN: %v", err)
		}
		if val, err := NewTokenProvider(vA).Resolve(context.Background(), core.SecretRef{Name: "CLOUD"}); err != nil {
			t.Fatalf("resolve CLOUD: %v", err)
		} else {
			val.Destroy()
		}
		vC, err := secret.Open(dir)
		if err != nil {
			t.Fatalf("reopen vC: %v", err)
		}
		other, err := vC.Resolve(context.Background(), core.SecretRef{Name: "OTHER_TOKEN"})
		if err != nil || string(other.Expose()) != "ghp_keepme" {
			t.Fatalf("OTHER_TOKEN lost after refresh: (%v, %v)", other, err)
		}
		other.Destroy()

		// Deleting CLOUD in vB prevents CompareAndUpdateValue from resurrecting it.
		if err := vB.Delete("CLOUD"); err != nil {
			t.Fatalf("delete CLOUD: %v", err)
		}
		ok, err := vA.CompareAndUpdateValue("CLOUD", "anything", "should-not-resurrect")
		if err != nil || ok {
			t.Fatalf("CompareAndUpdateValue resurrected deleted secret: ok=%v err=%v", ok, err)
		}
		if err := vC.Reload(); err != nil {
			t.Fatalf("reload vC: %v", err)
		}
		if _, err := vC.Resolve(context.Background(), core.SecretRef{Name: "CLOUD"}); err == nil {
			t.Fatal("deleted CLOUD should stay absent")
		}
	})

	t.Run("oauth error messages do not echo upstream response bodies", func(t *testing.T) {
		leakSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"server_error","error_description":"SENTINEL_SECRET_TOKEN_123"}`))
		}))
		defer leakSrv.Close()
		_, err := RefreshToken(context.Background(), leakSrv.URL+"/token", DefaultClientID, "ref-1")
		if err == nil || bytes.Contains([]byte(err.Error()), []byte("SENTINEL_SECRET_TOKEN_123")) {
			t.Fatalf("RefreshToken error leaked response body: %v", err)
		}
	})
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

	t.Run("usage endpoint failure is non-fatal", func(t *testing.T) {
		noUsage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/me" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"credit_balance_cents":   1500,
					"total_quota_usd_micros": 10_000_000,
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer noUsage.Close()
		s, err := FetchBudget(context.Background(), noUsage.URL, nil)
		if err != nil || s.TotalCredits != 10 || s.TotalUsage != 0 || s.WalletUSD != 15 {
			t.Fatalf("FetchBudget(no usage) = (%+v, %v)", s, err)
		}
	})

	t.Run("refuses redirects", func(t *testing.T) {
		var redirected atomic.Bool
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			redirected.Store(true)
			w.WriteHeader(http.StatusOK)
		}))
		defer target.Close()
		redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL, http.StatusFound)
		}))
		defer redir.Close()
		if _, err := FetchBudget(context.Background(), redir.URL, func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer secret")
			return nil
		}); err == nil {
			t.Fatal("expected redirect refusal error")
		}
		if redirected.Load() {
			t.Fatal("redirect target must not be contacted")
		}
	})
}
