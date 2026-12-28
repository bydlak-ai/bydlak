import { useCallback, useEffect, useMemo, useState } from "react";
import type { KeyboardEvent } from "react";

import { fetchCommands, fetchFile, type SlashCommand } from "@/lib/api";
import { fetchSkills, skillSummary } from "@/lib/skills";

async function choices(source: string): Promise<SlashCommand[]> {
  if (source.startsWith("@")) {
    const dir = source.slice(1);
    const { entries } = await fetchFile(dir || ".");
    return (entries ?? []).filter(e => !/["\r\n]/.test(e.name) && e.name !== ".git").map(e => ({
      name: dir + e.name + (e.dir ? "/" : ""),
      kind: e.dir ? "folder" : "file",
      description: e.dir ? "Browse folder" : "Add file to context",
    }));
  }
  const [skills, templates] = await Promise.all([
    fetchSkills().catch(() => []),
    source === "start" ? fetchCommands().catch(() => []) : [],
  ]);
  return [...templates, ...skills.filter(s => !templates.some(t => t.name.toLowerCase() === s.name.toLowerCase())).map(s => ({
    name: s.name, kind: "skill" as const, description: skillSummary(s),
  }))];
}

export function useSlashCommands(
  text: string,
  caret: number,
  setText: (s: string, position: number) => void,
  focus: () => void,
  openPrompt: (name: string, path?: string) => void,
) {
  const [commands, setCommands] = useState<SlashCommand[]>([]);
  const [highlight, setHighlight] = useState(0);
  const [dismissed, setDismissed] = useState(false);
  const token = /(?:^|[\s([])(@"[^"\n]*|@[^\s"`<>]*|\/[\w.-]*)$/.exec(text.slice(0, caret))?.[1];
  const start = caret - (token?.length ?? 0);
  const file = token?.startsWith("@");
  const query = token ? token.slice(1).replace(/^"/, "") : null;
  const dir = query?.slice(0, query.lastIndexOf("/") + 1) ?? "";
  const source = !token ? "" : file ? (dir.startsWith("/") || dir.split("/").includes("..") ? "" : "@" + dir) : start ? "inline" : "start";
  const active = !!source;
  useEffect(() => {
    let stale = false;
    setCommands([]);
    setDismissed(false);
    if (source) choices(source).then(rows => { if (!stale) setCommands(rows); }).catch(() => {});
    return () => { stale = true; };
  }, [source]);

  const matches = useMemo(() => {
    if (query === null) return [];
    const q = query.toLowerCase();
    // Prefix matches first; from two letters on, also names that contain the
    // query ("/view" finds /review), as the slash list spec asks.
    const prefix = commands.filter((c) => c.name.toLowerCase().startsWith(q));
    if (file || q.length < 2) return prefix;
    return [...prefix, ...commands.filter((c) => !prefix.includes(c) && c.name.toLowerCase().includes(q))];
  }, [commands, query, file]);

  // A typed name matching no command exactly can become one: the menu offers
  // a trailing "create /name" row (valid names only — a name is a filename).
  const createName = useMemo(() => {
    if (source !== "start" || !query || !/^[\w-]+$/.test(query)) return undefined;
    const q = query.toLowerCase();
    // Only when nothing matches: while real commands are listed, a "create
    // /r" row on every keystroke is noise.
    if (matches.length > 0) return undefined;
    return commands.some((c) => c.name.toLowerCase() === q) ? undefined : query;
  }, [matches, query, source]);
  const rowCount = matches.length + (createName ? 1 : 0);

  useEffect(() => setHighlight(0), [query]);
  // Clamp when an async refetch shrinks the list under the highlight —
  // otherwise Enter could fall through the menu and send a partial "/p" raw.
  useEffect(() => {
    setHighlight((h) => Math.min(h, Math.max(0, rowCount - 1)));
  }, [rowCount]);

  const open = active && !dismissed && rowCount > 0;

  const replace = useCallback((value: string, folder = false) => {
    const tail = text.slice(caret);
    const rest = token?.startsWith('@"') ? tail.replace(/^[^"\n]*"/, "") : tail;
    const before = text.slice(0, start) + value;
    const space = value && !folder && !/^[\s,;!?.)]/.test(rest) ? " " : "";
    setText(before + space + rest, before.length + space.length + (!folder && rest.startsWith(" ") ? 1 : 0));
  }, [caret, file, setText, start, text, token]);

  const pick = (c: SlashCommand) => {
    const folder = c.kind === "folder";
    const quoted = /[\s,;!?`<>()[\]]|[.:]$/.test(c.name);
    const path = quoted ? `"${c.name}${folder ? "" : '"'}` : c.name;
    replace(file ? `@${path}` : `/${c.name}`, folder);
    focus();
  };
  const pickEdit = (c: SlashCommand) => { openPrompt(c.name, c.path); replace(""); };
  const pickCreate = (name: string) => { openPrompt(name); replace(""); };

  /**
   * The menu's slice of the composer's keydown. Returns true when the key was
   * consumed; Enter on a command already typed out in full is NOT consumed,
   * so it falls through to the composer's submit.
   */
  const handleKey = (e: KeyboardEvent): boolean => {
    if (!open) return false;
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setHighlight((h) => Math.min(h + 1, rowCount - 1));
      return true;
    }
    if (e.key === "ArrowUp") {
      e.preventDefault();
      setHighlight((h) => Math.max(h - 1, 0));
      return true;
    }
    if (e.key === "Escape") {
      e.preventDefault();
      setDismissed(true);
      return true;
    }
    if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey)) {
      // The trailing create row: Enter/Tab on it opens the editor panel.
      if (createName && highlight === matches.length) {
        e.preventDefault();
        pickCreate(createName);
        return true;
      }
      const c = matches[highlight];
      if (c && (e.key === "Tab" || token?.startsWith('@"') || c.kind === "folder" || c.name !== query)) {
        e.preventDefault();
        pick(c);
        return true;
      }
      if (e.key === "Tab") {
        e.preventDefault();
        return true;
      }
    }
    return false;
  };

  return {
    open,
    matches,
    highlight,
    setHighlight,
    pick,
    pickEdit,
    createName,
    pickCreate,
    handleKey,
  };
}
