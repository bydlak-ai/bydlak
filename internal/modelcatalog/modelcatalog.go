// Package modelcatalog fetches the provider's live model catalog — the
// OpenAI-compatible {base}/models listing OpenRouter and the OpenAI API both
// serve. It is the one definition of "which models exist here", shared by
// every surface that offers a model choice: the gateway's /api/models proxy
// (the web composer's picker) and the agent's own list_models/set_model
// tools, so the user and the agent see the same catalog.
package modelcatalog

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Model is one selectable model from the provider's catalog: the id (the
// exact string the provider accepts and set_model takes), a friendly display
// name, and the context window. JSON tags match the gateway's /api/models
// response shape, which the web picker renders directly.
type Model struct {
	Endpoint      string `json:"endpoint"`
	ContextSource string `json:"context_source"`
	ID            string `json:"id"`
	Name          string `json:"name,omitempty"`
	ContextLength int    `json:"context_length,omitempty"`
}

// EndpointID keeps private deployment paths and URL credentials out of displays.
func EndpointID(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return ""
	}
	origin := strings.ToLower(u.Scheme + "://" + u.Host)
	u.User = nil
	u.Fragment = ""
	suffix := strings.TrimRight(u.EscapedPath(), "/")
	if u.RawQuery != "" {
		suffix += "?" + u.RawQuery
	}
	if suffix == "" {
		return origin
	}
	digest := sha256.Sum256([]byte(suffix))
	return fmt.Sprintf("%s#%x", origin, digest[:12])
}

// Resolve annotates the live catalog and retains the explicitly selected model
// even if a compatible deployment doesn't advertise it.
func Resolve(models []Model, endpoint, selected string, overrides map[string]int) []Model {
	found := false
	for _, m := range models {
		found = found || m.ID == selected
	}
	if !found && selected != "" {
		models = append(models, Model{ID: selected})
	}
	for i := range models {
		m := &models[i]
		m.Endpoint = endpoint
		switch {
		case endpoint != "" && overrides[m.ID] > 0:
			m.ContextLength, m.ContextSource = overrides[m.ID], "configured"
		case m.ContextLength > 0:
			m.ContextSource = "reported"
		default:
			m.ContextLength, m.ContextSource = 0, "unknown"
		}
	}
	return models
}

// client bounds the catalog fetch so a slow provider can't wedge a caller;
// the listing is a small JSON blob, so the timeout is generous.
var client = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Decorate mutates the outbound catalog request before it is sent — the seam
// for attaching the provider's credential at the trusted boundary (the broker
// resolves the key here, never the caller). Nil means an unauthenticated GET,
// which is all OpenRouter's public /models needs.
type Decorate func(ctx context.Context, req *http.Request) error

// Fetch reads an OpenAI-compatible /models listing (the shape OpenRouter and
// the OpenAI API both return: {"data":[{id,name,...}]}) with no auth header —
// sufficient for OpenRouter's public endpoint. Providers whose /models
// requires the key (e.g. api.saygm.com) need FetchAuth.
func Fetch(ctx context.Context, url string) ([]Model, error) {
	return FetchAuth(ctx, url, nil)
}

// FetchAuth is Fetch with an optional request decorator, so a provider whose
// /models endpoint demands the API key (returning 401 to an anonymous GET)
// has the credential attached at the boundary. A nil decorate is identical to
// Fetch.
func FetchAuth(ctx context.Context, url string, decorate Decorate) ([]Model, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if decorate != nil {
		if err := decorate(ctx, req); err != nil {
			return nil, err
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("models catalog: %s", resp.Status)
	}
	var body struct {
		Data   []Model `json:"data"`
		Models []struct {
			Slug          string `json:"slug"`
			DisplayName   string `json:"display_name"`
			ContextWindow int    `json:"context_window"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	if body.Data != nil {
		return body.Data, nil
	}
	models := make([]Model, 0, len(body.Models))
	for _, m := range body.Models {
		if m.Slug != "" {
			models = append(models, Model{ID: m.Slug, Name: m.DisplayName, ContextLength: m.ContextWindow})
		}
	}
	return models, nil
}
