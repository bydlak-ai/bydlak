package piwire

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/fake"
	"github.com/bydlak-ai/bydlak/internal/gatewayoauth"
	"github.com/bydlak-ai/bydlak/internal/modelcatalog"
	"github.com/bydlak-ai/bydlak/internal/ports"
	"github.com/bydlak-ai/bydlak/internal/provider/anthropic"
	"github.com/bydlak-ai/bydlak/internal/provider/google"
	"github.com/bydlak-ai/bydlak/internal/provider/openai"
	"github.com/bydlak-ai/bydlak/internal/secret"
	"github.com/bydlak-ai/bydlak/internal/settings"
)

// OpenRouterBase is the OpenRouter endpoint the onboarding path defaults to —
// exported so the web door's provider panel can show where a freshly pasted
// key will route before any key exists.
const OpenRouterBase = "https://openrouter.ai/api/v1"

const openRouterKeyEnv = "BYDLAK_OPENROUTER_API_KEY"

// LegacyOpenRouterVaultKey is the stored credential name used by the original
// provider panel. It is not an environment variable.
const LegacyOpenRouterVaultKey = "OPENROUTER_API_KEY"

// openRouterModel is the default model for the OpenRouter onboarding path,
// where model ids use provider-slug form.
const openRouterModel = "anthropic/claude-opus-4.8"

// openRouterImageModel is the default backing model for OpenRouter's
// image_generation server tool on the onboarding path. The tool's own default
// (openai/gpt-5-image) is overridden because Gemini's image model is cheaper,
// fast, and not subject to OpenAI's separate account gating; BYDLAK_IMAGE_MODEL
// overrides it.
const openRouterImageModel = "google/gemini-2.5-flash-image"

// Config is the host's resolved environment: which provider adapter to build,
// where it lives, which env var holds its key, and which models to run.
// LoadConfig is the only place the provider/model environment is read, so the
// full env-var surface is auditable in this one file — plus the two stored
// surfaces the Settings tab writes: the host preference file (endpoint,
// default model) and the secret vault (key). Secret values never enter
// Config — only the key's name; the broker resolves it per request from env
// or the vault.
type Config struct {
	ContextLimits     map[string]map[string]int
	UsageRates        map[string]map[string]UsageRate
	ProviderName      string // "openai", "anthropic", or "google"
	BaseURL           string
	ModelCatalogQuery string
	AuthMode          string // "" / "api_key" or "oauth"
	OAuthIssuer       string
	OAuthClientID     string
	KeyEnv            string // name of the API key (env var, and vault entry)
	HasLLM            bool   // a key is present; false selects the deterministic fake
	Model             string
	DistillModel      string
	// FallbackModels are tried in order, within a turn, after Model exhausts
	// its retries against a transient provider failure (BYDLAK_FALLBACK_MODELS,
	// comma-separated). Same provider/endpoint — model ids the configured
	// adapter accepts. Empty = no fallback.
	FallbackModels []string
	// RetryAttempts overrides how many times a turn re-issues a transient
	// provider failure per model before falling back (BYDLAK_LLM_RETRIES). 0
	// takes the engine's default.
	RetryAttempts int
	// RetryAfterOutput re-issues a provider call that failed after part of
	// its answer streamed. Set by the piped one-shot run, which shows no
	// deltas live; interactive frontends keep it off.
	RetryAfterOutput bool
	// Vault is the managed-secret store opened from the agent config dir, the
	// request-time fallback when the key is not exported in the environment.
	// Nil when no config dir exists or the vault failed to open (env-only).
	Vault      *secret.Store
	oauthVault *gatewayoauth.TokenProvider
	// ImageModel is the backing model for provider-side image generation
	// (BYDLAK_IMAGE_MODEL). Empty leaves the endpoint's own default; the
	// OpenRouter path defaults it to openRouterImageModel.
	ImageModel string
	// Reasoning is the requested thinking effort for every turn
	// (BYDLAK_REASONING: off|minimal|low|medium|high). Empty leaves the
	// provider default (usually no reasoning stream).
	Reasoning core.ReasoningLevel
	// MCPConfigJSON is an inline MCP server config (BYDLAK_MCP_CONFIG); empty
	// falls back to the mcp.json files.
	MCPConfigJSON string
	// ServeDrainTimeout bounds how long `bydlak -serve` waits for an in-flight
	// turn to finish after the client disconnects. Zero means control.Serve's
	// default.
	ServeDrainTimeout time.Duration
}

