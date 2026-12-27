import { useEffect, useState } from "react";
import {
  ArrowRight,
  Cloud,
  KeyRound,
  Palette,
  Search,
  Settings,
  X,
} from "lucide-react";

import { fetchIndexStatus, folderIndexing, withFolderSwitch, type IndexStatus } from "@/lib/codeintel";
import { updateHostSettings, useHostPreferences } from "@/lib/hostSettings";
import { ensureNotifyPermission } from "@/lib/notify";
import { setSetting, useSettings, type Settings as LocalSettings } from "@/lib/settings";
import { useTheme } from "@/lib/theme";
import { DEFAULT_THEME_ID } from "@/lib/themes";
import { AppearanceThemes, ThemeSwatch } from "./ThemePicker";
import "./settings.css";
import { PanelNavigation } from "./PanelNavigation";
import { ModelPicker } from "./ModelPicker";
import { ProviderSettings } from "./ProviderSettings";
import { SecretsSettings } from "./SecretsSettings";
import { SettingsTitle } from "./SettingsTitle";

interface Row {
  title: string;
  description: string;
  control: React.ReactNode;
}

interface Section {
  label: string;
  rows: Row[];
}

export type SettingsPage = "general" | "appearance" | "provider" | "secrets";

const PAGES: {
  id: SettingsPage;
  label: string;
  icon: React.ComponentType<{ size?: number; className?: string }>;
}[] = [
  { id: "general", label: "General", icon: Settings },
  { id: "appearance", label: "Appearance", icon: Palette },
  { id: "provider", label: "Providers", icon: Cloud },
  { id: "secrets", label: "Secrets vault", icon: KeyRound },
];

