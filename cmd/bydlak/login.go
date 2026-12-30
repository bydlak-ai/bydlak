package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/bydlak-ai/bydlak/internal/gateway"
	"github.com/bydlak-ai/bydlak/internal/gatewayoauth"
	"github.com/bydlak-ai/bydlak/internal/piwire"
	"github.com/bydlak-ai/bydlak/internal/secret"
	"github.com/bydlak-ai/bydlak/internal/settings"
)

const (
	loginSyntax       = "bydlak login [--endpoint <url>] [--issuer <url>] [--client-id <id>] [--label <name>]"
	legacySyntheticID = "default"
)

type oauthTarget struct {
	ProviderID    string
	Label         string
	ExplicitLabel bool
	Endpoint      string
	Issuer        string
	ClientID      string
}

func runLogin(ctx context.Context, stdout, stderr io.Writer, args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	target := oauthTarget{
		Endpoint: gatewayoauth.DefaultEndpoint,
		Issuer:   gatewayoauth.DefaultIssuer,
		ClientID: gatewayoauth.DefaultClientID,
		Label:    gatewayoauth.DefaultLabel,
	}
	noBrowser := false

	fs.StringVar(&target.Endpoint, "endpoint", target.Endpoint, "")
	fs.StringVar(&target.Issuer, "issuer", target.Issuer, "")
	fs.StringVar(&target.ClientID, "client-id", target.ClientID, "")
	fs.StringVar(&target.Label, "label", target.Label, "")
	fs.BoolVar(&noBrowser, "no-browser", false, "")

	if err := fs.Parse(normalizeLongFlags(args)); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	if len(fs.Args()) > 0 {
		return fmt.Errorf("login: unexpected argument %q", fs.Args()[0])
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "label" {
			target.ExplicitLabel = true
		}
	})
	if gatewayoauth.OriginFromEndpoint(target.Endpoint) == "" {
		return fmt.Errorf("login: endpoint must be an http(s) URL, got %q", target.Endpoint)
	}

	configDir := piwire.AgentConfigDir()
	if configDir == "" {
		return fmt.Errorf("login: cannot determine user config directory")
	}
	settingsPath := filepath.Join(configDir, "settings.json")
	st, err := settings.Open(settingsPath)
	if err != nil {
		return fmt.Errorf("login: open settings: %w", err)
	}
	vault, err := secret.Open(filepath.Join(configDir, "secrets"))
	if err != nil {
		return fmt.Errorf("login: open secret vault: %w", err)
	}

	da, err := gatewayoauth.StartDeviceAuth(ctx, target.Issuer, target.ClientID)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}

	openURL := cmp.Or(da.VerificationURIComplete, da.VerificationURI)
	_, _ = fmt.Fprintf(stdout, "Sign in to %s\n\n  Code: %s\n  URL:  %s\n\n", target.Label, da.UserCode, openURL)
	if !noBrowser && openURL != "" {
		tryOpenBrowser(openURL)
	}
	_, _ = fmt.Fprintln(stderr, "Waiting for browser authorization… (Ctrl+C to cancel)")

	interval := time.Duration(da.Interval) * time.Second
	deadline := time.Now().Add(time.Duration(da.ExpiresIn) * time.Second)
	var ts gatewayoauth.TokenSet
	for {
		if time.Now().After(deadline) {
			return fmt.Errorf("login: sign-in code expired — run 'bydlak login' again")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
		var pending string
		ts, pending, err = gatewayoauth.PollDeviceToken(ctx, da.TokenEndpoint, target.ClientID, da.DeviceCode)
		if err != nil {
			return fmt.Errorf("login: %w", err)
		}
		if pending == "slow_down" {
			interval += 5 * time.Second
			continue
		}
		if pending == "" {
			break
		}
	}

	// Re-open settings right before writing so edits made while the user was
	// signing in are not overwritten, and seed any legacy single-provider setup.
	if fresh, openErr := settings.Open(settingsPath); openErr == nil {
		st = fresh
	}
	if err := seedLegacyProvider(st, vault); err != nil {
		return fmt.Errorf("login: seed legacy provider: %w", err)
	}
	if err := saveOAuthProvider(ctx, st, vault, target, ts); err != nil {
		return fmt.Errorf("login: save credentials: %w", err)
	}

	_, _ = fmt.Fprintf(stdout, "Signed in to %s (%s).\n", target.Label, strings.TrimSpace(target.Endpoint))
	if origin := gatewayoauth.OriginFromEndpoint(target.Endpoint); origin != "" {
		if snap, err := gatewayoauth.FetchBudget(ctx, origin, func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+ts.AccessToken)
			return nil
		}); err == nil {
			if snap.Email != "" {
				_, _ = fmt.Fprintf(stdout, "  Account: %s\n", snap.Email)
			}
			if snap.PlanName != "" {
				_, _ = fmt.Fprintf(stdout, "  Plan:    %s ($%.2f / month, $%.2f remaining)\n",
					snap.PlanName, snap.TotalCredits, max(0, snap.TotalCredits-snap.TotalUsage))
			} else if snap.TotalCredits > 0 {
				_, _ = fmt.Fprintf(stdout, "  Budget:  $%.2f / month ($%.2f remaining)\n",
					snap.TotalCredits, max(0, snap.TotalCredits-snap.TotalUsage))
			}
		}
	}
	if act, ok := st.Get().Active(); ok && act.DefaultModel != "" {
		_, _ = fmt.Fprintf(stdout, "  Model:   %s\n", act.DefaultModel)
	}
	return nil
}

