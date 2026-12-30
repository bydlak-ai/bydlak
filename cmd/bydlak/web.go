package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/bydlak-ai/bydlak/internal/agent/pi"
	"github.com/bydlak-ai/bydlak/internal/codeintel"
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/gateway"
	"github.com/bydlak-ai/bydlak/internal/gatewayoauth"
	"github.com/bydlak-ai/bydlak/internal/piwire"
	"github.com/bydlak-ai/bydlak/internal/plan"
	"github.com/bydlak-ai/bydlak/internal/secret"
	"github.com/bydlak-ai/bydlak/internal/settings"
	"github.com/bydlak-ai/bydlak/internal/tool/codingspec"
	"github.com/bydlak-ai/bydlak/web"
)

func webCheckEvidence(root string) func(context.Context) gateway.CheckEvidence {
	return func(ctx context.Context) gateway.CheckEvidence {
		return gateway.CheckEvidence(readCheckEvidence(ctx, root))
	}
}

func webWorkspaceRoot(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err == nil {
		if root := strings.TrimSuffix(string(out), "\n"); filepath.IsAbs(root) {
			return root
		}
	}
	return dir
}

// runWeb is the browser door: one assembled host serving the control seam
// over WebSocket plus the embedded UI, at addr. Like -serve it is a
// long-lived body for the agent, so it carries the clock — the plan scheduler
// fires deferred tasks, standing obligations, and callbacks here.
func runWeb(cfg piwire.Config, dbPath, addr, dist string, approve bool) error {
	ln, boundAddr, err := listenWeb(addr)
	if err != nil {
		return fmt.Errorf("web listen: %w", err)
	}
	defer func() { _ = ln.Close() }()
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	root := webWorkspaceRoot(cwd)
	if root != cwd {
		// Relative file references, resumed chats and the layout must agree on one root.
		if dist != "" && !filepath.IsAbs(dist) {
			dist = filepath.Join(cwd, dist)
		}
		if dbPath != piwire.DefaultDBPath() && dbPath != ":memory:" && !filepath.IsAbs(dbPath) {
			dbPath = filepath.Join(cwd, dbPath)
		}
		if err := os.Chdir(root); err != nil {
			return err
		}
		cwd = root
	}
	host, store, cleanup, err := assemble(cfg, dbPath, approve, false)
	if err != nil {
		return err
	}
	defer cleanup()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	primary := true
	if cwd != "" {
		release, lockErr := lockDir(cwd)
		if lockErr != nil {
			primary = false
			fmt.Fprintf(os.Stderr, "bydlak: directory lock unavailable (%v); scheduler and outbox disabled\n", lockErr)
		} else {
			defer release()
		}
	}

	var missions *plan.MissionService
	if primary {
		if cwd != "" {
			missions, err = plan.NewMissionService(store, cwd, !approve && os.Getenv("BYDLAK_MISSIONS") == "1", piwire.MissionDrafter(cfg))
			if err != nil {
				return fmt.Errorf("mission workspace: %w", err)
			}
			missionCtx, cancelMissions := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() {
				defer close(done)
				missions.Run(missionCtx, piwire.NewLogger())
			}()
			defer func() { cancelMissions(); <-done }()
		}
		// Retire runs a previous instance left active when it died: a delegated
		// child or scheduler wake that never reached its end-of-turn defer would
		// otherwise spin forever in the activity feed. Holding the directory lock
		// means that instance is gone, so any still-active run is an orphan.
		if n, err := host.ReclaimOrphanedRuns(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "bydlak: reclaim orphaned runs: %v\n", err)
		} else if n > 0 {
			fmt.Fprintf(os.Stderr, "bydlak: retired %d orphaned run(s) from a previous session\n", n)
		}
		if stopSched := host.StartPlanScheduler(); stopSched != nil {
			defer stopSched()
		}
	}

	// Graceful self-restart: bydlak is safe to rebuild in place while it runs.
	// The watcher stats this process's own executable; when the file on disk
	// is replaced — `bydlak upgrade`, the dev loop, or the agent editing its
	// own source and running `go build` — it re-execs the new binary at the
	// next idle turn boundary, never mid-turn. Always on: it costs one stat
	// per poll and does nothing until the binary actually changes. The
	// watcher re-execs this same process in place, so it shares the signal
	// ctx and stops with it.
	//
	// BYDLAK_EXE advertises the watched path to every child process (tool
	// shells inherit this environment), so `bydlak upgrade` run from inside an
	// agent turn replaces the server that spawned it — not whichever bydlak
	// happens to be first on PATH. Set on our own environment rather than
	// per-child: it is not a secret, and the re-exec passes os.Environ()
	// through, so the value stays correct across swaps.
	if exe, err := os.Executable(); err == nil {
		_ = os.Setenv("BYDLAK_EXE", exe)
	}
	go host.Engine.WatchRestart(ctx, engine.RestartConfig{
		Logf: func(f string, a ...any) { fmt.Fprintf(os.Stderr, "bydlak "+f+"\n", a...) },
	})

	// The managed-secret vault behind the Settings tab — the same instance
	// LoadConfig opened for the provider's key chain, so a key saved here is
	// resolvable by the very next LLM request. Having it wires the bash
	// toolset's env injection (codingspec.SetEnvSource) so opted-in secrets
	// reach tool subprocesses without ever entering this process's own
	// environment, and the fetch tool's broker (SetSecretApplier) so
	// host-allowlisted secrets attach to outbound HTTPS without the agent
	// ever holding the value. A missing vault is non-fatal — the web door
	// still serves, just without the secrets surface.
	secrets := cfg.Vault
	if secrets == nil {
		fmt.Fprintf(os.Stderr, "bydlak: secret vault unavailable — secrets settings disabled\n")
	} else {
		vault := secrets
		codingspec.SetEnvSource(vault.EnvValues)
		codingspec.SetSecretApplier(func(ctx context.Context, name string, req *http.Request) error {
			// Bindings are rebuilt per call so a secret added in the
			// Settings tab mid-session is attachable immediately.
			br := secret.NewBroker(vault, vault.Bindings()...)
			return br.Apply(ctx, core.SecretRef{Name: name}, req)
		})
	}

	// Jobs are keyed by workspace root (= this process's cwd, same as the
	// toolset); the ✕ on a running job in the UI lands here. cwd was resolved
	// above when taking the directory lock.
	skills := make([]gateway.SkillInfo, 0, len(host.Skills))
	for _, skill := range host.Skills {
		skills = append(skills, gateway.SkillInfo{
			Name: skill.Name, Description: skill.Description,
			Scope: string(skill.Scope), ManualOnly: skill.DisableModelInvocation,
		})
	}
	slices.SortFunc(skills, func(a, b gateway.SkillInfo) int { return strings.Compare(a.Name, b.Name) })
	gw := &gateway.Server{
		Skills:       skills,
		Missions:     missions,
		Engine:       host.Engine,
		Store:        store,
		NewSessionID: piwire.NewSessionID,
		Drain:        cfg.ServeDrainTimeout,
		Model:        cfg.Model,
		ModelCatalog: host.ModelCatalog,
		Commands:     func() []gateway.CommandInfo { return slashCommands(cwd) },
		// The surface panels (show's canvases, code, docs) read workspace
		// files back through the gateway, rooted where the tools run.
		Root:          cwd,
		Version:       buildVersion(),
		CheckEvidence: webCheckEvidence(cwd),
		KillJob: func(id string) error {
			_, err := codingspec.KillJob(cwd, id)
			return err
		},
		// The terminal tab's tail poll: a job derived from the same on-disk
		// dirs the tools use, mapped to the gateway's snapshot shape.
		FindJob: func(id string) (gateway.JobSnapshot, error) {
			j, err := codingspec.FindJob(cwd, id)
			if err != nil {
				return gateway.JobSnapshot{}, err
			}
			return gateway.JobSnapshot{
				ID:          j.ID,
				Command:     j.Meta.Command,
				Cwd:         j.Meta.Cwd,
				Status:      string(j.Status),
				ExitCode:    j.ExitCode,
				JournalPath: j.JournalPath(),
			}, nil
		},
		// The composer's mic button: capture + transcribe from this machine's
		// own microphone, on-device.
		Voice: &hostVoice{},
		// Cloud audio (OpenRouter bases only): the mic's cross-platform
		// fallback + voice-memo transcription, and spoken responses.
		Transcribe: host.Transcriber(cfg),
		Speak:      host.Speaker(cfg),
		// The Settings tab's secrets CRUD. nil when the vault failed to open.
		Secrets: secretAdmin(secrets),
		// The Settings tab's agent knobs (subagent model). nil when the
		// preference file was unavailable at assembly.
		HostSettings: settingsAdmin(host.Settings),
		// The Settings tab's provider panel (endpoint, key, credits).
		LLM: llmAdmin(cfg, host, secrets),
	}
	// The index chip and panel (KTD20). A build without the engine injects
	// nothing, so the routes 404 and the UI hides the chip.
	if ok, _ := codeintel.Available(); ok && host.CodeIntel != nil {
		gw.IndexHandlers(host.CodeIntel, cwd, codingspec.AgentIgnoreCheck(cwd))
	}
	if dist != "" {
		// Override the embedded bundle with a directory (UI development).
		gw.Dist = os.DirFS(dist)
	} else if sub, err := fs.Sub(web.Dist, "dist"); err == nil {
		gw.Dist = sub
	}

	// The browser door on the outbox: scheduled firings and finished
	// background work reach open tabs as ambient notices. Primary-only: a
	// second instance must not claim and re-deliver the same outbox messages.
	if primary {
		go gw.DeliverOutbox(ctx)
	}

	// BaseContext ties every request — including hijacked WebSocket seam
	// connections, which Shutdown cannot reach — to the signal context, so a
	// SIGINT cancels in-flight control.Serve loops instead of orphaning them.
	srv := &http.Server{
		Handler:     loopbackHost(gw.Handler()),
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	fmt.Fprintf(os.Stderr, "http://%s\n", boundAddr)
	cfg.WarnIfNoLLM(os.Stderr)

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), cfg.ServeDrainTimeout)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func loopbackHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		ip := net.ParseIP(strings.Trim(host, "[]"))
		if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "loopback host required", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// lockDir ensures only one scheduler and outbox worker run per workspace.
