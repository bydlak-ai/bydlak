package gatewayoauth

import (
	"bytes"
	"cmp"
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
	"github.com/bydlak-ai/bydlak/internal/ports"
	"github.com/bydlak-ai/bydlak/internal/secret"
)

const (
	DefaultEndpoint = "https://llm.bydlak.dev/v1"
	DefaultIssuer   = "https://auth.bydlak.dev/realms/llm-gateway"
	DefaultClientID = "llm-gateway-cli"
	DefaultLabel    = "Bydlak Cloud"
	AuthModeOAuth   = "oauth"

	tokenSetKind     = "gateway_oauth_v1"
	tokenRefreshSkew = 60 * time.Second
	maxResponseBytes = 1 << 20
)

var ErrSessionExpired = errors.New("sign-in session expired — sign in again in Settings → Providers or run 'bydlak login'")

var httpClient = &http.Client{
	Timeout:       20 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type Discovery struct {
	Issuer                      string `json:"issuer,omitempty"`
	DeviceAuthorizationEndpoint string `json:"device_authorization_endpoint"`
	TokenEndpoint               string `json:"token_endpoint"`
}

type DeviceAuth struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete,omitempty"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
	TokenEndpoint           string `json:"-"`
}

type TokenSet struct {
	Kind         string    `json:"kind"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	ExpiresAt    time.Time `json:"expires_at"`
	TokenURL     string    `json:"token_url"`
	ClientID     string    `json:"client_id"`
}

type tokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresIn        int    `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func EncodeTokenSet(ts TokenSet) (string, error) {
	ts.Kind = tokenSetKind
	b, err := json.Marshal(ts)
	if err != nil {
		return "", fmt.Errorf("encode oauth token set: %w", err)
	}
	return string(b), nil
}

func DecodeTokenSet(raw []byte) (TokenSet, bool) {
	trimmed := bytes.TrimSpace(raw)
	if !bytes.HasPrefix(trimmed, []byte("{")) {
		return TokenSet{}, false
	}
	var ts TokenSet
	if err := json.Unmarshal(trimmed, &ts); err != nil || ts.Kind != tokenSetKind || ts.AccessToken == "" {
		return TokenSet{}, false
	}
	return ts, true
}

func Discover(ctx context.Context, issuer string) (Discovery, error) {
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	if issuer == "" {
		return Discovery{}, errors.New("oauth issuer URL is required")
	}
	issuerURL, err := parseHTTPURL(issuer)
	if err != nil {
		return Discovery{}, fmt.Errorf("oauth issuer: %w", err)
	}
	keycloakFallback := Discovery{
		Issuer:                      issuer,
		DeviceAuthorizationEndpoint: issuer + "/protocol/openid-connect/auth/device",
		TokenEndpoint:               issuer + "/protocol/openid-connect/token",
	}
	var doc Discovery
	if err := getJSON(ctx, issuer+"/.well-known/openid-configuration", nil, &doc); err != nil {
		return keycloakFallback, nil
	}
	if doc.Issuer != "" && strings.TrimRight(doc.Issuer, "/") != issuer {
		return Discovery{}, fmt.Errorf("oidc discovery issuer %q does not match %q", doc.Issuer, issuer)
	}
	doc.DeviceAuthorizationEndpoint = cmp.Or(doc.DeviceAuthorizationEndpoint, keycloakFallback.DeviceAuthorizationEndpoint)
	doc.TokenEndpoint = cmp.Or(doc.TokenEndpoint, keycloakFallback.TokenEndpoint)
	if err := validateIssuerBoundURL(issuerURL, doc.DeviceAuthorizationEndpoint); err != nil {
		return Discovery{}, fmt.Errorf("oidc device_authorization_endpoint: %w", err)
	}
	if err := validateIssuerBoundURL(issuerURL, doc.TokenEndpoint); err != nil {
		return Discovery{}, fmt.Errorf("oidc token_endpoint: %w", err)
	}
	return doc, nil
}

func StartDeviceAuth(ctx context.Context, issuer, clientID string) (DeviceAuth, error) {
	clientID = cmp.Or(strings.TrimSpace(clientID), DefaultClientID)
	disc, err := Discover(ctx, issuer)
	if err != nil {
		return DeviceAuth{}, err
	}
	issuerURL, err := parseHTTPURL(strings.TrimRight(strings.TrimSpace(issuer), "/"))
	if err != nil {
		return DeviceAuth{}, fmt.Errorf("oauth issuer: %w", err)
	}
	status, body, err := postForm(ctx, disc.DeviceAuthorizationEndpoint, url.Values{"client_id": {clientID}})
	if err != nil {
		return DeviceAuth{}, fmt.Errorf("device authorization request: %w", err)
	}
	if status != http.StatusOK {
		return DeviceAuth{}, fmt.Errorf("device authorization failed (status %d)", status)
	}
	var out DeviceAuth
	if err := json.Unmarshal(body, &out); err != nil {
		return DeviceAuth{}, fmt.Errorf("decode device authorization: %w", err)
	}
	if out.DeviceCode == "" || out.UserCode == "" {
		return DeviceAuth{}, errors.New("device authorization response missing codes")
	}
	if _, err := validateVerificationURL(issuerURL, out.VerificationURI); err != nil {
		return DeviceAuth{}, fmt.Errorf("invalid verification_uri: %w", err)
	}
	if out.VerificationURIComplete != "" {
		if _, err := validateVerificationURL(issuerURL, out.VerificationURIComplete); err != nil {
			return DeviceAuth{}, fmt.Errorf("invalid verification_uri_complete: %w", err)
		}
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

func PollDeviceToken(ctx context.Context, tokenURL, clientID, deviceCode string) (TokenSet, string, error) {
	clientID = cmp.Or(strings.TrimSpace(clientID), DefaultClientID)
	status, body, err := postForm(ctx, tokenURL, url.Values{
		"client_id":   {clientID},
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
		"device_code": {deviceCode},
	})
	if err != nil {
		return TokenSet{}, "", fmt.Errorf("poll token: %w", err)
	}
	var tr tokenResponse
	_ = json.Unmarshal(body, &tr)
	if status == http.StatusOK && tr.AccessToken != "" {
		return buildTokenSet(tr, tokenURL, clientID, ""), "", nil
	}
	switch tr.Error {
	case "authorization_pending", "slow_down":
		return TokenSet{}, tr.Error, nil
	case "expired_token":
		return TokenSet{}, "", errors.New("sign-in code expired — please start again")
	case "access_denied":
		return TokenSet{}, "", errors.New("sign-in was cancelled")
	default:
		if code := safeOAuthErrorCode(tr.Error); code != "" {
			return TokenSet{}, "", fmt.Errorf("token exchange failed (status %d: %s)", status, code)
		}
		return TokenSet{}, "", fmt.Errorf("token exchange failed (status %d)", status)
	}
}

func RefreshToken(ctx context.Context, tokenURL, clientID, refreshToken string) (TokenSet, error) {
	if strings.TrimSpace(refreshToken) == "" {
		return TokenSet{}, ErrSessionExpired
	}
	clientID = cmp.Or(strings.TrimSpace(clientID), DefaultClientID)
	status, body, err := postForm(ctx, tokenURL, url.Values{
		"client_id":     {clientID},
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
	})
	if err != nil {
		return TokenSet{}, fmt.Errorf("refresh token request: %w", err)
	}
	var tr tokenResponse
	_ = json.Unmarshal(body, &tr)
	if status != http.StatusOK || tr.AccessToken == "" {
		if status == http.StatusBadRequest || status == http.StatusUnauthorized || tr.Error == "invalid_grant" {
			return TokenSet{}, ErrSessionExpired
		}
		if code := safeOAuthErrorCode(tr.Error); code != "" {
			return TokenSet{}, fmt.Errorf("refresh token failed (status %d: %s)", status, code)
		}
		return TokenSet{}, fmt.Errorf("refresh token failed (status %d)", status)
	}
	return buildTokenSet(tr, tokenURL, clientID, refreshToken), nil
}

type TokenProvider struct {
	vault *secret.Store
	mu    sync.Mutex
	now   func() time.Time
}

var _ ports.SecretProvider = (*TokenProvider)(nil)

func NewTokenProvider(vault *secret.Store) *TokenProvider {
	return &TokenProvider{vault: vault, now: time.Now}
}

func (*TokenProvider) Name() string { return "bydlak-vault-oauth" }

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
	if p.isFresh(ts) {
		return core.NewSecretValue([]byte(ts.AccessToken)), nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.vault.Reload(); err != nil {
		return core.SecretValue{}, fmt.Errorf("reload secret vault: %w", err)
	}
	ts, currentEncoded, isOAuth, err := p.readTokenSet(ctx, ref)
	if err != nil {
		return core.SecretValue{}, err
	}
	if !isOAuth {
		return core.NewSecretValue([]byte(currentEncoded)), nil
	}
	if p.isFresh(ts) {
		return core.NewSecretValue([]byte(ts.AccessToken)), nil
	}

	refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	fresh, err := RefreshToken(refreshCtx, ts.TokenURL, ts.ClientID, ts.RefreshToken)
	if err != nil {
		if errors.Is(err, ErrSessionExpired) {
			if reloadErr := p.vault.Reload(); reloadErr == nil {
				if latest, latestRaw, stillOAuth, rerr := p.readTokenSet(ctx, ref); rerr == nil {
					if !stillOAuth {
						return core.NewSecretValue([]byte(latestRaw)), nil
					}
					if p.isFresh(latest) {
						return core.NewSecretValue([]byte(latest.AccessToken)), nil
					}
				}
			}
			return core.SecretValue{}, sessionExpiredProviderErr()
		}
		return core.SecretValue{}, err
	}
	encoded, err := EncodeTokenSet(fresh)
	if err != nil {
		return core.SecretValue{}, err
	}
	updated, err := p.vault.CompareAndUpdateValue(ref.Name, currentEncoded, encoded)
	if err != nil {
		return core.SecretValue{}, fmt.Errorf("persist refreshed oauth token: %w", err)
	}
	if !updated {
		latest, latestRaw, stillOAuth, rerr := p.readTokenSet(ctx, ref)
		if rerr != nil {
			return core.SecretValue{}, rerr
		}
		if !stillOAuth {
			return core.NewSecretValue([]byte(latestRaw)), nil
		}
		return core.NewSecretValue([]byte(latest.AccessToken)), nil
	}
	return core.NewSecretValue([]byte(fresh.AccessToken)), nil
}

func sessionExpiredProviderErr() error {
	return &ports.ProviderError{StatusCode: http.StatusUnauthorized, Err: ErrSessionExpired}
}

func (p *TokenProvider) isFresh(ts TokenSet) bool {
	return p.now().UTC().Add(tokenRefreshSkew).Before(ts.ExpiresAt)
}

func (p *TokenProvider) readTokenSet(ctx context.Context, ref core.SecretRef) (TokenSet, string, bool, error) {
	raw, err := p.vault.Resolve(ctx, ref)
	if err != nil {
		return TokenSet{}, "", false, err
	}
	rawStr := string(raw.Expose())
	ts, ok := DecodeTokenSet(raw.Expose())
	raw.Destroy()
	return ts, rawStr, ok, nil
}

type BudgetSnapshot struct {
	Email        string
	PlanName     string
	TotalCredits float64
	TotalUsage   float64
	WalletUSD    float64
	PortalURL    string
}

func OriginFromEndpoint(endpoint string) string {
	u, err := parseHTTPURL(strings.TrimSpace(endpoint))
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func FetchBudget(ctx context.Context, gatewayOrigin string, authorize func(context.Context, *http.Request) error) (BudgetSnapshot, error) {
	gatewayOrigin = strings.TrimRight(strings.TrimSpace(gatewayOrigin), "/")
	if _, err := parseHTTPURL(gatewayOrigin); err != nil {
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
	var usage struct {
		MonthlyBudget struct {
			MaxLimit     float64 `json:"max_limit"`
			CurrentUsage float64 `json:"current_usage"`
		} `json:"monthly_budget"`
		Stats struct {
			TotalCost float64 `json:"total_cost"`
		} `json:"stats"`
	}

	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var meErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := getJSON(reqCtx, gatewayOrigin+"/api/v1/me", authorize, &me); err != nil {
			meErr = err
			cancel()
		}
	}()
	go func() {
		defer wg.Done()
		_ = getJSON(reqCtx, gatewayOrigin+"/api/v1/usage", authorize, &usage)
	}()
	wg.Wait()
	if meErr != nil {
		return BudgetSnapshot{}, meErr
	}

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

func PickDefaultModel(ctx context.Context, endpoint, accessToken string) string {
	u, err := parseHTTPURL(strings.TrimSpace(endpoint))
	if err != nil {
		return ""
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var resp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	err = getJSON(probeCtx, u.JoinPath("models").String(), func(_ context.Context, req *http.Request) error {
		if accessToken != "" {
			req.Header.Set("Authorization", "Bearer "+accessToken)
		}
		return nil
	}, &resp)
	if err != nil {
		return ""
	}
	for _, m := range resp.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			return id
		}
	}
	return ""
}

func postForm(ctx context.Context, targetURL string, form url.Values) (int, []byte, error) {
	if _, err := parseHTTPURL(targetURL); err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, body, nil
}

func buildTokenSet(tr tokenResponse, tokenURL, clientID, fallbackRefresh string) TokenSet {
	ttl := time.Duration(tr.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return TokenSet{
		Kind:         tokenSetKind,
		AccessToken:  tr.AccessToken,
		RefreshToken: cmp.Or(tr.RefreshToken, fallbackRefresh),
		ExpiresAt:    time.Now().UTC().Add(ttl),
		TokenURL:     tokenURL,
		ClientID:     clientID,
	}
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
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s: status %d: %s", targetURL, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(dst)
}

func parseHTTPURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("expected http(s) URL, got %q", raw)
	}
	return u, nil
}

func validateIssuerBoundURL(issuerURL *url.URL, raw string) error {
	u, err := validateVerificationURL(issuerURL, raw)
	if err != nil {
		return err
	}
	if !strings.EqualFold(u.Hostname(), issuerURL.Hostname()) {
		return fmt.Errorf("host %q does not match issuer host %q", u.Hostname(), issuerURL.Hostname())
	}
	return nil
}

func validateVerificationURL(issuerURL *url.URL, raw string) (*url.URL, error) {
	u, err := parseHTTPURL(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}
	if issuerURL.Scheme == "https" && u.Scheme != "https" {
		return nil, fmt.Errorf("expected https URL for https issuer, got %q", raw)
	}
	return u, nil
}

func safeOAuthErrorCode(code string) string {
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 64 {
		return ""
	}
	for _, r := range code {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-') {
			return ""
		}
	}
	return code
}