export function SettingsView({ initialPage }: { initialPage?: SettingsPage }) {
  const settings = useSettings();
  const theme = useTheme();
  const [query, setQuery] = useState("");
  const [page, setPage] = useState<SettingsPage>(initialPage ?? "general");
  const { host, focus, reducedMotion, saving, saveError } = useHostPreferences();
  // The index status names this folder's settings key; null without an engine.
  const [index, setIndex] = useState<IndexStatus | null>(null);
  useEffect(() => { void fetchIndexStatus().then(setIndex); }, []);

  const toggleNotifications = async (on: boolean) => {
    // The toggle only lands ON if the browser actually granted permission —
    // an enabled switch that can never notify would lie.
    if (on && !(await ensureNotifyPermission())) return;
    setSetting("systemNotifications", on);
  };

  const sections: Section[] = [
    {
      label: "Focus",
      rows: [
        {
          title: "Focus mode",
          description: reducedMotion
            ? "Decorative motion is already off because your system requests reduced motion."
            : "Turn off decorative motion across Bydlak. Applies immediately.",
          control: (
            <Toggle
              label="Focus mode"
              on={focus}
              disabled={!host || saving}
              onChange={(on) => void updateHostSettings({ focus: on })}
            />
          ),
        },
      ],
    },
    {
      label: "Notifications",
      rows: [
        {
          title: "System notifications",
          description:
            "Show a system notification when an agent finishes while the window is unfocused",
          control: (
            <Toggle
              label="System notifications"
              on={settings.systemNotifications}
              onChange={(on) => void toggleNotifications(on)}
            />
          ),
        },
        {
          title: "Background sound",
          description: "Chime for background reports and when the last running job finishes, even without desktop permission",
          control: (
            <Toggle
              label="Background sound"
              on={settings.backgroundSound}
              onChange={(on) => setSetting("backgroundSound", on)}
            />
          ),
        },
        {
          title: "Completion sound",
          description: settings.speakResponses
            ? "Play a sound when an agent finishes responding · Replaced by spoken responses"
            : "Play a sound when an agent finishes responding",
          control: (
            <Toggle
              label="Completion sound"
              on={settings.completionSound}
              disabled={settings.speakResponses}
              onChange={(on) => setSetting("completionSound", on)}
            />
          ),
        },
        {
          title: "Spoken responses",
          description:
            "Read the agent's reply aloud when it finishes (replaces the completion sound)",
          control: (
            <Toggle
              label="Spoken responses"
              on={settings.speakResponses}
              onChange={(on) => setSetting("speakResponses", on)}
            />
          ),
        },
      ],
    },
  ];

  if (host !== null) {
    sections.push({
      label: "Agent",
      rows: [
        {
          title: "Default model",
          description:
            "Model new sessions start on (applies at the next bydlak start) — unset follows the launch environment",
          control: (
            <div className="flex items-center gap-1">
              {host.default_model ? (
                <button
                  type="button"
                  aria-label="Use launch default"
                  title="Use launch default"
                  onClick={() => void updateHostSettings({ default_model: "" })}
                  className="flex size-6 cursor-pointer items-center justify-center rounded-md text-muted hover:bg-hover hover:text-bright"
                >
                  <X size={13} />
                </button>
              ) : null}
              <ModelPicker
                current={host.default_model ?? ""}
                onSelect={(id) => void updateHostSettings({ default_model: id })}
                side="down"
                align="right"
                emptyLabel="launch default"
              />
            </div>
          ),
        },
        {
          title: "Subagent model",
          description:
            "Model delegated sub-agents run on — unset follows the main model",
          control: (
            <div className="flex items-center gap-1">
              {host.subagent_model ? (
                <button
                  type="button"
                  aria-label="Use main model"
                  title="Use main model"
                  onClick={() => void updateHostSettings({ subagent_model: "" })}
                  className="flex size-6 cursor-pointer items-center justify-center rounded-md text-muted hover:bg-hover hover:text-bright"
                >
                  <X size={13} />
                </button>
              ) : null}
              <ModelPicker
                current={host.subagent_model ?? ""}
                onSelect={(id) => void updateHostSettings({ subagent_model: id })}
                side="down"
                align="right"
                emptyLabel="main model"
              />
            </div>
          ),
        },
      ],
    });
  }

  if (host !== null && index !== null) {
    const ci = host.code_intel;
    const globalOn = ci?.enabled !== false;
    const folderOn = folderIndexing(ci, index.folder_key, index.folder_git === true);
    const rows: Row[] = [
      {
        title: "Code index",
        description: "Index workspaces for search_code, outline and find_symbol. Applies at the next bydlak start.",
        control: (
          <Toggle label="Code index" on={globalOn} disabled={saving}
            onChange={(on) => void updateHostSettings({ code_intel: { enabled: on } })} />
        ),
      },
    ];
    if (index.folder_key) {
      const key = index.folder_key;
      rows.push({
        title: "Index this folder",
        description: `${index.folder ?? "This workspace"}${globalOn ? "" : " · the code index is off everywhere"}. Applies at the next bydlak start.`,
        control: (
          <Toggle label="Index this folder" on={folderOn} disabled={saving || !globalOn}
            onChange={(on) => void updateHostSettings({ code_intel: withFolderSwitch(ci, key, on) })} />
        ),
      });
    }
    rows.push({
      title: "Automatic help",
      description: "Attach the top search hits to exploratory grep and find results, marked as automatic. Applies from the next call.",
      control: (
        <Toggle label="Automatic help" on={ci?.auto_assist !== false} disabled={saving}
          onChange={(on) => void updateHostSettings({ code_intel: { auto_assist: on } })} />
      ),
    });
    sections.push({ label: "Code intelligence", rows });
  }

  const q = query.trim().toLowerCase();
  // A search spans every page — results would be invisible otherwise.
  const searching = q !== "";
  const visible = sections.map((section) => ({
    ...section,
    rows: filterRows(section, q, "general"),
  })).filter((section) => section.rows.length > 0);
  const display = displaySection(settings);
  const displayRows = filterRows(display, q, "appearance");
  const search = (
    <label className="settings-search">
      <Search size={14} aria-hidden="true" />
      <input type="search" aria-label="Search settings" placeholder="Search settings"
        value={query} onChange={(event) => setQuery(event.target.value)} />
    </label>
  );
  const onOff = (on: boolean) => (on ? "on" : "off");
  const generalFacts = [
    `focus ${onOff(focus)}`,
    `notifications ${onOff(settings.systemNotifications)}`,
    settings.speakResponses ? "spoken responses" : `sound ${onOff(settings.completionSound)}`,
    host && `model ${host.default_model || "launch default"}`,
  ].filter(Boolean).join(" · ");
  const appearanceFacts = [
    `${theme.name}${theme.id === DEFAULT_THEME_ID ? " (default)" : ""}`,
    settings.density,
    `code ${settings.codeSize}px`,
    `glow ${onOff(settings.lanternGlow)}`,
  ].join(" · ");
  const selectPage = (next: SettingsPage) => {
    setQuery("");
    setPage(next);
  };

  return (
    <PanelNavigation
      label="Settings"
      pages={PAGES}
      selected={searching ? null : page}
      onSelect={selectPage}
      className="settings-layout"
      compactSidebar={search}
      sidebar={(
        <>
          <div className="flex items-center gap-2.5 px-1">
            <span className="flex size-7 shrink-0 items-center justify-center rounded-full bg-card text-[12px] font-medium text-bright">
              A
            </span>
            <span className="min-w-0">
              <span className="block truncate text-[12.5px] text-bright">Bydlak</span>
              <span className="block truncate text-[11px] text-faint">
                Local workspace
              </span>
            </span>
          </div>

          {search}
        </>
      )}
    >
      <div className={searching ? "settings-results" : undefined}>
        {(page === "general" || searching) && visible.length > 0 && (
          <div className="settings-general settings-stack">
            {!searching && <SettingsTitle title="General" facts={generalFacts} />}
            {saveError && <p role="alert" className="text-red">Could not save host settings. Try again.</p>}
            {visible.map((section) => <SettingRows key={section.label} section={section} />)}
            {!searching && (
              <button type="button" className="settings-appearance-link" onClick={() => selectPage("appearance")}>
                <ThemeSwatch theme={theme} />
                <span>Theme · <strong>{theme.name}</strong></span>
                <span>Appearance <ArrowRight size={14} aria-hidden="true" /></span>
              </button>
            )}
          </div>
        )}
        {(page === "appearance" || searching) && (
          <AppearanceThemes query={q}
            heading={!searching && <SettingsTitle title="Appearance" facts={appearanceFacts} />}
            display={displayRows.length > 0 && <SettingRows section={{ ...display, rows: displayRows }} />} />
        )}
        {(page === "provider" || searching) && <ProviderSettings query={query} />}
        {(page === "secrets" || searching) && <SecretsSettings query={query} />}
        {searching && <p className="settings-empty" role="status">No settings match “{query.trim()}”</p>}
      </div>
    </PanelNavigation>
  );
}