func lockDir(dir string) (func(), error) {
	if err := os.MkdirAll(filepath.Join(dir, ".bydlak"), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, ".bydlak", "agent.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock workspace: %w", err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

// secretAdmin adapts the vault to the gateway's SecretStore seam, returning a
// genuinely nil interface (not an interface wrapping a nil pointer) when no
// vault opened, so the gateway's nil check disables the routes cleanly.
func secretAdmin(s *secret.Store) gateway.SecretStore {
	if s == nil {
		return nil
	}
	return s
}

// settingsAdmin does the same nil-interface dance for the host preference
// file behind the Settings tab's agent knobs.
func settingsAdmin(s *settings.Store) gateway.SettingsStore {
	if s == nil {
		return nil
	}
	return s
}

// llmKeyName is the vault entry the single-provider panel's key saves under —
// the original storage name, preserved for existing installations. The
// multi-provider panel (ADR-0040) instead keys each provider under
// providerKeyName(id) so several credentials coexist.
const llmKeyName = piwire.LegacyOpenRouterVaultKey

// providerKeyName is the vault entry name for a configured provider's key: one
// per provider id, so multiple providers' credentials coexist (ADR-0040).
func providerKeyName(id string) string { return "LLM_KEY_" + id }

// newProviderID mints a short opaque id for a new provider entry.
func newProviderID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// vaultHasName reports whether the vault holds an entry by name (presence only).
func vaultHasName(vault *secret.Store, name string) bool {
	if name == "" {
		return false
	}
	for _, e := range vault.List() {
		if e.Name == name {
			return true
		}
	}
	return false
}

// llmAdmin wires the Settings tab's provider panel: read the effective
// endpoint/key state, persist changes (endpoint into the preference file,
// key into the vault), and apply them by scheduling a graceful self-restart —
// the new provider is rebuilt by LoadConfig's one assembly path at the next
// idle turn instead of hot-swapping half the host's organs. nil (routes
// disabled) when either backing store is unavailable.
func llmAdmin(cfg piwire.Config, host *piwire.Host, vault *secret.Store) *gateway.LLMAdmin {
	if host.Settings == nil || vault == nil {
		return nil
	}
	// effectiveEndpoint is where a saved key will be sent: the stored
	// endpoint when the user set one, else the boot-resolved base — except a
	// keyless default host, which LoadConfig onboards onto OpenRouter once a
	// key lands, so that is what the panel shows and binds to.
	effectiveEndpoint := func() string {
		if s := host.Settings.Get().LLMBaseURL; s != "" {
			return s
		}
		if !cfg.HasLLM && cfg.ProviderName == "openai" {
			return piwire.OpenRouterBase
		}
		return cfg.BaseURL
	}
	// keySet reads live (env or vault) rather than the boot snapshot, so the
	// panel reflects a just-saved key during the restart window.
	keySet := func() bool {
		if cfg.HasLLM {
			return true
		}
		for _, e := range vault.List() {
			if e.Name == llmKeyName {
				return true
			}
		}
		return false
	}
	credits := cfg.CreditsFetcher()
	// providerKeySet reports whether a stored provider entry has a resolvable
	// key (env or vault) under its own vault name.
	providerKeySet := func(p settings.ProviderEntry) bool {
		return (p.KeyVaultName != llmKeyName && os.Getenv(p.KeyVaultName) != "") || vaultHasName(vault, p.KeyVaultName)
	}
	// legacySyntheticID is the stable id of the one synthesized provider row
	// shown to a host that has never adopted the multi-provider shape (no
	// settings.Providers). It lets the panel render the current single-provider
	// config AS a one-row list (ADR-0040 Option A) so there is exactly one
	// panel and a clear path to add a second provider — instead of a dead-end
	// legacy form. The first mutation seeds the real list from this row.
	const legacySyntheticID = "default"
	// syntheticEntry materializes the boot-resolved single-provider config as a
	// ProviderEntry, so a legacy/unconfigured host presents one editable row.
	syntheticEntry := func() settings.ProviderEntry {
		return settings.ProviderEntry{
			ID:                legacySyntheticID,
			Label:             cfg.ProviderName,
			ProviderName:      cfg.ProviderName,
			Endpoint:          effectiveEndpoint(),
			ModelCatalogQuery: cfg.ModelCatalogQuery,
			KeyVaultName:      llmKeyName,
			DefaultModel:      host.Settings.Get().DefaultModel,
		}
	}
	// providerViews renders the stored providers for the panel. When none are
	// stored it synthesizes a single row from the boot config (Option A), so the
	// list is never empty for a configured-or-onboarding host and the
	// single-provider case is just "a list of length 1".
	providerViews := func(st settings.Settings) ([]gateway.ProviderView, string, string) {
		entries := st.Providers
		var synthActive string
		if len(entries) == 0 {
			e := syntheticEntry()
			entries = []settings.ProviderEntry{e}
			synthActive = e.ID
		}
		var views []gateway.ProviderView
		for _, p := range entries {
			label := p.Label
			if label == "" {
				label = p.ProviderName
			}
			keySet := providerKeySet(p)
			if p.ID == legacySyntheticID {
				keySet = keySet || cfg.HasLLM // honor env/onboarding key under llmKeyName
			}
			views = append(views, gateway.ProviderView{
				ID: p.ID, Label: label, ProviderName: p.ProviderName,
				Endpoint: p.Endpoint, ModelCatalogQuery: p.ModelCatalogQuery, KeySet: keySet,
				AuthMode: p.AuthMode, OAuthIssuer: p.OAuthIssuer, OAuthClientID: p.OAuthClientID,
			})
		}
		activeID, activeLabel := st.ActiveProviderID, ""
		if act, ok := st.Active(); ok {
			activeID = act.ID
			if activeLabel = act.Label; activeLabel == "" {
				activeLabel = act.ProviderName
			}
		} else if synthActive != "" {
			activeID, activeLabel = synthActive, views[0].Label
		}
		return views, activeID, activeLabel
	}
	// seedFromSynthetic persists the synthesized legacy row as the first real
	// providers[] entry the first time a mutation arrives on a host that still
	// has an empty list, so editing/activating/removing the "default" row, or
	// adding a second provider, transitions cleanly into multi-provider mode
	// without losing the current configuration.
	seedFromSynthetic := func() error {
		if len(host.Settings.Get().Providers) > 0 {
			return nil
		}
		return host.Settings.AddProvider(syntheticEntry())
	}
	admin := &gateway.LLMAdmin{
		Info: func() gateway.LLMInfo {
			st := host.Settings.Get()
			views, activeID, activeLabel := providerViews(st)
			return gateway.LLMInfo{
				Endpoint:   effectiveEndpoint(),
				Provider:   cfg.ProviderName,
				Model:      cfg.Model,
				KeySet:     keySet(),
				OpenRouter: credits != nil,
				// True while a saved change waits out a busy agent; the
				// gateway stamps BootID itself.
				RestartPending:   host.Engine.RestartPending(),
				Providers:        views,
				ActiveProviderID: activeID,
				ActiveLabel:      activeLabel,
			}
		},
		SetEndpoint: func(u string) error {
			cur := host.Settings.Get()
			cur.LLMBaseURL = u
			return host.Settings.Set(cur)
		},
		SetKey: func(v string) error {
			hostName := ""
			if u, err := url.Parse(effectiveEndpoint()); err == nil {
				hostName = u.Hostname()
			}
			return vault.Set(secret.Entry{
				Name:  llmKeyName,
				Label: "LLM API key (Settings → Model Provider)",
				Hosts: []string{hostName},
			}, v)
		},
		Apply: func() { host.Engine.RequestRestart() },
	}
	// setProviderKey stores a provider entry's key under its own vault name,
	// bound to the entry's endpoint host (anti-exfiltration). Empty endpoint
	// binds to no host (the broker default-denies until resolved).
	setProviderKey := func(keyName, endpoint, value string) error {
		hostName := ""
		if u, err := url.Parse(endpoint); err == nil {
			hostName = u.Hostname()
		}
		return vault.Set(secret.Entry{
			Name:  keyName,
			Label: "LLM API key (Settings → Model Provider)",
			Hosts: []string{hostName},
		}, value)
	}
	admin.AddProvider = func(in gateway.ProviderInput) error {
		// Materialize the current single-provider config as the first real entry
		// before appending the new one, so adding a second provider on a legacy
		// host keeps the original alongside it (Option A).
		if err := seedFromSynthetic(); err != nil {
			return err
		}
		id := newProviderID()
		keyName := providerKeyName(id)
		if in.Key != nil && strings.TrimSpace(*in.Key) != "" {
			if err := setProviderKey(keyName, in.Endpoint, strings.TrimSpace(*in.Key)); err != nil {
				return err
			}
		}
		return host.Settings.AddProvider(settings.ProviderEntry{
			ID:                id,
			Label:             in.Label,
			ProviderName:      in.ProviderName,
			Endpoint:          strings.TrimSpace(in.Endpoint),
			ModelCatalogQuery: in.ModelCatalogQuery,
			KeyVaultName:      keyName,
			DefaultModel:      strings.TrimSpace(in.DefaultModel),
			AuthMode:          strings.TrimSpace(in.AuthMode),
			OAuthIssuer:       strings.TrimSpace(in.OAuthIssuer),
			OAuthClientID:     strings.TrimSpace(in.OAuthClientID),
		})
	}
	admin.UpdateProvider = func(id string, in gateway.ProviderInput) error {
		// Editing the synthesized "default" row persists it as a real entry first.
		if err := seedFromSynthetic(); err != nil {
			return err
		}
		// The synthetic row keeps its legacy vault key name (llmKeyName); a real
		// entry uses its per-id name. Resolve which applies to this id.
		keyName := providerKeyName(id)
		if id == legacySyntheticID {
			keyName = llmKeyName
		}
		if in.Key != nil && strings.TrimSpace(*in.Key) != "" {
			if err := setProviderKey(keyName, in.Endpoint, strings.TrimSpace(*in.Key)); err != nil {
				return err
			}
		}
		return host.Settings.UpdateProvider(settings.ProviderEntry{
			ID:                id,
			Label:             in.Label,
			ProviderName:      in.ProviderName,
			Endpoint:          strings.TrimSpace(in.Endpoint),
			ModelCatalogQuery: in.ModelCatalogQuery,
			KeyVaultName:      keyName,
			DefaultModel:      strings.TrimSpace(in.DefaultModel),
			AuthMode:          strings.TrimSpace(in.AuthMode),
			OAuthIssuer:       strings.TrimSpace(in.OAuthIssuer),
			OAuthClientID:     strings.TrimSpace(in.OAuthClientID),
		})
	}
	admin.RemoveProvider = func(id string) error {
		// Removing the synthesized "default" row would otherwise be a no-op (it
		// isn't stored yet); seed it first so the delete acts on a real entry.
		if err := seedFromSynthetic(); err != nil {
			return err
		}
		if id != legacySyntheticID {
			_ = vault.Delete(providerKeyName(id))
		}
		return host.Settings.RemoveProvider(id)
	}
	admin.SetActiveProvider = func(id string) error {
		// Activating the synthesized "default" row persists it first.
		if err := seedFromSynthetic(); err != nil {
			return err
		}
		return host.Settings.SetActiveProvider(id)
	}
	// OAuth 2.0 Device Authorization state (kept server-side so device_code
	// never reaches the browser).
	type pendingOAuth struct {
		providerID string
		label      string
		endpoint   string
		issuer     string
		clientID   string
		deviceCode string
		tokenURL   string
		interval   int
		expiresAt  time.Time
	}
	var oauthMu sync.Mutex
	oauthSessions := map[string]pendingOAuth{}
	admin.StartOAuth = func(ctx context.Context, req gateway.OAuthStartRequest) (gateway.OAuthStartResponse, error) {
		clientID := strings.TrimSpace(req.ClientID)
		if clientID == "" {
			clientID = gatewayoauth.DefaultClientID
		}
		label := strings.TrimSpace(req.Label)
		if label == "" {
			label = gatewayoauth.DefaultLabel
		}
		da, err := gatewayoauth.StartDeviceAuth(ctx, req.Issuer, clientID)
		if err != nil {
			return gateway.OAuthStartResponse{}, err
		}
		sessionID := newProviderID() + newProviderID()
		now := time.Now()
		oauthMu.Lock()
		for k, v := range oauthSessions {
			if now.After(v.expiresAt) {
				delete(oauthSessions, k)
			}
		}
		oauthSessions[sessionID] = pendingOAuth{
			providerID: strings.TrimSpace(req.ProviderID),
			label:      label,
			endpoint:   strings.TrimSpace(req.Endpoint),
			issuer:     strings.TrimSpace(req.Issuer),
			clientID:   clientID,
			deviceCode: da.DeviceCode,
			tokenURL:   da.TokenEndpoint,
			interval:   da.Interval,
			expiresAt:  now.Add(time.Duration(da.ExpiresIn) * time.Second),
		}
		oauthMu.Unlock()
		return gateway.OAuthStartResponse{
			SessionID:               sessionID,
			UserCode:                da.UserCode,
			VerificationURI:         da.VerificationURI,
			VerificationURIComplete: da.VerificationURIComplete,
			ExpiresIn:               da.ExpiresIn,
			Interval:                da.Interval,
		}, nil
	}
	admin.PollOAuth = func(ctx context.Context, sessionID string) (gateway.OAuthPollResponse, error) {
		oauthMu.Lock()
		sess, ok := oauthSessions[sessionID]
		oauthMu.Unlock()
		if !ok {
			return gateway.OAuthPollResponse{Status: "error", Error: "sign-in session not found or expired"}, nil
		}
		if time.Now().After(sess.expiresAt) {
			oauthMu.Lock()
			delete(oauthSessions, sessionID)
			oauthMu.Unlock()
			return gateway.OAuthPollResponse{Status: "error", Error: "sign-in code expired — please start again"}, nil
		}
		ts, pending, err := gatewayoauth.PollDeviceToken(ctx, sess.tokenURL, sess.clientID, sess.deviceCode)
		if err != nil {
			oauthMu.Lock()
			delete(oauthSessions, sessionID)
			oauthMu.Unlock()
			return gateway.OAuthPollResponse{Status: "error", Error: err.Error()}, nil
		}
		if pending != "" {
			interval := sess.interval
			if pending == "slow_down" {
				interval += 5
				oauthMu.Lock()
				if cur, exists := oauthSessions[sessionID]; exists {
					cur.interval = interval
					oauthSessions[sessionID] = cur
				}
				oauthMu.Unlock()
			}
			return gateway.OAuthPollResponse{Status: "pending", Interval: interval}, nil
		}
		oauthMu.Lock()
		delete(oauthSessions, sessionID)
		oauthMu.Unlock()

		encoded, err := gatewayoauth.EncodeTokenSet(ts)
		if err != nil {
			return gateway.OAuthPollResponse{Status: "error", Error: err.Error()}, nil
		}
		if err := seedFromSynthetic(); err != nil {
			return gateway.OAuthPollResponse{Status: "error", Error: err.Error()}, nil
		}
		if err := saveOAuthProvider(ctx, host.Settings, vault, sess.providerID, sess.label, sess.endpoint, sess.issuer, sess.clientID, encoded, ts.AccessToken); err != nil {
			return gateway.OAuthPollResponse{Status: "error", Error: err.Error()}, nil
		}
		return gateway.OAuthPollResponse{Status: "complete"}, nil
	}
	if credits != nil {
		admin.Credits = func(ctx context.Context) (gateway.LLMCredits, error) {
			ci, err := credits(ctx)
			return gateway.LLMCredits{
				TotalCredits: ci.TotalCredits,
				TotalUsage:   ci.TotalUsage,
				Label:        ci.Label,
				Period:       ci.Period,
				PortalURL:    ci.PortalURL,
				WalletUSD:    ci.WalletUSD,
			}, err
		}
	}
	return admin
}

// saveOAuthProvider persists an encrypted OAuth token set in vault and adds or
// updates the matching settings.ProviderEntry, selecting it as active and
// picking a default model from /v1/models when none is set.
func saveOAuthProvider(ctx context.Context, st *settings.Store, vault *secret.Store, existingID, label, endpoint, issuer, clientID, encodedToken, accessToken string) error {
	endpoint = strings.TrimSpace(endpoint)
	issuer = strings.TrimSpace(issuer)
	if clientID == "" {
		clientID = gatewayoauth.DefaultClientID
	}
	if label == "" {
		label = gatewayoauth.DefaultLabel
	}
	cur := st.Get()
	targetID := existingID
	var existing settings.ProviderEntry
	found := false
	for _, p := range cur.Providers {
		if targetID != "" && p.ID == targetID {
			existing, found = p, true
			break
		}
		if targetID == "" && strings.EqualFold(strings.TrimRight(p.Endpoint, "/"), strings.TrimRight(endpoint, "/")) && p.ProviderName == "openai" {
			existing, found = p, true
			targetID = p.ID
			break
		}
	}
	if !found {
		targetID = newProviderID()
	}
	keyName := existing.KeyVaultName
	if keyName == "" {
		keyName = providerKeyName(targetID)
	}
	hostName := ""
	if u, err := url.Parse(endpoint); err == nil {
		hostName = u.Hostname()
	}
	if err := vault.Set(secret.Entry{
		Name:  keyName,
		Label: label + " OAuth session",
		Hosts: []string{hostName},
	}, encodedToken); err != nil {
		return err
	}
	defaultModel := existing.DefaultModel
	if defaultModel == "" {
		defaultModel = gatewayoauth.PickDefaultModel(ctx, endpoint, accessToken, "")
	}
	entry := settings.ProviderEntry{
		ID:            targetID,
		Label:         label,
		ProviderName:  "openai",
		Endpoint:      endpoint,
		KeyVaultName:  keyName,
		DefaultModel:  defaultModel,
		AuthMode:      gatewayoauth.AuthModeOAuth,
		OAuthIssuer:   issuer,
		OAuthClientID: clientID,
	}
	if found {
		if err := st.UpdateProvider(entry); err != nil {
			return err
		}
	} else {
		if err := st.AddProvider(entry); err != nil {
			return err
		}
	}
	return st.SetActiveProvider(targetID)
}

// slashCommands maps the agent's prompt templates to the gateway's wire shape
// for the composer's popup. Re-read per call so a freshly added prompt file
// shows up without a restart; expansion itself happens in the engine at
// projection time, never here.
func slashCommands(cwd string) []gateway.CommandInfo {
	ts := pi.LoadPromptTemplates(cwd, piwire.AgentConfigDir())
	out := make([]gateway.CommandInfo, 0, len(ts))
	for _, t := range ts {
		// Workspace-relative when under the root (show's normalization), so
		// the editor panel and a doc surface for the same file share a tab.
		path := t.Path
		if rel, err := filepath.Rel(cwd, t.Path); err == nil && !strings.HasPrefix(rel, "..") {
			path = rel
		}
		ci := gateway.CommandInfo{
			Name:         t.Name,
			Description:  t.Description,
			ArgumentHint: t.ArgumentHint,
			Path:         path,
		}
		// A built-in has no source file (empty Path): ship its raw definition
		// so the editor opens the full template for in-place editing, saved as
		// a project-scope override rather than rewritten from a blank skeleton.
		if t.Path == "" {
			ci.Content = t.Raw
		}
		out = append(out, ci)
	}
	return out
}

// maxPortProbes bounds the walk past a busy port — room for a stack of
// instances on one box without scanning into someone else's range.
const maxPortProbes = 20

// listenWeb pins every bind, including retries, to a numeric loopback address.
func listenWeb(addr string) (net.Listener, string, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, "", err
	}
	if strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	ip := net.ParseIP(host)
	if !ip.IsLoopback() {
		return nil, "", fmt.Errorf("web address must be loopback: %q", addr)
	}
	host = ip.String()
	addr = net.JoinHostPort(host, portStr)
	ln, err := net.Listen("tcp", addr)
	if err == nil {
		return ln, ln.Addr().String(), nil
	}
	if !errors.Is(err, syscall.EADDRINUSE) {
		return nil, "", err
	}
	port, atoiErr := strconv.Atoi(portStr)
	if atoiErr != nil || port == 0 {
		return nil, "", err
	}
	for next := port + 1; next <= port+maxPortProbes && next <= 65535; next++ {
		nextAddr := net.JoinHostPort(host, strconv.Itoa(next))
		ln, lerr := net.Listen("tcp", nextAddr)
		if lerr == nil {
			fmt.Fprintf(os.Stderr, "bydlak: port %d is in use — using %d\n", port, next)
			return ln, nextAddr, nil
		}
		if !errors.Is(lerr, syscall.EADDRINUSE) {
			return nil, "", lerr
		}
	}
	return nil, "", fmt.Errorf("ports %d-%d all in use: %w", port, port+maxPortProbes, err)
}
