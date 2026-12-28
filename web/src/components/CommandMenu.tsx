import { useEffect, useRef } from "react";
import { Pencil } from "lucide-react";

import type { SlashCommand } from "@/lib/api";
import "./command-menu.css";

/**
 * Cursor-style slash command popup: anchored to the composer and filtered as
 * the user types a command name. Purely presentational — the composer keeps
 * focus and drives the highlight through its own key handling (↑/↓ move,
 * Tab/Enter accept, Esc dismisses).
 *
 * Each row carries an edit pencil that opens the command's template file in
 * a prompt-editor panel, and a name matching nothing gets a trailing create
 * row — type /myskill, pick "create", write, save, run.
 */
export function CommandMenu({
  commands,
  highlight,
  below,
  createName,
  onHover,
  onPick,
  onEdit,
  onCreate,
}: {
  commands: SlashCommand[];
  highlight: number;
  /** Render under the composer (a fresh tab's composer sits at the page top). */
  below?: boolean;
  /** A typed name matching no command: offer to create it (the last row). */
  createName?: string;
  onHover: (i: number) => void;
  onPick: (c: SlashCommand) => void;
  onEdit: (c: SlashCommand) => void;
  onCreate: (name: string) => void;
}) {
  const listRef = useRef<HTMLDivElement>(null);

  // Keep the highlighted row in view as ↑/↓ walk past the fold.
  useEffect(() => {
    const el = listRef.current?.children[highlight] as HTMLElement | undefined;
    el?.scrollIntoView({ block: "nearest" });
  }, [highlight]);

  return (
    <div
      data-keep-focus
      className={`cmd-menu absolute inset-x-0 z-30 overflow-hidden rounded-xl border border-line bg-card shadow-xl shadow-black/40 ${
        below ? "top-full mt-1" : "bottom-full mb-1"
      }`}
    >
      <div className="cmd-menu-scroll overflow-y-auto py-1.5" role="listbox" aria-label="Commands">
        <div ref={listRef}>
          {commands.map((c, i) => (
            <div
              key={c.name}
              role="option"
              aria-selected={i === highlight}
              onMouseEnter={() => onHover(i)}
              // mousedown, not click: the composer must keep focus through a pick.
              onMouseDown={(e) => {
                e.preventDefault();
                onPick(c);
              }}
              className="cmd-row group"
            >
              <span className="cmd-name" title={c.name}>{c.kind === "file" || c.kind === "folder" ? "@" : "/"}{c.name}</span>
              <span className="cmd-desc" title={[c.description, c.argument_hint && `Usage: /${c.name} ${c.argument_hint}`].filter(Boolean).join("\n")}>
                {c.description ?? ""}
              </span>
              <span className="cmd-meta">
                {c.kind ? <span className="cmd-scope">{c.kind}</span> : <>
                {!c.path && <span className="cmd-scope">built-in</span>}
                <button
                  type="button"
                  aria-label={`Edit /${c.name}`}
                  title={`Edit /${c.name}`}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    e.stopPropagation();
                    onEdit(c);
                  }}
                  className="cmd-edit"
                >
                  <Pencil size={12} />
                </button>
                </>}
              </span>
            </div>
          ))}
          {createName && (
            <div
              role="option"
              aria-selected={highlight === commands.length}
              onMouseEnter={() => onHover(commands.length)}
              onMouseDown={(e) => {
                e.preventDefault();
                onCreate(createName);
              }}
              className={`cmd-row${commands.length > 0 ? " cmd-row-split" : ""}`}
            >
              <span className="cmd-name">/{createName}</span>
              <span className="cmd-desc">No such command. Create it: write a prompt you can run with /{createName}.</span>
              <span className="cmd-meta"><span className="cmd-scope">new</span></span>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
