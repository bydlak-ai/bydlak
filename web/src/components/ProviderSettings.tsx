import { useCallback, useEffect, useRef, useState } from "react";
import { Check, ExternalLink, LogIn, Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";

import {
  activateProvider,
  addProvider,
  fetchLLM,
  fetchLLMCredits,
  pollLLMOAuth,
  removeProvider,
  resetModelsCache,
  startLLMOAuth,
  updateProvider,
  type LLMCredits,
  type LLMInfo,
  type OAuthStartResponse,
  type ProviderInput,
  type ProviderView,
} from "@/lib/api";
import { SettingsTitle } from "./SettingsTitle";

/**
 * The providers a user can add by name. Picking one fills in everything for
 * them — the entry's display name becomes the provider name and the endpoint
 * is prefilled (still editable) — so all that's left is signing in or pasting
 * a key. `adapter` is the request shape the host builds ("openai" covers every
 * OpenAI-compatible endpoint: Bydlak Cloud, OpenRouter, vLLM, GM, OpenAI).
 */
const PROVIDER_PRESETS: {
  id: string;
  name: string;
  adapter: string;
  endpoint: string;
  oauthIssuer?: string;
  oauthClientId?: string;
}[] = [
  {
    id: "bydlak-cloud",
    name: "Bydlak Cloud",
    adapter: "openai",
    endpoint: "https://llm.bydlak.dev/v1",
    oauthIssuer: "https://auth.bydlak.dev/realms/llm-gateway",
    oauthClientId: "llm-gateway-cli",
  },
  {
    id: "openrouter",
    name: "OpenRouter",
    adapter: "openai",
    endpoint: "https://openrouter.ai/api/v1",
  },
  {
    id: "openai",
    name: "OpenAI",
    adapter: "openai",
    endpoint: "https://api.openai.com/v1",
  },
  {
    id: "google",
    name: "Google",
    adapter: "google",
    endpoint: "https://generativelanguage.googleapis.com",
  },
  {
    id: "anthropic",
    name: "Anthropic",
    adapter: "anthropic",
    endpoint: "https://api.anthropic.com",
  },
  {
    id: "vllm",
    name: "vLLM",
    adapter: "openai",
    endpoint: "http://localhost:8000/v1",
  },
  {
    id: "gm",
    name: "GM",
    adapter: "openai",
    endpoint: "https://api.saygm.com/v1",
  },
];

/** The request shapes (adapters) a provider can use, for the full edit form.
 * "openai" covers every OpenAI-compatible endpoint. */
const ADAPTER_OPTIONS = [
  { id: "openai", label: "OpenAI-compatible" },
  { id: "anthropic", label: "Anthropic" },
  { id: "google", label: "Google Gemini" },
];

/**
 * The Settings tab's provider panel: where the host's LLM requests go and the
 * key that signs them. The endpoint persists in the host preference file; the
 * key follows the secrets discipline — write-only, stored in the encrypted
 * vault, never returned. Saving either schedules a graceful host restart at
 * the next idle moment (the panel polls until the host is back), so the new
 * provider is rebuilt whole rather than hot-swapped. When the endpoint is
 * OpenRouter, the panel also shows the account's credit totals, fetched
 * through the host with the key attached server-side.
 */
export function ProviderSettings({ query }: { query: string }) {
  const [info, setInfo] = useState<LLMInfo | null>(null);
  const [credits, setCredits] = useState<LLMCredits | null>(null);

  // sync adopts a server picture and refreshes credits when the active
  // endpoint is OpenRouter. Called on mount and once an apply has landed.
  const sync = useCallback((i: LLMInfo) => {
    setInfo(i);
    if (i.openrouter && i.key_set) {
      fetchLLMCredits().then(setCredits).catch(() => setCredits(null));
    } else {
      setCredits(null);
    }
  }, []);

  useEffect(() => {
    fetchLLM()
      .then(sync)
      .catch(() => setInfo(null));
  }, [sync]);

  if (info === null) return null;

  const q = query.trim().toLowerCase();
  const matches =
    !q || "model provider endpoint catalog query api key credits openrouter oauth bydlak cloud login".includes(q);
  if (!matches) return null;

  // One panel for everyone (ADR-0040 Option A): the host always reports at
  // least one provider — a real entry, or a single synthesized row from the
  // current single-provider config — so the list is the only view. A
  // single-provider host is just "a list of length 1" with a clear path to
  // add a second.
  return (
    <ProviderList
      titled={!q}
      info={info}
      credits={credits}
      onChanged={(fresh) => sync(fresh)}
      onRefreshCredits={() =>
        fetchLLMCredits().then(setCredits).catch(() => setCredits(null))
      }
    />
  );
}

/**
 * Multi-provider panel (ADR-0040): the configured providers as a list with an
 * active selector, add, and remove. Selecting/adding/removing schedules the
 * same graceful host restart as a single-provider save; this component polls
 * the boot id and adopts the rebuilt picture, mirroring the legacy flow.
 */
function ProviderList({
  titled,
  info,
  credits,
  onChanged,
  onRefreshCredits,
}: {
  titled: boolean;
  info: LLMInfo;
  credits: LLMCredits | null;
  onChanged: (fresh: LLMInfo) => void;
  onRefreshCredits: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const [oauthFlow, setOauthFlow] = useState<{
    label: string;
    data: OAuthStartResponse;
  } | null>(null);
  const oauthAbortRef = useRef<(() => void) | null>(null);

  useEffect(() => {
    return () => {
      oauthAbortRef.current?.();
    };
  }, []);

  // Run a mutation, then poll until the host re-execs (new boot id) and adopt
  // the rebuilt configuration — the same applied-by-restart contract the
  // single-provider form uses.
  const applyThenSync = async (mutate: () => Promise<void>) => {
    const prevBoot = info.boot_id;
    setBusy(true);
    setError(null);
    try {
      await mutate();
    } catch (e) {
      setBusy(false);
      setError(e instanceof Error ? e.message : String(e));
      return false;
    }
    setStatus("Applying — restarting bydlak…");
    try {
      for (let i = 0; i < 60; i++) {
        await new Promise((r) => setTimeout(r, 1500));
        try {
          const fresh = await fetchLLM();
          if (fresh.boot_id !== prevBoot) {
            resetModelsCache();
            onChanged(fresh);
            return true;
          }
          if (fresh.restart_pending) {
            setStatus("Saved — applying once the agent finishes its current work…");
          }
        } catch {
          // Host mid-restart; keep polling.
        }
      }
      setError("Saved, but the restart hasn't landed yet — it applies at the next idle moment.");
      return false;
    } finally {
      setBusy(false);
      setStatus(null);
      setAdding(false);
    }
  };

  const startOAuthSignIn = async (opts: {
    providerId?: string;
    label: string;
    endpoint: string;
    issuer: string;
    clientId?: string;
  }) => {
    oauthAbortRef.current?.();
    setError(null);
    setBusy(true);
    let started: OAuthStartResponse;
    try {
      started = await startLLMOAuth({
        provider_id: opts.providerId,
        label: opts.label,
        endpoint: opts.endpoint,
        issuer: opts.issuer,
        client_id: opts.clientId,
      });
    } catch (e) {
      setBusy(false);
      setError(e instanceof Error ? e.message : String(e));
      return;
    }
    setAdding(false);
    setOauthFlow({ label: opts.label, data: started });
    const openUrl = started.verification_uri_complete || started.verification_uri;
    if (openUrl) {
      window.open(openUrl, "_blank", "noopener,noreferrer");
    }

    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | null = null;
    oauthAbortRef.current = () => {
      cancelled = true;
      if (timer !== null) clearTimeout(timer);
      setOauthFlow(null);
      setBusy(false);
    };

    const schedulePoll = (delaySec: number) => {
      if (cancelled) return;
      timer = setTimeout(async () => {
        if (cancelled) return;
        try {
          const res = await pollLLMOAuth(started.session_id);
          if (cancelled) return;
          if (res.status === "pending") {
            schedulePoll(Math.max(2, res.interval ?? started.interval ?? 5));
            return;
          }
          setOauthFlow(null);
          oauthAbortRef.current = null;
          if (res.status === "error") {
            setBusy(false);
            setError(res.error || "Sign-in failed.");
            return;
          }
          // Server already persisted credentials and scheduled restart.
          await applyThenSync(async () => {});
        } catch (e) {
          if (cancelled) return;
          setOauthFlow(null);
          oauthAbortRef.current = null;
          setBusy(false);
          setError(e instanceof Error ? e.message : String(e));
        }
      }, delaySec * 1000);
    };

    schedulePoll(Math.max(2, started.interval || 5));
  };

  const providers = info.providers ?? [];
  return (
    <div className="settings-stack mb-6">
      {titled ? (
        <SettingsTitle title="Providers" facts={providerFacts(info)} />
      ) : (
        <h2 className="settings-heading">Providers</h2>
      )}
      <div className="overflow-hidden rounded-xl bg-card/50">
        <p className="border-b border-line/30 px-4 py-2.5 text-[11.5px] leading-relaxed text-faint">
          Configure several providers and pick the active one. Switching
          restarts bydlak at its next idle moment — this page reconnects by
          itself. Keys are encrypted on this machine and never shown again.
        </p>

        {error && (
          <div className="border-b border-line/30 px-4 py-2 text-[11.5px] text-red">
            {error}
          </div>
        )}

        <div className="flex flex-col">
          {providers.map((p) => (
            <ProviderRow
              key={p.id}
              p={p}
              active={p.id === info.active_provider_id}
              busy={busy}
              onActivate={() => void applyThenSync(() => activateProvider(p.id))}
              onRemove={() => void applyThenSync(() => removeProvider(p.id))}
              onRename={(name) =>
                void applyThenSync(() =>
                  updateProvider(p.id, {
                    label: name,
                    provider_name: p.provider_name,
                    endpoint: p.endpoint,
                    model_catalog_query: p.model_catalog_query,
                    default_model: "",
                    key: null,
                  }),
                )
              }
              onSaveDetails={(d) =>
                void applyThenSync(() =>
                  updateProvider(p.id, {
                    label: p.label,
                    provider_name: d.providerName,
                    endpoint: d.endpoint,
                    model_catalog_query: d.modelCatalogQuery,
                    default_model: "",
                    key: d.key,
                  }),
                )
              }
              onSignIn={
                p.auth_mode === "oauth" && p.oauth_issuer
                  ? () =>
                      void startOAuthSignIn({
                        providerId: p.id,
                        label: p.label,
                        endpoint: p.endpoint,
                        issuer: p.oauth_issuer!,
                        clientId: p.oauth_client_id,
                      })
                  : undefined
              }
            />
          ))}
        </div>

        <div className="border-t border-line/30 px-4 py-2.5">
          {oauthFlow ? (
            <div className="flex flex-col gap-2 py-0.5 text-[12px]">
              <div className="flex items-center justify-between gap-2">
                <span className="text-bright">
                  Finish signing in to {oauthFlow.label} in your browser
                </span>
                <button
                  type="button"
                  onClick={() => oauthAbortRef.current?.()}
                  className="cursor-pointer rounded-md px-2 py-0.5 text-[11.5px] text-muted hover:bg-hover"
                >
                  Cancel
                </button>
              </div>
              <div className="flex flex-wrap items-center gap-3">
                <span className="rounded border border-line bg-panel px-2.5 py-1 font-mono text-[13px] tracking-widest text-bright">
                  {oauthFlow.data.user_code}
                </span>
                <a
                  href={oauthFlow.data.verification_uri_complete || oauthFlow.data.verification_uri}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex items-center gap-1 rounded-md bg-green/90 px-2.5 py-1 text-[12px] text-white hover:bg-green"
                >
                  Open sign-in page <ExternalLink size={12} />
                </a>
                <span className="text-[11.5px] text-faint">
                  Waiting for approval…
                </span>
              </div>
            </div>
          ) : status ? (
            <span className="text-[11.5px] text-faint">{status}</span>
          ) : adding ? (
            <AddProviderForm
              busy={busy}
              onCancel={() => setAdding(false)}
              onSubmit={(p) => void applyThenSync(() => addProvider(p))}
              onOAuthSignIn={(o) => void startOAuthSignIn(o)}
            />
          ) : (
            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                onClick={() => setAdding(true)}
                disabled={busy}
                className="flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-[13px] text-text hover:bg-hover hover:text-bright disabled:opacity-40"
              >
                <Plus size={13} /> Add provider
              </button>
            </div>
          )}
        </div>

        {info.openrouter && info.key_set && (
          <CreditsRow credits={credits} onRefresh={onRefreshCredits} />
        )}
      </div>
    </div>
  );
}

/** "2 providers · OpenRouter active · key set". */
function providerFacts(info: LLMInfo) {
  const providers = info.providers ?? [];
  const active = providers.find((p) => p.id === info.active_provider_id);
  return [
    `${providers.length} ${providers.length === 1 ? "provider" : "providers"}`,
    (info.active_label || active?.label) && `${info.active_label || active?.label} active`,
    info.model && `model ${info.model}`,
    info.restart_pending && "restart pending",
  ].filter(Boolean).join(" · ");
}

/** One row in the provider list. Two edit affordances (hidden for env-sourced
 * read-only entries): double-click the name to rename it inline, or click the
 * pencil to expand the full edit form (request shape, endpoint, key). The name
 * is the entry's free-text label — defaulted to the provider's name on add. */
type ProviderDetails = { providerName: string; endpoint: string; modelCatalogQuery: string; key: string | null };

function ProviderRow({
  p,
  active,
  busy,
  onActivate,
  onRemove,
  onRename,
  onSaveDetails,
  onSignIn,
}: {
  p: ProviderView;
  active: boolean;
  busy: boolean;
  onActivate: () => void;
  onRemove: () => void;
  onRename: (name: string) => void;
  onSaveDetails: (d: ProviderDetails) => void;
  onSignIn?: () => void;
}) {
  const [editingName, setEditingName] = useState(false);
  const [name, setName] = useState(p.label);
  const [expanded, setExpanded] = useState(false);

  const commitName = () => {
    const next = name.trim();
    setEditingName(false);
    if (next !== "" && next !== p.label) onRename(next);
    else setName(p.label);
  };

  return (
    <div className="border-b border-line/20 last:border-b-0">
      <div className="flex items-center gap-3 px-4 py-2.5">
        <input
          type="radio"
          checked={active}
          disabled={busy}
          onChange={onActivate}
          aria-label={`Activate ${p.label}`}
          className="cursor-pointer accent-green"
        />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2 text-[12px] text-bright">
            {editingName ? (
              <input
                autoFocus
                value={name}
                onChange={(e) => setName(e.target.value)}
                onBlur={commitName}
                onKeyDown={(e) => {
                  if (e.key === "Enter") commitName();
                  if (e.key === "Escape") {
                    setName(p.label);
                    setEditingName(false);
                  }
                }}
                aria-label="Provider name"
                className="min-w-0 flex-1 rounded border border-line bg-panel px-1 py-0.5 text-[12px] text-bright outline-none"
              />
            ) : (
              <span
                onDoubleClick={() => {
                  if (p.env_sourced || busy) return;
                  setName(p.label);
                  setEditingName(true);
                }}
                title={p.env_sourced ? undefined : "Double-click to rename"}
                className={`truncate ${p.env_sourced ? "" : "cursor-text"}`}
              >
                {p.label}
              </span>
            )}
            {active && <span className="shrink-0 text-[10px] text-green">active</span>}
            {p.auth_mode === "oauth" && (
              <span className="shrink-0 text-[10px] text-faint">oauth</span>
            )}
            {p.env_sourced && (
              <span className="shrink-0 text-[10px] text-faint">env</span>
            )}
          </div>
          <div className="mt-0.5 truncate font-mono text-[11px] text-faint">
            {p.endpoint || "(adapter default)"}
            {" · "}
            {p.key_set ? (
              <span className="text-green">
                {p.auth_mode === "oauth" ? "signed in" : "key set"}
              </span>
            ) : (
              <span className="text-red">
                {p.auth_mode === "oauth" ? "not signed in" : "no key"}
              </span>
            )}
          </div>
        </div>
        {!p.env_sourced && onSignIn && (
          <button
            type="button"
            aria-label={`Sign in to ${p.label}`}
            title="Sign in with browser (OAuth)"
            disabled={busy}
            onClick={onSignIn}
            className="flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted hover:bg-hover hover:text-green disabled:opacity-40"
          >
            <LogIn size={13} />
          </button>
        )}
        {!p.env_sourced && (
          <button
            type="button"
            aria-label={`Edit ${p.label}`}
            title="Edit provider settings"
            disabled={busy}
            onClick={() => setExpanded((v) => !v)}
            className={`flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md hover:bg-hover hover:text-bright disabled:opacity-40 ${
              expanded ? "text-bright" : "text-muted"
            }`}
          >
            <Pencil size={13} />
          </button>
        )}
        {!p.env_sourced && (
          <button
            type="button"
            aria-label={`Remove ${p.label}`}
            title="Remove provider"
            disabled={busy}
            onClick={onRemove}
            className="flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted hover:bg-hover hover:text-red disabled:opacity-40"
          >
            <Trash2 size={13} />
          </button>
        )}
      </div>
      {expanded && !p.env_sourced && (
        <ProviderEditForm
          p={p}
          busy={busy}
          onCancel={() => setExpanded(false)}
          onSave={(d) => {
            setExpanded(false);
            onSaveDetails(d);
          }}
        />
      )}
    </div>
  );
}

/** The inline full-edit form a row expands into from the pencil: change the
 * request shape, the endpoint, and the key (left blank to keep the stored one).
 * The name is renamed separately, by double-clicking it in the row. */
function ProviderEditForm({
  p,
  busy,
  onCancel,
  onSave,
}: {
  p: ProviderView;
  busy: boolean;
  onCancel: () => void;
  onSave: (d: ProviderDetails) => void;
}) {
  const [providerName, setProviderName] = useState(p.provider_name);
  const [endpoint, setEndpoint] = useState(p.endpoint);
  const [modelCatalogQuery, setModelCatalogQuery] = useState(p.model_catalog_query ?? "");
  const [key, setKey] = useState("");
  const canSave = !busy && endpoint.trim() !== "";

  const inputCls =
    "w-full rounded-md border border-line bg-panel px-2 py-1 font-mono text-[12px] text-bright outline-none placeholder:text-faint";
  return (
    <div className="flex flex-col gap-2 px-4 pt-1 pb-3">
      <select
        value={providerName}
        onChange={(e) => setProviderName(e.target.value)}
        className="w-full cursor-pointer rounded-md border border-line bg-panel px-2 py-1 text-[12px] text-bright outline-none"
      >
        {ADAPTER_OPTIONS.map((a) => (
          <option key={a.id} value={a.id}>
            {a.label}
          </option>
        ))}
      </select>
      <input
        value={endpoint}
        onChange={(e) => setEndpoint(e.target.value)}
        placeholder="Endpoint"
        spellCheck={false}
        className={inputCls}
      />
      <ModelCatalogQueryInput value={modelCatalogQuery} onChange={setModelCatalogQuery} className={inputCls} />
      <input
        type="password"
        value={key}
        onChange={(e) => setKey(e.target.value)}
        placeholder={p.key_set ? "API key (leave blank to keep current)" : "API key"}
        autoComplete="off"
        className={inputCls}
      />
      <div className="flex items-center justify-end gap-2">
        <button
          type="button"
          onClick={onCancel}
          disabled={busy}
          className="cursor-pointer rounded-md px-2.5 py-1 text-[12px] text-muted hover:bg-hover disabled:opacity-40"
        >
          Cancel
        </button>
        <button
          type="button"
          disabled={!canSave}
          onClick={() =>
            onSave({
              providerName,
              endpoint: endpoint.trim(),
              modelCatalogQuery: modelCatalogQuery.trim(),
              key: key.trim() === "" ? null : key.trim(),
            })
          }
          className="flex cursor-pointer items-center gap-1 rounded-md bg-green/90 px-2.5 py-1 text-[12px] text-white hover:bg-green disabled:cursor-default disabled:opacity-40"
        >
          <Check size={13} /> Save &amp; apply
        </button>
      </div>
    </div>
  );
}

/**
 * The inline form for adding a provider. The user just picks a provider by
 * name (OpenRouter, OpenAI, …) and we do the rest: the entry is named after
 * the provider, its adapter is chosen, and its endpoint is prefilled. Only the
 * endpoint stays editable (for self-hosted bases like vLLM) and the key is the
 * one thing we have to ask for.
 */
function AddProviderForm({
  busy,
  onCancel,
  onSubmit,
  onOAuthSignIn,
}: {
  busy: boolean;
  onCancel: () => void;
  onSubmit: (p: ProviderInput) => void;
  onOAuthSignIn: (opts: {
    label: string;
    endpoint: string;
    issuer: string;
    clientId?: string;
  }) => void;
}) {
  const [presetId, setPresetId] = useState(PROVIDER_PRESETS[0].id);
  const preset =
    PROVIDER_PRESETS.find((p) => p.id === presetId) ?? PROVIDER_PRESETS[0];
  // Endpoint follows the picked provider but stays editable. `null` means
  // "untouched, mirror the preset"; once the user edits it we keep their text.
  const [endpointEdit, setEndpointEdit] = useState<string | null>(null);
  const endpoint = endpointEdit ?? preset.endpoint;
  const [issuerEdit, setIssuerEdit] = useState<string | null>(null);
  const oauthIssuer = issuerEdit ?? preset.oauthIssuer ?? "";
  const [modelCatalogQuery, setModelCatalogQuery] = useState("");
  const [key, setKey] = useState("");
  const canAdd = !busy && endpoint.trim() !== "";
  const canOAuth = !busy && endpoint.trim() !== "" && oauthIssuer.trim() !== "";

  const inputCls =
    "w-full rounded-md border border-line bg-panel px-2 py-1 font-mono text-[12px] text-bright outline-none placeholder:text-faint";
  return (
    <div className="flex flex-col gap-2">
      <select
        value={presetId}
        onChange={(e) => {
          setPresetId(e.target.value);
          setEndpointEdit(null);
          setIssuerEdit(null);
          setModelCatalogQuery("");
        }}
        className="w-full cursor-pointer rounded-md border border-line bg-panel px-2 py-1 text-[12px] text-bright outline-none"
      >
        {PROVIDER_PRESETS.map((p) => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
      </select>
      <input
        value={endpoint}
        onChange={(e) => setEndpointEdit(e.target.value)}
        placeholder="Endpoint"
        spellCheck={false}
        className={inputCls}
      />
      {preset.oauthIssuer && (
        <>
          <input
            value={oauthIssuer}
            onChange={(e) => setIssuerEdit(e.target.value)}
            placeholder="OAuth issuer URL"
            spellCheck={false}
            className={inputCls}
          />
          <button
            type="button"
            disabled={!canOAuth}
            onClick={() =>
              onOAuthSignIn({
                label: preset.name,
                endpoint: endpoint.trim(),
                issuer: oauthIssuer.trim(),
                clientId: preset.oauthClientId,
              })
            }
            className="flex cursor-pointer items-center justify-center gap-1.5 rounded-md bg-green/90 px-3 py-1.5 text-[12px] font-medium text-white hover:bg-green disabled:cursor-default disabled:opacity-40"
          >
            <LogIn size={13} /> Sign in with browser (recommended)
          </button>
          <div className="text-center text-[11px] text-faint">
            or paste an API key below
          </div>
        </>
      )}
      <ModelCatalogQueryInput value={modelCatalogQuery} onChange={setModelCatalogQuery} className={inputCls} />
      <input
        type="password"
        value={key}
        onChange={(e) => setKey(e.target.value)}
        placeholder="API key"
        autoComplete="off"
        className={inputCls}
      />
      <div className="flex items-center justify-end gap-2">
        <button
          type="button"
          onClick={onCancel}
          disabled={busy}
          className="cursor-pointer rounded-md px-2.5 py-1 text-[12px] text-muted hover:bg-hover disabled:opacity-40"
        >
          Cancel
        </button>
        <button
          type="button"
          disabled={!canAdd}
          onClick={() =>
            onSubmit({
              label: preset.name,
              provider_name: preset.adapter,
              endpoint: endpoint.trim(),
              model_catalog_query: modelCatalogQuery.trim(),
              default_model: "",
              key: key.trim() === "" ? null : key.trim(),
            })
          }
          className="flex cursor-pointer items-center gap-1 rounded-md bg-green/90 px-2.5 py-1 text-[12px] text-white hover:bg-green disabled:cursor-default disabled:opacity-40"
        >
          <Check size={13} /> Add &amp; apply
        </button>
      </div>
    </div>
  );
}

function ModelCatalogQueryInput({ value, onChange, className }: { value: string; onChange: (value: string) => void; className: string }) {
  return (
    <label className="flex flex-col gap-1 text-[11.5px] text-muted">
      Model catalog query (optional)
      <input
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder="client_version=cpa"
        spellCheck={false}
        className={className}
      />
      <span className="text-faint">Applies only to /models. Do not enter API keys here.</span>
    </label>
  );
}

/** Account credit or monthly gateway budget totals: used vs limit, with remainder. */
function CreditsRow({
  credits,
  onRefresh,
}: {
  credits: LLMCredits | null;
  onRefresh: () => void;
}) {
  const usd = (n: number) =>
    n.toLocaleString("en-US", { style: "currency", currency: "USD" });
  const heading = credits?.label || "Account credits";
  const unitLabel = credits?.period === "monthly" ? "monthly budget" : "purchased";
  return (
    <div className="border-t border-line/30 px-4 py-3">
      <div className="flex items-center justify-between gap-3">
        <div className="min-w-0">
          <div className="flex items-center gap-2 text-[12px] text-bright">
            <span>{heading}</span>
            {credits?.portal_url && (
              <a
                href={credits.portal_url}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-0.5 text-[11px] text-muted hover:text-bright"
              >
                Portal <ExternalLink size={11} />
              </a>
            )}
          </div>
          {credits ? (
            <div className="mt-0.5 text-[11.5px] text-muted">
              {usd(Math.max(0, credits.total_credits - credits.total_usage))}{" "}
              left — {usd(credits.total_usage)} used of{" "}
              {usd(credits.total_credits)} {unitLabel}
              {typeof credits.wallet_usd === "number" && credits.wallet_usd > 0
                ? ` · ${usd(credits.wallet_usd)} wallet`
                : ""}
            </div>
          ) : (
            <div className="mt-0.5 text-[11.5px] text-faint">
              Budget details unavailable right now.
            </div>
          )}
        </div>
        <button
          type="button"
          aria-label="Refresh credits"
          title="Refresh credits"
          onClick={onRefresh}
          className="flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted hover:bg-hover hover:text-bright"
        >
          <RefreshCw size={13} />
        </button>
      </div>
      {credits && credits.total_credits > 0 && (
        <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-panel">
          <div
            className="h-full rounded-full bg-green/80"
            style={{
              width: `${Math.min(
                100,
                (credits.total_usage / credits.total_credits) * 100,
              ).toFixed(1)}%`,
            }}
          />
        </div>
      )}
    </div>
  );
}