func seedLegacyProvider(st *settings.Store, vault *secret.Store) error {
	cur := st.Get()
	if len(cur.Providers) > 0 {
		return nil
	}
	hasLegacyKey := vaultHasName(vault, piwire.LegacyOpenRouterVaultKey)
	if cur.LLMBaseURL == "" && cur.DefaultModel == "" && !hasLegacyKey {
		return nil
	}
	keyName := ""
	endpoint := cur.LLMBaseURL
	if hasLegacyKey {
		keyName = piwire.LegacyOpenRouterVaultKey
		endpoint = cmp.Or(endpoint, piwire.OpenRouterBase)
	}
	return st.AddProvider(settings.ProviderEntry{
		ID:           legacySyntheticID,
		Label:        "Default",
		ProviderName: "openai",
		Endpoint:     endpoint,
		KeyVaultName: keyName,
		DefaultModel: cur.DefaultModel,
	})
}

type pendingOAuth struct {
	target     oauthTarget
	deviceCode string
	tokenURL   string
	interval   int
	expiresAt  time.Time
}

type oauthSessionStore struct {
	mu       sync.Mutex
	sessions map[string]pendingOAuth
	st       *settings.Store
	vault    *secret.Store
	seed     func() error
}

func newOAuthSessionStore(st *settings.Store, vault *secret.Store, seed func() error) *oauthSessionStore {
	return &oauthSessionStore{
		sessions: make(map[string]pendingOAuth),
		st:       st,
		vault:    vault,
		seed:     seed,
	}
}

func (s *oauthSessionStore) start(ctx context.Context, req gateway.OAuthStartRequest) (gateway.OAuthStartResponse, error) {
	reqLabel := strings.TrimSpace(req.Label)
	target := oauthTarget{
		ProviderID:    strings.TrimSpace(req.ProviderID),
		Label:         cmp.Or(reqLabel, gatewayoauth.DefaultLabel),
		ExplicitLabel: reqLabel != "",
		Endpoint:      strings.TrimSpace(req.Endpoint),
		Issuer:        strings.TrimSpace(req.Issuer),
		ClientID:      cmp.Or(strings.TrimSpace(req.ClientID), gatewayoauth.DefaultClientID),
	}
	da, err := gatewayoauth.StartDeviceAuth(ctx, target.Issuer, target.ClientID)
	if err != nil {
		return gateway.OAuthStartResponse{}, err
	}
	sessionID := newProviderID() + newProviderID()
	now := time.Now()
	s.mu.Lock()
	for k, v := range s.sessions {
		if now.After(v.expiresAt) {
			delete(s.sessions, k)
		}
	}
	s.sessions[sessionID] = pendingOAuth{
		target:     target,
		deviceCode: da.DeviceCode,
		tokenURL:   da.TokenEndpoint,
		interval:   da.Interval,
		expiresAt:  now.Add(time.Duration(da.ExpiresIn) * time.Second),
	}
	s.mu.Unlock()
	return gateway.OAuthStartResponse{
		SessionID:               sessionID,
		UserCode:                da.UserCode,
		VerificationURI:         da.VerificationURI,
		VerificationURIComplete: da.VerificationURIComplete,
		ExpiresIn:               da.ExpiresIn,
		Interval:                da.Interval,
	}, nil
}

func (s *oauthSessionStore) delete(id string) {
	s.mu.Lock()
	delete(s.sessions, id)
	s.mu.Unlock()
}