// providerSpec is the per-provider composition table: default endpoint, the
// env vars that configure it, and how the broker injects the credential
// (ADR-0028: Anthropic wants x-api-key, Google x-goog-api-key, OpenAI Bearer).
type providerSpec struct {
	baseEnv     string
	defaultBase string
	keyEnv      string
	// defaultModel is used when BYDLAK_MODEL is unset; it must be an id the
	// provider's own API accepts (the OpenRouter path overrides it with the
	// slug-form id that gateway expects).
	defaultModel string
	inject       secret.Injector
	build        func(cfg Config, broker *secret.Broker, ref core.SecretRef) ports.LLMProvider
}

var providerSpecs = map[string]providerSpec{
	"openai": {
		baseEnv:      "BYDLAK_OPENAI_BASE_URL",
		defaultBase:  "https://api.openai.com/v1",
		keyEnv:       "BYDLAK_OPENAI_API_KEY",
		defaultModel: "gpt-5",
		inject:       secret.BearerInjector,
		build: func(cfg Config, br *secret.Broker, ref core.SecretRef) ports.LLMProvider {
			opts := []openai.Option{openai.WithAuth(br, ref)}
			if cfg.ImageModel != "" {
				opts = append(opts, openai.WithImageModel(cfg.ImageModel))
			}
			return openai.New(cfg.BaseURL, opts...)
		},
	},
	"anthropic": {
		baseEnv:      "BYDLAK_ANTHROPIC_BASE_URL",
		defaultBase:  "https://api.anthropic.com",
		keyEnv:       "BYDLAK_ANTHROPIC_API_KEY",
		defaultModel: "claude-opus-4-20250514",
		inject:       secret.HeaderInjector("x-api-key"),
		build: func(cfg Config, br *secret.Broker, ref core.SecretRef) ports.LLMProvider {
			return anthropic.New(cfg.BaseURL, anthropic.WithAuth(br, ref))
		},
	},
	"google": {
		baseEnv:      "BYDLAK_GOOGLE_BASE_URL",
		defaultBase:  "https://generativelanguage.googleapis.com",
		keyEnv:       "BYDLAK_GOOGLE_API_KEY",
		defaultModel: "gemini-2.5-pro",
		inject:       secret.HeaderInjector("x-goog-api-key"),
		build: func(cfg Config, br *secret.Broker, ref core.SecretRef) ports.LLMProvider {
			return google.New(cfg.BaseURL, google.WithAuth(br, ref))
		},
	},
}

// LoadConfig resolves the host configuration from the environment, backed by
// the two stores the Settings tab writes: the host preference file (endpoint /
// configured providers) and the secret vault (keys). Env wins where both exist
// — an exported var is launch-explicit; the stored values are the durable
// default underneath.
//
// Provider resolution (ADR-0040): the environment always defines the BASELINE
// provider (BYDLAK_PROVIDER + its base/key envs, plus the OpenRouter onboarding
// branch). When the settings file lists providers AND the environment did not
// pin one explicitly, the file's active entry takes over — this is how the UI's
// multi-provider selection becomes effective. When the file has no providers
// (every pre-existing install, every fresh one), resolution is byte-identical
// to the single-provider behavior, reading the legacy LLMBaseURL/DefaultModel
// fields. No migration is written here; the file only grows providers[] when
// the user saves through the panel.
func LoadConfig() Config {
	return resolveConfig(storedSettings(), openVault())
}

// LoadInspectConfig uses environment credentials without initializing a vault on disk.
func LoadInspectConfig() Config {
	return resolveConfig(storedSettings(), nil)
}

