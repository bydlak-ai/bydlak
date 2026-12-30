// Package gatewayoauth implements OAuth 2.0 Device Authorization (RFC 8628),
// token refresh, and account budget queries for self-hosted LLM gateways such
// as tyci-llm-gateway (default: https://llm.bydlak.dev/v1).
//
// Tokens are serialized as JSON and stored inside bydlak's existing encrypted
// secret.Store vault (ADR-0016). TokenProvider wraps that vault at the
// ports.SecretProvider boundary so every outbound HTTP consumer (chat, model
// catalog, credits) transparently injects and rotates Bearer tokens without
// ever exposing credentials to the agent or browser UI.
package gatewayoauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/modelcatalog"
	"github.com/bydlak-ai/bydlak/internal/ports"
	"github.com/bydlak-ai/bydlak/internal/secret"
)

const (
	// DefaultEndpoint is the default Bydlak Cloud OpenAI-compatible inference URL.
	DefaultEndpoint = "https://llm.bydlak.dev/v1"
	// DefaultIssuer is the default Keycloak realm issuer for Bydlak Cloud.
	DefaultIssuer = "https://auth.bydlak.dev/realms/llm-gateway"
	// DefaultClientID is the public OAuth 2.0 Device Authorization client ID.
	DefaultClientID = "llm-gateway-cli"
	// DefaultLabel is the default display name for the Bydlak Cloud provider entry.
	DefaultLabel = "Bydlak Cloud"

	tokenRefreshSkew = 60 * time.Second
	maxResponseBytes = 1 << 20
)

// AuthModeOAuth marks a settings.ProviderEntry that authenticates via OAuth 2.0
// Device Authorization rather than a static API key.
const AuthModeOAuth = "oauth"

// ErrSessionExpired is returned when a stored OAuth token cannot be refreshed.
var ErrSessionExpired = errors.New("OAuth session expired — sign in again in Settings → Providers or run 'bydlak login'")

// httpClient refuses redirects (anti-exfiltration, matching providerkit.NewBase).
var httpClient = &http.Client{
	Timeout:       20 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Discovery holds the OAuth 2.0 endpoints needed for Device Authorization.
type Discovery struct {
	DeviceAuthorizationEndpoint string `json:"device_authorization_endpoint"`
	TokenEndpoint               string `json:"token_endpoint"`
}

// DeviceAuth is the response from the OAuth 2.0 device authorization endpoint.
type DeviceAuth struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete,omitempty"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
	TokenEndpoint           string `json:"-"`
}

