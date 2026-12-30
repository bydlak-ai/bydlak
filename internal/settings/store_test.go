package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openTmp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

// reopen reloads the same path into a fresh store, proving the change reached
// disk (not just the in-memory cache).
func reopen(t *testing.T, s *Store) *Store {
	t.Helper()
	got, err := Open(s.path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	return got
}

func TestAddProviderFirstBecomesActiveAndMirrors(t *testing.T) {
	s := openTmp(t)
	p := ProviderEntry{ID: "or", Label: "OpenRouter", ProviderName: "openai", Endpoint: "https://openrouter.ai/api/v1", KeyVaultName: "LLM_KEY_or", DefaultModel: "anthropic/claude-opus-4.8"}
	if err := s.AddProvider(p); err != nil {
		t.Fatalf("AddProvider: %v", err)
	}
	v := reopen(t, s).Get()
	if len(v.Providers) != 1 {
		t.Fatalf("want 1 provider, got %d", len(v.Providers))
	}
	if v.ActiveProviderID != "or" {
		t.Errorf("first add should become active, got %q", v.ActiveProviderID)
	}
	// Downgrade mirror points at the active entry.
	if v.LLMBaseURL != p.Endpoint || v.DefaultModel != p.DefaultModel {
		t.Errorf("mirror not set: base=%q model=%q", v.LLMBaseURL, v.DefaultModel)
	}
	act, ok := v.Active()
	if !ok || act.ID != "or" {
		t.Errorf("Active() = %+v, %v", act, ok)
	}
}

func TestSelectAmongMultipleUpdatesMirror(t *testing.T) {
	s := openTmp(t)
	must(t, s.AddProvider(ProviderEntry{ID: "or", ProviderName: "openai", Endpoint: "https://openrouter.ai/api/v1", DefaultModel: "m-or"}))
	must(t, s.AddProvider(ProviderEntry{ID: "gm", ProviderName: "openai", Endpoint: "https://api.saygm.com/v1", DefaultModel: "m-gm"}))
	// First add stays active; second add must not steal it.
	if got := s.Get().ActiveProviderID; got != "or" {
		t.Fatalf("active after second add = %q, want or", got)
	}
	must(t, s.SetActiveProvider("gm"))
	v := reopen(t, s).Get()
	if v.ActiveProviderID != "gm" {
		t.Fatalf("active = %q, want gm", v.ActiveProviderID)
	}
	if v.LLMBaseURL != "https://api.saygm.com/v1" || v.DefaultModel != "m-gm" {
		t.Errorf("mirror not following active: base=%q model=%q", v.LLMBaseURL, v.DefaultModel)
	}
	if err := s.SetActiveProvider("nope"); err == nil {
		t.Error("SetActiveProvider on unknown id should error")
	}
}

func TestUpdateProviderPreservesKeyAndOrder(t *testing.T) {
	s := openTmp(t)
	must(t, s.AddProvider(ProviderEntry{
		ID:            "a",
		ProviderName:  "openai",
		KeyVaultName:  "LLM_KEY_a",
		Endpoint:      "https://a",
		AuthMode:      "oauth",
		OAuthIssuer:   "https://auth.bydlak.dev/realms/llm-gateway",
		OAuthClientID: "llm-gateway-cli",
	}))
	must(t, s.AddProvider(ProviderEntry{ID: "b", ProviderName: "google", KeyVaultName: "LLM_KEY_b", Endpoint: "https://b"}))
	// Edit "a" without supplying a key — the existing vault binding and OAuth metadata must survive.
	must(t, s.UpdateProvider(ProviderEntry{ID: "a", ProviderName: "openai", Endpoint: "https://a2", Label: "A2"}))
	v := reopen(t, s).Get()
	if len(v.Providers) != 2 || v.Providers[0].ID != "a" || v.Providers[1].ID != "b" {
		t.Fatalf("order not preserved: %+v", v.Providers)
	}
	if v.Providers[0].KeyVaultName != "LLM_KEY_a" {
		t.Errorf("key binding orphaned: %q", v.Providers[0].KeyVaultName)
	}
	if v.Providers[0].AuthMode != "oauth" || v.Providers[0].OAuthIssuer == "" || v.Providers[0].OAuthClientID != "llm-gateway-cli" {
		t.Errorf("oauth metadata lost on edit: %+v", v.Providers[0])
	}
	if v.Providers[0].Endpoint != "https://a2" || v.Providers[0].Label != "A2" {
		t.Errorf("edit not applied: %+v", v.Providers[0])
	}
	// Transitioning to a static API key clears OAuth metadata.
	must(t, s.UpdateProvider(ProviderEntry{ID: "a", ProviderName: "openai", Endpoint: "https://a2", Label: "A2", AuthMode: "api_key"}))
	v = reopen(t, s).Get()
	if v.Providers[0].AuthMode != "" || v.Providers[0].OAuthIssuer != "" || v.Providers[0].OAuthClientID != "" {
		t.Errorf("oauth metadata not cleared on api_key transition: %+v", v.Providers[0])
	}
	if err := s.UpdateProvider(ProviderEntry{ID: "ghost"}); err == nil {
		t.Error("UpdateProvider on unknown id should error")
	}
}

func TestTwoStoreInstancesDoNotClobber(t *testing.T) {
	path := t.TempDir() + "/settings.json"
	a, err := Open(path)
	if err != nil {
		t.Fatalf("open a: %v", err)
	}
	b, err := Open(path)
	if err != nil {
		t.Fatalf("open b: %v", err)
	}
	must(t, a.AddProvider(ProviderEntry{ID: "cloud", ProviderName: "openai", Endpoint: "https://llm.bydlak.dev/v1", AuthMode: "oauth"}))
	must(t, b.SetDefaultModel("claude-sonnet"))
	v := reopen(t, a).Get()
	if len(v.Providers) != 1 || v.Providers[0].ID != "cloud" || v.DefaultModel != "claude-sonnet" {
		t.Fatalf("concurrent store update lost data: %+v", v)
	}
}

func TestRemoveActiveReassignsAndMirrors(t *testing.T) {
	s := openTmp(t)
	must(t, s.AddProvider(ProviderEntry{ID: "a", ProviderName: "openai", Endpoint: "https://a", DefaultModel: "ma"}))
	must(t, s.AddProvider(ProviderEntry{ID: "b", ProviderName: "openai", Endpoint: "https://b", DefaultModel: "mb"}))
	must(t, s.SetActiveProvider("a"))
	must(t, s.RemoveProvider("a"))
	v := reopen(t, s).Get()
	if len(v.Providers) != 1 || v.Providers[0].ID != "b" {
		t.Fatalf("remove failed: %+v", v.Providers)
	}
	if v.ActiveProviderID != "b" {
		t.Errorf("active should reassign to b, got %q", v.ActiveProviderID)
	}
	if v.LLMBaseURL != "https://b" || v.DefaultModel != "mb" {
		t.Errorf("mirror not updated after remove: base=%q model=%q", v.LLMBaseURL, v.DefaultModel)
	}
	// Remove the last entry: no active, mirror left as-is (harmless legacy value).
	must(t, s.RemoveProvider("b"))
	v = reopen(t, s).Get()
	if len(v.Providers) != 0 || v.ActiveProviderID != "" {
		t.Errorf("expected empty providers and no active, got %+v / %q", v.Providers, v.ActiveProviderID)
	}
	if _, ok := v.Active(); ok {
		t.Error("Active() should be false with no providers")
	}
	if err := s.RemoveProvider("ghost"); err == nil {
		t.Error("RemoveProvider on unknown id should error")
	}
}

func TestActiveFallsBackToFirstOnStaleID(t *testing.T) {
	v := Settings{
		Providers:        []ProviderEntry{{ID: "x"}, {ID: "y"}},
		ActiveProviderID: "gone",
	}
	act, ok := v.Active()
	if !ok || act.ID != "x" {
		t.Errorf("stale active id should fall back to first, got %+v %v", act, ok)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestCodeIntelDefaultsAndRoundTrip(t *testing.T) {
	s := openTmp(t)
	ci := s.Get().CodeIntel
	if !ci.IndexingEnabled() || ci.AllFolders || !ci.AutoAssistEnabled() {
		t.Fatalf("defaults: enabled=%v all=%v assist=%v", ci.IndexingEnabled(), ci.AllFolders, ci.AutoAssistEnabled())
	}
	off, on := false, true
	v := s.Get()
	v.CodeIntel.Enabled = &off
	v.CodeIntel.AllFolders = true
	v.CodeIntel.AutoAssist = &off
	must(t, s.Set(v))
	must(t, s.SetCodeIntelFolder("/work/a/", &on))
	must(t, s.SetCodeIntelFolder("/work/b", &off))

	got := reopen(t, s).Get().CodeIntel
	if got.IndexingEnabled() || !got.AllFolders || got.AutoAssistEnabled() {
		t.Fatalf("switches lost: %+v", got)
	}
	if on, set := got.Folder("/work/a"); !set || !on {
		t.Fatalf("folder a = %v,%v", on, set)
	}
	if on, set := got.Folder("/work/b"); !set || on {
		t.Fatalf("folder b = %v,%v", on, set)
	}
	if _, set := got.Folder("/work/c"); set {
		t.Fatal("folder c should be unset")
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "/work/a") {
		t.Fatalf("settings file lists a folder path: %s", raw)
	}

	must(t, s.SetCodeIntelFolder("/work/a", nil))
	must(t, s.SetCodeIntelFolder("/work/b", nil))
	if f := reopen(t, s).Get().CodeIntel.Folders; f != nil {
		t.Fatalf("cleared folders = %v", f)
	}
}

func TestCodeIntelOldFileLoadsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"juice":"calm","default_model":"m"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ci := s.Get().CodeIntel
	if !ci.IndexingEnabled() || ci.AllFolders || !ci.AutoAssistEnabled() || ci.Folders != nil {
		t.Fatalf("old file defaults: %+v", ci)
	}
	// A save without code-intel changes does not write the section.
	must(t, s.SetDefaultModel("n"))
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "code_intel") {
		t.Fatalf("empty code_intel written: %s", raw)
	}
}