func resolveConfig(stored settings.Settings, vault *secret.Store) Config {
	name := os.Getenv("BYDLAK_PROVIDER")
	envProvider := name != "" // the env explicitly pinned an adapter
	spec, ok := providerSpecs[name]
	if !ok {
		name = "openai"
		spec = providerSpecs[name]
	}

	// hasKey is presence, not value: a vault hit means the broker can resolve
	// the name at request time, exactly like an exported env var.
	hasKey := func(keyName string) bool {
		return (keyName != LegacyOpenRouterVaultKey && os.Getenv(keyName) != "") || vaultHas(vault, keyName)
	}

	base := os.Getenv(spec.baseEnv)
	if base == "" {
		base = stored.LLMBaseURL
	}
	keyEnv := spec.keyEnv
	defaultModel := spec.defaultModel
	// OpenRouter onboarding path: an OpenRouter key with no explicit OpenAI key
	// routes the OpenAI-compatible adapter at openrouter.ai, whose model ids
	// use slug form.
	if name == "openai" && !hasKey(keyEnv) && (hasKey(openRouterKeyEnv) || hasKey(LegacyOpenRouterVaultKey)) {
		keyEnv = openRouterKeyEnv
		if !hasKey(keyEnv) {
			keyEnv = LegacyOpenRouterVaultKey
		}
		defaultModel = openRouterModel
		if base == "" {
			base = OpenRouterBase
		}
	}
	storedDefaultModel := stored.DefaultModel
	var authMode, oauthIssuer, oauthClientID string
	// Multi-provider selection (ADR-0040): the stored active entry overrides the
	// adapter/endpoint/key/model derived above, UNLESS the environment pinned a
	// provider explicitly (env stays launch-explicit and wins). The entry's own
	// vault key replaces the onboarding key name, so each provider's credential
	// is resolved under its own name. An empty list leaves everything as the
	// single-provider resolution above — the lazy-migration fall-through.
	if act, ok := stored.Active(); ok && !envProvider {
		if s, known := providerSpecs[act.ProviderName]; known {
			name, spec = act.ProviderName, s
			if act.Endpoint != "" {
				base = act.Endpoint
			} else {
				base = s.defaultBase
			}
			if act.KeyVaultName != "" {
				keyEnv = act.KeyVaultName
			} else {
				keyEnv = s.keyEnv
			}
			defaultModel = s.defaultModel
			if act.DefaultModel != "" {
				defaultModel = act.DefaultModel
			}
			authMode = act.AuthMode
			oauthIssuer = act.OAuthIssuer
			oauthClientID = act.OAuthClientID
			// The active entry's model is the stored default; don't also apply
			// the legacy mirror field (it tracks the same value anyway).
			storedDefaultModel = act.DefaultModel
		}
	}
	imageModel := os.Getenv("BYDLAK_IMAGE_MODEL")
	if imageModel == "" && strings.Contains(base, "openrouter.ai") {
		imageModel = openRouterImageModel
	}
	if base == "" {
		base = spec.defaultBase
	}
	catalogQuery := providerCatalogQuery(stored, name, base, spec.defaultBase, envProvider)

	var usageRates map[string]map[string]UsageRate
	if raw := os.Getenv("BYDLAK_USAGE_RATES"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &usageRates); err != nil {
			usageRates = nil
		}
	}
	var oauthVault *gatewayoauth.TokenProvider
	if vault != nil {
		oauthVault = gatewayoauth.NewTokenProvider(vault)
	}
	cfg := Config{
		ContextLimits:     stored.ContextLimits,
		UsageRates:        usageRates,
		ProviderName:      name,
		BaseURL:           base,
		ModelCatalogQuery: catalogQuery,
		AuthMode:          authMode,
		OAuthIssuer:       oauthIssuer,
		OAuthClientID:     oauthClientID,
		KeyEnv:            keyEnv,
		HasLLM:            hasKey(keyEnv),
		Vault:             vault,
		oauthVault:        oauthVault,
		Model:             os.Getenv("BYDLAK_MODEL"),
		DistillModel:      os.Getenv("BYDLAK_DISTILL_MODEL"),
		ImageModel:        imageModel,
		Reasoning:         core.ReasoningLevel(os.Getenv("BYDLAK_REASONING")),
		MCPConfigJSON:     os.Getenv("BYDLAK_MCP_CONFIG"),
		FallbackModels:    splitModels(os.Getenv("BYDLAK_FALLBACK_MODELS")),
	}
	if n, err := strconv.Atoi(os.Getenv("BYDLAK_LLM_RETRIES")); err == nil && n > 0 {
		cfg.RetryAttempts = n
	}
	// Stored default model (the Settings file's default_model, written by the
	// agent's set_model tool or the Settings tab): the durable default
	// underneath the launch-explicit env, same precedence as the endpoint.
	// Honored only with a real key — the fake provider keeps its fixed id.
	if cfg.Model == "" && cfg.HasLLM {
		cfg.Model = storedDefaultModel
	}
	if cfg.Model == "" {
		cfg.Model = "fake"
		if cfg.HasLLM {
			cfg.Model = defaultModel
		}
	}
	// Whole seconds, matching the var's original contract. Zero is fine:
	// control.Serve owns the default, the same callee-defaults-zero convention
	// as engine.New's MaxIterations.
	if sec, err := strconv.Atoi(os.Getenv("BYDLAK_SERVE_DRAIN_TIMEOUT")); err == nil && sec > 0 {
		cfg.ServeDrainTimeout = time.Duration(sec) * time.Second
	}
	return cfg
}