// TokenSet is the encrypted JSON payload stored in bydlak's secret.Store vault
// under a provider's KeyVaultName.
type TokenSet struct {
	Kind         string    `json:"kind"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	ExpiresAt    time.Time `json:"expires_at"`
	TokenURL     string    `json:"token_url"`
	ClientID     string    `json:"client_id"`
}

const tokenSetKind = "gateway_oauth_v1"

// EncodeTokenSet marshals ts for storage inside secret.Store.
func EncodeTokenSet(ts TokenSet) (string, error) {
	ts.Kind = tokenSetKind
	b, err := json.Marshal(ts)
	if err != nil {
		return "", fmt.Errorf("encode oauth token set: %w", err)
	}
	return string(b), nil
}

// DecodeTokenSet returns (ts, true) when raw is an encoded gateway OAuth token
// set, or (zero, false) when raw is a plain static API key.
func DecodeTokenSet(raw []byte) (TokenSet, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(trimmed, "{") {
		return TokenSet{}, false
	}
	var ts TokenSet
	if err := json.Unmarshal([]byte(trimmed), &ts); err != nil {
		return TokenSet{}, false
	}
	if ts.Kind != tokenSetKind || ts.AccessToken == "" {
		return TokenSet{}, false
	}
	return ts, true
}

// Discover resolves device and token endpoints from OIDC discovery, falling
// back to Keycloak's standard paths when discovery omits them.
func Discover(ctx context.Context, issuer string) (Discovery, error) {
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	if issuer == "" {
		return Discovery{}, errors.New("oauth issuer URL is required")
	}
	if err := validateHTTPURL(issuer); err != nil {
		return Discovery{}, fmt.Errorf("oauth issuer: %w", err)
	}
	fallback := Discovery{
		DeviceAuthorizationEndpoint: issuer + "/protocol/openid-connect/auth/device",
		TokenEndpoint:               issuer + "/protocol/openid-connect/token",
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return fallback, nil
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fallback, nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fallback, nil
	}
	var doc Discovery
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&doc); err != nil {
		return fallback, nil
	}
	if doc.DeviceAuthorizationEndpoint == "" {
		doc.DeviceAuthorizationEndpoint = fallback.DeviceAuthorizationEndpoint
	}
	if doc.TokenEndpoint == "" {
		doc.TokenEndpoint = fallback.TokenEndpoint
	}
	return doc, nil
}

// StartDeviceAuth initiates an OAuth 2.0 Device Authorization grant.
func StartDeviceAuth(ctx context.Context, issuer, clientID string) (DeviceAuth, error) {
	if strings.TrimSpace(clientID) == "" {
		clientID = DefaultClientID
	}
	disc, err := Discover(ctx, issuer)
	if err != nil {
		return DeviceAuth{}, err
	}
	form := url.Values{}
	form.Set("client_id", clientID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, disc.DeviceAuthorizationEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return DeviceAuth{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := httpClient.Do(req)
	if err != nil {
		return DeviceAuth{}, fmt.Errorf("device authorization request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return DeviceAuth{}, fmt.Errorf("read device authorization response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return DeviceAuth{}, fmt.Errorf("device authorization failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out DeviceAuth
	if err := json.Unmarshal(body, &out); err != nil {
		return DeviceAuth{}, fmt.Errorf("decode device authorization: %w", err)
	}
	if out.DeviceCode == "" || out.UserCode == "" {
		return DeviceAuth{}, errors.New("device authorization response missing codes")
	}
	if out.Interval <= 0 {
		out.Interval = 5
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 600
	}
	out.TokenEndpoint = disc.TokenEndpoint
	return out, nil
}

type tokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresIn        int    `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

// PollDeviceToken executes one non-blocking token poll for deviceCode.
// When authorization is still pending, pendingCode is "authorization_pending"
// or "slow_down" and err is nil.
func PollDeviceToken(ctx context.Context, tokenURL, clientID, deviceCode string) (TokenSet, string, error) {
	if strings.TrimSpace(clientID) == "" {
		clientID = DefaultClientID
	}
	if err := validateHTTPURL(tokenURL); err != nil {
		return TokenSet{}, "", fmt.Errorf("token endpoint: %w", err)
	}
	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:device_code")
	form.Set("device_code", deviceCode)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return TokenSet{}, "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := httpClient.Do(req)
	if err != nil {
		return TokenSet{}, "", fmt.Errorf("poll token: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return TokenSet{}, "", fmt.Errorf("read token response: %w", err)
	}
	var tr tokenResponse
	_ = json.Unmarshal(body, &tr)
	if resp.StatusCode == http.StatusOK && tr.AccessToken != "" {
		ttl := time.Duration(tr.ExpiresIn) * time.Second
		if ttl <= 0 {
			ttl = 5 * time.Minute
		}
		return TokenSet{
			Kind:         tokenSetKind,
			AccessToken:  tr.AccessToken,
			RefreshToken: tr.RefreshToken,
			ExpiresAt:    time.Now().UTC().Add(ttl),
			TokenURL:     tokenURL,
			ClientID:     clientID,
		}, "", nil
	}
	switch tr.Error {
	case "authorization_pending", "slow_down":
		return TokenSet{}, tr.Error, nil
	case "expired_token":
		return TokenSet{}, "", errors.New("sign-in code expired — please start again")
	case "access_denied":
		return TokenSet{}, "", errors.New("sign-in was cancelled")
	default:
		msg := strings.TrimSpace(tr.ErrorDescription)
		if msg == "" {
			msg = strings.TrimSpace(tr.Error)
		}
		if msg == "" {
			msg = strings.TrimSpace(string(body))
		}
		return TokenSet{}, "", fmt.Errorf("token exchange failed (%d): %s", resp.StatusCode, msg)
	}
}

// RefreshToken exchanges a refresh token for a fresh access token (and rotated
// refresh token if the IdP returns one).
func RefreshToken(ctx context.Context, tokenURL, clientID, refreshToken string) (TokenSet, error) {
	if err := validateHTTPURL(tokenURL); err != nil {
		return TokenSet{}, fmt.Errorf("token endpoint: %w", err)
	}
	if strings.TrimSpace(refreshToken) == "" {
		return TokenSet{}, ErrSessionExpired
	}
	if strings.TrimSpace(clientID) == "" {
		clientID = DefaultClientID
	}
	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return TokenSet{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := httpClient.Do(req)
	if err != nil {
		return TokenSet{}, fmt.Errorf("refresh token request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return TokenSet{}, fmt.Errorf("read refresh response: %w", err)
	}
	var tr tokenResponse
	_ = json.Unmarshal(body, &tr)
	if resp.StatusCode != http.StatusOK || tr.AccessToken == "" {
		if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized || tr.Error == "invalid_grant" {
			return TokenSet{}, ErrSessionExpired
		}
		return TokenSet{}, fmt.Errorf("refresh token failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	ttl := time.Duration(tr.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	nextRefresh := tr.RefreshToken
	if nextRefresh == "" {
		nextRefresh = refreshToken
	}
	return TokenSet{
		Kind:         tokenSetKind,
		AccessToken:  tr.AccessToken,
		RefreshToken: nextRefresh,
		ExpiresAt:    time.Now().UTC().Add(ttl),
		TokenURL:     tokenURL,
		ClientID:     clientID,
	}, nil
}

// TokenProvider wraps a secret.Store so OAuth TokenSets stored in the vault are
// resolved as ready-to-use Bearer access tokens and transparently refreshed
// when near expiration. Plain static API keys pass through untouched.
type TokenProvider struct {
	vault *secret.Store
	mu    sync.Mutex
	now   func() time.Time
}

var _ ports.SecretProvider = (*TokenProvider)(nil)

// NewTokenProvider builds a refreshing SecretProvider backed by vault.
func NewTokenProvider(vault *secret.Store) *TokenProvider {
	return &TokenProvider{vault: vault, now: time.Now}
}

func (*TokenProvider) Name() string { return "bydlak-vault-oauth" }

// Resolve decrypts ref from vault. If the stored payload is a gateway OAuth
// TokenSet, it returns the active access token (refreshing and persisting the
// rotated refresh token when within tokenRefreshSkew of expiry).
func (p *TokenProvider) Resolve(ctx context.Context, ref core.SecretRef) (core.SecretValue, error) {
	if p == nil || p.vault == nil {
		return core.SecretValue{}, fmt.Errorf("secret %q: vault unavailable", ref.Name)
	}
	raw, err := p.vault.Resolve(ctx, ref)
	if err != nil {
		return core.SecretValue{}, err
	}
	ts, isOAuth := DecodeTokenSet(raw.Expose())
	if !isOAuth {
		return raw, nil
	}
	raw.Destroy()

	now := p.now().UTC()
	if now.Add(tokenRefreshSkew).Before(ts.ExpiresAt) {
		return core.NewSecretValue([]byte(ts.AccessToken)), nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	// Re-read inside lock in case a concurrent caller already refreshed.
	recheck, err := p.vault.Resolve(ctx, ref)
	if err != nil {
		return core.SecretValue{}, err
	}
	ts, isOAuth = DecodeTokenSet(recheck.Expose())
	recheck.Destroy()
	if !isOAuth {
		return core.SecretValue{}, ErrSessionExpired
	}
	if p.now().UTC().Add(tokenRefreshSkew).Before(ts.ExpiresAt) {
		return core.NewSecretValue([]byte(ts.AccessToken)), nil
	}

	fresh, err := RefreshToken(ctx, ts.TokenURL, ts.ClientID, ts.RefreshToken)
	if err != nil {
		return core.SecretValue{}, err
	}
	encoded, err := EncodeTokenSet(fresh)
	if err != nil {
		return core.SecretValue{}, err
	}
	entry := lookupEntry(p.vault, ref.Name)
	if err := p.vault.Set(entry, encoded); err != nil {
		// Even if persisting the rotated token fails, return the fresh token
		// for this request rather than breaking an in-flight turn.
		return core.NewSecretValue([]byte(fresh.AccessToken)), nil
	}
	return core.NewSecretValue([]byte(fresh.AccessToken)), nil
}

func lookupEntry(vault *secret.Store, name string) secret.Entry {
	for _, e := range vault.List() {
		if e.Name == name {
			return e
		}
	}
	return secret.Entry{Name: name}
}

// BudgetSnapshot is the monthly quota and spend summary returned by a
// tyci-llm-gateway control plane (/api/v1/me + /api/v1/usage).
type BudgetSnapshot struct {
	Email        string
	PlanName     string
	TotalCredits float64
	TotalUsage   float64
	WalletUSD    float64
	PortalURL    string
}

// OriginFromEndpoint derives the gateway portal origin from an OpenAI base URL
// (e.g. "https://llm.bydlak.dev/v1" -> "https://llm.bydlak.dev").
func OriginFromEndpoint(endpoint string) string {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// FetchBudget reads /api/v1/me and /api/v1/usage from gatewayOrigin using
// authorize (typically secret.Broker.Apply) to inject the Bearer token.
func FetchBudget(ctx context.Context, gatewayOrigin string, authorize func(context.Context, *http.Request) error) (BudgetSnapshot, error) {
	gatewayOrigin = strings.TrimRight(strings.TrimSpace(gatewayOrigin), "/")
	if err := validateHTTPURL(gatewayOrigin); err != nil {
		return BudgetSnapshot{}, fmt.Errorf("gateway origin: %w", err)
	}
	var me struct {
		Email               string `json:"email"`
		CreditBalanceCents  int64  `json:"credit_balance_cents"`
		TotalQuotaUSDMicros int64  `json:"total_quota_usd_micros"`
		Plan                *struct {
			Name string `json:"name"`
		} `json:"plan"`
	}
	if err := getJSON(ctx, gatewayOrigin+"/api/v1/me", authorize, &me); err != nil {
		return BudgetSnapshot{}, err
	}
	var usage struct {
		MonthlyBudget struct {
			MaxLimit     float64 `json:"max_limit"`
			CurrentUsage float64 `json:"current_usage"`
		} `json:"monthly_budget"`
		Stats struct {
			TotalCost float64 `json:"total_cost"`
		} `json:"stats"`
	}
	// Usage failure is non-fatal (e.g. fresh account before first request);
	// fall back to zero spend while still reporting quota and wallet.
	_ = getJSON(ctx, gatewayOrigin+"/api/v1/usage", authorize, &usage)

	totalCredits := float64(me.TotalQuotaUSDMicros) / 1_000_000
	if totalCredits <= 0 && usage.MonthlyBudget.MaxLimit > 0 {
		totalCredits = usage.MonthlyBudget.MaxLimit
	}
	used := usage.MonthlyBudget.CurrentUsage
	if used <= 0 {
		used = usage.Stats.TotalCost
	}
	snap := BudgetSnapshot{
		Email:        me.Email,
		TotalCredits: totalCredits,
		TotalUsage:   used,
		WalletUSD:    float64(me.CreditBalanceCents) / 100,
		PortalURL:    gatewayOrigin,
	}
	if me.Plan != nil {
		snap.PlanName = me.Plan.Name
	}
	return snap, nil
}

// PickDefaultModel queries {endpoint}/models with accessToken and returns
// fallback if present in the catalog, otherwise the first model ID advertised
// by the gateway. Returns "" if the catalog cannot be fetched or is empty.
func PickDefaultModel(ctx context.Context, endpoint, accessToken, fallback string) string {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Host == "" {
		return ""
	}
	modelsURL := u.JoinPath("models").String()
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, err := modelcatalog.FetchAuth(probeCtx, modelsURL, func(_ context.Context, req *http.Request) error {
		if accessToken != "" {
			req.Header.Set("Authorization", "Bearer "+accessToken)
		}
		return nil
	})
	if err != nil || len(list) == 0 {
		return ""
	}
	if fallback != "" {
		for _, m := range list {
			if m.ID == fallback {
				return fallback
			}
		}
	}
	return list[0].ID
}

func getJSON(ctx context.Context, targetURL string, authorize func(context.Context, *http.Request) error, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	if authorize != nil {
		if err := authorize(ctx, req); err != nil {
			return err
		}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s: status %d: %s", targetURL, resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(dst)
}

func validateHTTPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("expected http(s) URL, got %q", raw)
	}
	return nil
}
