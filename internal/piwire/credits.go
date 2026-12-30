package piwire

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/gatewayoauth"
	"github.com/bydlak-ai/bydlak/internal/secret"
)

// Account-credits wiring: a thin closure over OpenRouter's /credits endpoint
// OR a tyci-llm-gateway control plane's /api/v1/me + /api/v1/usage endpoints,
// built from the same resolved Config and secret-broker discipline as the
// chat provider. The gateway holds only the closure — never the key or token —
// and serves the totals to the Settings tab's provider panel.

// CreditsInfo holds credit/budget totals in USD; remaining = TotalCredits - TotalUsage.
type CreditsInfo struct {
	TotalCredits float64 `json:"total_credits"`
	TotalUsage   float64 `json:"total_usage"`
	Label        string  `json:"label,omitempty"`
	Period       string  `json:"period,omitempty"`
	PortalURL    string  `json:"portal_url,omitempty"`
	WalletUSD    float64 `json:"wallet_usd,omitempty"`
}

// creditsClient bounds one totals fetch — a tiny JSON blob, so generous.
var creditsClient = &http.Client{
	Timeout:       15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// CreditsFetcher returns the account-credits closure the gateway serves, or
// nil when the configured endpoint has no supported credits/budget surface.
func (c Config) CreditsFetcher() func(ctx context.Context) (CreditsInfo, error) {
	if c.openRouterHosted() {
		a := c.audioClient() // reused for its broker + ref; requests go out below
		return func(ctx context.Context) (CreditsInfo, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base+"/credits", nil)
			if err != nil {
				return CreditsInfo{}, err
			}
			if err := a.broker.Apply(ctx, a.ref, req); err != nil {
				return CreditsInfo{}, err
			}
			resp, err := creditsClient.Do(req)
			if err != nil {
				return CreditsInfo{}, err
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK {
				snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
				return CreditsInfo{}, fmt.Errorf("/credits: status %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
			}
			var out struct {
				Data CreditsInfo `json:"data"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
				return CreditsInfo{}, fmt.Errorf("decode credits: %w", err)
			}
			out.Data.Label = "OpenRouter credits"
			return out.Data, nil
		}
	}

	if c.AuthMode == gatewayoauth.AuthModeOAuth && c.HasLLM && c.BaseURL != "" {
		origin := gatewayoauth.OriginFromEndpoint(c.BaseURL)
		if origin == "" {
			return nil
		}
		host := ""
		if u, err := url.Parse(origin); err == nil {
			host = u.Hostname()
		}
		ref := core.SecretRef{Name: c.KeyEnv}
		broker := secret.NewBroker(c.keyProvider(), secret.Binding{
			Ref:    ref,
			Hosts:  []string{host},
			Inject: secret.BearerInjector,
		})
		return func(ctx context.Context) (CreditsInfo, error) {
			snap, err := gatewayoauth.FetchBudget(ctx, origin, func(rctx context.Context, req *http.Request) error {
				return broker.Apply(rctx, ref, req)
			})
			if err != nil {
				return CreditsInfo{}, err
			}
			label := "Monthly budget"
			if snap.PlanName != "" {
				label = snap.PlanName + " · monthly budget"
			}
			return CreditsInfo{
				TotalCredits: snap.TotalCredits,
				TotalUsage:   snap.TotalUsage,
				Label:        label,
				Period:       "monthly",
				PortalURL:    snap.PortalURL,
				WalletUSD:    snap.WalletUSD,
			}, nil
		}
	}

	return nil
}