// splitModels parses a comma-separated model list (BYDLAK_FALLBACK_MODELS) into
// a trimmed, empty-dropped slice, so a trailing comma or stray spaces never
// produce a phantom "" model id the provider would reject.
func splitModels(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	for _, m := range strings.Split(s, ",") {
		if m = strings.TrimSpace(m); m != "" {
			out = append(out, m)
		}
	}
	return out
}

// storedSettings reads the host preference file (the Settings tab's durable
// knobs). Any failure is an empty preference set — config resolution must
// never die on a corrupt optional file.
func storedSettings() settings.Settings {
	dir := AgentConfigDir()
	if dir == "" {
		return settings.Settings{}
	}
	st, err := settings.Open(filepath.Join(dir, "settings.json"))
	if err != nil {
		return settings.Settings{}
	}
	return st.Get()
}

// openVault opens the managed-secret vault under the agent config dir. This is
// the same store the web door's Settings tab edits — opened once here and
// shared, so a key saved in the UI is resolvable by the very next request.
// Nil (env-only) when there is no config dir or the vault cannot open.
func openVault() *secret.Store {
	dir := AgentConfigDir()
	if dir == "" {
		return nil
	}
	v, err := secret.Open(filepath.Join(dir, "secrets"))
	if err != nil {
		return nil
	}
	return v
}

// vaultHas reports whether the vault holds an entry by name — presence only,
// the value stays sealed until the broker resolves it at a boundary.
func vaultHas(v *secret.Store, name string) bool {
	if v == nil {
		return false
	}
	for _, e := range v.List() {
		if e.Name == name {
			return true
		}
	}
	return false
}

// keyProvider is the request-time resolution chain for the host's own
// credential: the environment first (launch-explicit), then the vault (the
// Settings tab's stored key).
func (c Config) keyProvider() ports.SecretProvider {
	var vaultProvider ports.SecretProvider
	if c.oauthVault != nil {
		vaultProvider = c.oauthVault
	} else if c.Vault != nil {
		vaultProvider = gatewayoauth.NewTokenProvider(c.Vault)
	}
	if c.KeyEnv == LegacyOpenRouterVaultKey {
		if vaultProvider != nil {
			return vaultProvider
		}
		return secret.Chain{}
	}
	if vaultProvider != nil {
		return secret.Chain{secret.EnvProvider{}, vaultProvider}
	}
	return secret.EnvProvider{}
}

func providerCatalogQuery(stored settings.Settings, name, base, defaultBase string, envPinned bool) string {
	matches := func(p settings.ProviderEntry) bool {
		endpoint := p.Endpoint
		if endpoint == "" {
			endpoint = defaultBase
		}
		return p.ProviderName == name && strings.TrimRight(endpoint, "/") == strings.TrimRight(base, "/")
	}
	if active, ok := stored.Active(); ok && matches(active) {
		return active.ModelCatalogQuery
	}
	if envPinned {
		for _, p := range stored.Providers {
			if matches(p) {
				return p.ModelCatalogQuery
			}
		}
	}
	return ""
}