function filterRows({ label, rows }: Section, query: string, page: string) {
  return rows.filter(({ title, description }) => [page, label, title, description].some((text) => text.toLowerCase().includes(query)));
}

function SettingRows({ section }: { section: Section }) {
  return (
    <section className="settings-section">
      <h2>{section.label}</h2>
      <div className="settings-rows">
        {section.rows.map(({ title, description, control }) => (
          <div key={title} className="settings-row">
            <div><strong>{title}</strong><p>{description}</p></div>
            {control}
          </div>
        ))}
      </div>
    </section>
  );
}

function displaySection(settings: LocalSettings): Section {
  return {
    label: "Display",
    rows: [
      { title: "Lantern glow", description: "A low light behind the composer and anything live.",
        control: <Toggle label="Lantern glow" on={settings.lanternGlow} onChange={(on) => setSetting("lanternGlow", on)} /> },
      { title: "Display type for headings", description: "Rubik Mono One on the New session hero and panel labels.",
        control: <Toggle label="Display type for headings" on={settings.displayHeadings} onChange={(on) => setSetting("displayHeadings", on)} /> },
      { title: "Density", description: "Compact tightens rows in the thread and side panels.",
        control: <div className="settings-segments" role="group" aria-label="Density">
          {(["comfortable", "compact"] as const).map((density) => (
            <button key={density} type="button" aria-pressed={settings.density === density} onClick={() => setSetting("density", density)}>{density}</button>
          ))}
        </div> },
      { title: "Code size", description: "Space Mono in diffs, tool rows and the terminal.",
        control: <div className="settings-segments font-mono" role="group" aria-label="Code size">
          {([12, 13, 14] as const).map((size) => (
            <button key={size} type="button" aria-pressed={settings.codeSize === size} onClick={() => setSetting("codeSize", size)}>{size}</button>
          ))}
        </div> },
    ],
  };
}

function Toggle({ label, on, onChange, disabled }: {
  label: string;
  on: boolean;
  onChange: (on: boolean) => void;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-label={label}
      aria-checked={on}
      aria-disabled={disabled || undefined}
      onClick={() => { if (!disabled) onChange(!on); }}
      className="wild-switch"
    />
  );
}