func (s *oauthSessionStore) poll(ctx context.Context, sessionID string) (gateway.OAuthPollResponse, error) {
	s.mu.Lock()
	sess, ok := s.sessions[sessionID]
	s.mu.Unlock()
	if !ok {
		return gateway.OAuthPollResponse{Status: gateway.OAuthPollError, Error: "sign-in session not found or expired"}, nil
	}
	if time.Now().After(sess.expiresAt) {
		s.delete(sessionID)
		return gateway.OAuthPollResponse{Status: gateway.OAuthPollError, Error: "sign-in code expired — please start again"}, nil
	}
	ts, pending, err := gatewayoauth.PollDeviceToken(ctx, sess.tokenURL, sess.target.ClientID, sess.deviceCode)
	if err != nil {
		s.delete(sessionID)
		return gateway.OAuthPollResponse{Status: gateway.OAuthPollError, Error: err.Error()}, nil
	}
	if pending != "" {
		interval := sess.interval
		if pending == "slow_down" {
			interval += 5
			s.mu.Lock()
			if cur, exists := s.sessions[sessionID]; exists {
				cur.interval = interval
				s.sessions[sessionID] = cur
			}
			s.mu.Unlock()
		}
		return gateway.OAuthPollResponse{Status: gateway.OAuthPollPending, Interval: interval}, nil
	}
	s.delete(sessionID)

	if err := s.seed(); err != nil {
		return gateway.OAuthPollResponse{Status: gateway.OAuthPollError, Error: err.Error()}, nil
	}
	if err := saveOAuthProvider(ctx, s.st, s.vault, sess.target, ts); err != nil {
		return gateway.OAuthPollResponse{Status: gateway.OAuthPollError, Error: err.Error()}, nil
	}
	return gateway.OAuthPollResponse{Status: gateway.OAuthPollComplete}, nil
}

func saveProviderSecret(vault *secret.Store, keyName, secretLabel, endpoint, value string) error {
	hostName := ""
	if u, err := url.Parse(endpoint); err == nil {
		hostName = u.Hostname()
	}
	return vault.Set(secret.Entry{
		Name:  keyName,
		Label: secretLabel,
		Hosts: []string{hostName},
	}, value)
}

func saveOAuthProvider(ctx context.Context, st *settings.Store, vault *secret.Store, target oauthTarget, ts gatewayoauth.TokenSet) error {
	encoded, err := gatewayoauth.EncodeTokenSet(ts)
	if err != nil {
		return err
	}
	endpoint := strings.TrimSpace(target.Endpoint)
	issuer := strings.TrimSpace(target.Issuer)
	clientID := cmp.Or(strings.TrimSpace(target.ClientID), gatewayoauth.DefaultClientID)
	label := cmp.Or(strings.TrimSpace(target.Label), gatewayoauth.DefaultLabel)

	targetID := target.ProviderID
	var existing settings.ProviderEntry
	found := false
	for _, p := range st.Get().Providers {
		if targetID != "" && p.ID == targetID {
			existing, found = p, true
			break
		}
		if targetID == "" && p.AuthMode == gatewayoauth.AuthModeOAuth &&
			strings.EqualFold(strings.TrimRight(p.Endpoint, "/"), strings.TrimRight(endpoint, "/")) &&
			p.ProviderName == "openai" {
			existing, found = p, true
			targetID = p.ID
			break
		}
	}
	if !found {
		if target.ProviderID != "" {
			return fmt.Errorf("provider %q no longer exists", target.ProviderID)
		}
		targetID = newProviderID()
	}
	keyName := cmp.Or(existing.KeyVaultName, providerKeyName(targetID))
	if found && existing.Label != "" && !target.ExplicitLabel {
		label = existing.Label
	}
	if err := saveProviderSecret(vault, keyName, label+" OAuth session", endpoint, encoded); err != nil {
		return err
	}
	defaultModel := existing.DefaultModel
	if defaultModel == "" {
		defaultModel = gatewayoauth.PickDefaultModel(ctx, endpoint, ts.AccessToken)
	}
	entry := existing
	entry.ID = targetID
	entry.Label = label
	entry.ProviderName = "openai"
	entry.Endpoint = endpoint
	entry.KeyVaultName = keyName
	entry.DefaultModel = defaultModel
	entry.AuthMode = gatewayoauth.AuthModeOAuth
	entry.OAuthIssuer = issuer
	entry.OAuthClientID = clientID
	if found {
		if err := st.UpdateProvider(entry); err != nil {
			return err
		}
	} else if err := st.AddProvider(entry); err != nil {
		return err
	}
	return st.SetActiveProvider(targetID)
}

func tryOpenBrowser(target string) {
	u, err := url.Parse(strings.TrimSpace(target))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u.String())
	case "linux":
		cmd = exec.Command("xdg-open", u.String())
	default:
		return
	}
	_ = cmd.Start()
}