// ModelsURL is the provider's model-catalog endpoint, derived from the base
// URL the same way the chat endpoint is. OpenRouter and OpenAI-compatible
// bases serve the listing at {base}/models. Empty when no LLM is configured
// (the fake has no catalog), which leaves the UI's picker with just the
// current model.
func (c Config) ModelsURL() string {
	if !c.HasLLM || c.BaseURL == "" {
		return ""
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return ""
	}
	query, err := url.ParseQuery(strings.TrimPrefix(c.ModelCatalogQuery, "?"))
	if err != nil {
		return ""
	}
	baseQuery := u.Query()
	for key, values := range query {
		baseQuery[key] = values
	}
	u = u.JoinPath("models")
	u.RawQuery = baseQuery.Encode()
	u.Fragment = ""
	return u.String()
}

// catalogDecorate returns the request decorator that attaches the active
// provider's credential to a model-catalog request, through the same broker
// (and host-allowlist) the chat path uses. Nil when no LLM is configured.
// OpenRouter's /models is public so the header is harmless there; providers
// whose /models returns 401 to an anonymous GET (e.g. api.saygm.com) need it.
func (c Config) catalogDecorate() modelcatalog.Decorate {
	if !c.HasLLM || c.BaseURL == "" {
		return nil
	}
	spec, ok := providerSpecs[c.ProviderName]
	if !ok {
		spec = providerSpecs["openai"]
	}
	host := ""
	if u, err := url.Parse(c.BaseURL); err == nil {
		host = u.Hostname()
	}
	ref := core.SecretRef{Name: c.KeyEnv}
	broker := secret.NewBroker(c.keyProvider(), secret.Binding{
		Ref:    ref,
		Hosts:  []string{host},
		Inject: spec.inject,
	})
	return func(ctx context.Context, req *http.Request) error {
		return broker.Apply(ctx, ref, req)
	}
}

// ModelCatalog fetches the provider's live model listing with the active
// provider's credential attached. It is the one authenticated catalog read
// shared by the gateway's /api/models proxy and the agent's list_models /
// set_model tools. Returns nil (no error) when no LLM is configured.
func (c Config) ModelCatalog(ctx context.Context) ([]modelcatalog.Model, error) {
	u := c.ModelsURL()
	if u == "" {
		return nil, nil
	}
	endpoint := modelcatalog.EndpointID(c.BaseURL)
	list, err := modelcatalog.FetchAuth(ctx, u, c.catalogDecorate())
	return modelcatalog.Resolve(list, endpoint, c.Model, c.ContextLimits[endpoint]), err
}

// NewProvider builds the configured LLM adapter. Without a key it returns the
// deterministic fake — for every provider, not just the default — so a keyless
// host always degrades to the same offline mode instead of failing at the
// first authorize.
func (c Config) NewProvider() ports.LLMProvider {
	if !c.HasLLM {
		return fake.Provider{}
	}
	spec, ok := providerSpecs[c.ProviderName]
	if !ok {
		// A hand-built Config with an unrecognized name gets the same
		// normalization LoadConfig applies, instead of a nil-func panic.
		spec = providerSpecs["openai"]
	}
	host := ""
	if u, err := url.Parse(c.BaseURL); err == nil {
		host = u.Hostname()
	}
	ref := core.SecretRef{Name: c.KeyEnv}
	broker := secret.NewBroker(c.keyProvider(), secret.Binding{
		Ref:    ref,
		Hosts:  []string{host},
		Inject: spec.inject,
	})
	return spec.build(c, broker, ref)
}

// WarnIfNoLLM explains how to connect a real model when no credentials are configured.
func (c Config) WarnIfNoLLM(w io.Writer) {
	if c.HasLLM {
		return
	}
	_, _ = fmt.Fprintln(w, "Bydlak is in demo mode. To connect a model, open Settings → Providers in the browser or set your provider’s environment variables before starting Bydlak.")
	_, _ = fmt.Fprintln(w, "Getting started: https://github.com/bydlak-ai/bydlak#get-started")
}
