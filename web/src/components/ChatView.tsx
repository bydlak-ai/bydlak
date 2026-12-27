import { memo, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import {
  AppWindow,
  Bell,
  Brain,
  Check,
  ChevronDown,
  Circle,
  CircleHelp,
  Clock,
  FileText,
  Globe,
  GitBranch,
  ListTodo,
  Loader2,
  Maximize2,
  MessageSquareQuote,
  Pencil,
  Repeat,
  SquareTerminal,
  X,
} from "lucide-react";

import { ChatMark } from "./ChatSessionChrome";
import { ErrorCard } from "./ErrorCard";
import { CopyButton, Highlight, Markdown } from "./Markdown";
import { PartImages } from "./PartImages";
import { fetchJobTail, HttpError } from "@/lib/api";
import { searchCallView, splitAssist, symbolLines, whyText, type IndexHit } from "@/lib/codeintel";
import { argsPreview } from "@/lib/format";
import { additionLines, settledDiffLines, type DiffLine } from "@/lib/patchEvidence";
import { detailsSurface, dirSurface, fileSurface, type Surface } from "@/lib/surface";
import { detailsJob, jobFromDetails, type TermRef } from "@/lib/term";
import {
  isLiveTurnNotice,
  threadBlocks,
  turnEnd,
  workSummary,
  type ChatState,
  type ThreadBlock,
  type TranscriptItem,
  type TurnEnd,
} from "@/lib/transcript";
import type { Citation, ContentBlock, ToolCall } from "@/lib/types";
import { useAutosize } from "@/lib/useAutosize";
import { useClipboard } from "@/lib/useClipboard";

/** A resolved (or open) discussion-branch anchor, as the parent transcript
 *  needs it to render a "discussed" marker on the branched message. */
export interface BranchAnchorView {
  /** The child session the anchor opened. */
  child: string;
  /** The parent event seq the highlight lives in. */
  seq: number;
  /** The highlighted text. */
  quote: string;
  /** open | accepted | discarded. */
  status: "open" | "accepted" | "discarded";
  /** The curated conclusion merged back (accepted anchors only). */
  summary?: string;
}

/** Hooks the transcript needs from its host (sub-agent tab opening). */
export interface TranscriptHooks {
  /** Live sub-agent transcripts, for chip status (running / done). */
  children?: Record<string, ChatState>;
  /** Open a sub-agent's transcript panel. */
  onOpenChild?: (session: string, label: string) => void;
  /** Open a surface (a shown file) in a panel beside the chat. */
  onOpenSurface?: (surface: Surface) => void;
  /** Open a terminal tab (a bash card's live job tail, or a shell). */
  onOpenTerminal?: (term: TermRef) => void;
  /** Open a plan's goal tree and code in a panel beside the chat. */
  onOpenPlan?: (node: number) => void;
  /**
   * Rewind-and-edit (Cursor's edit-a-previous-turn): clicking a past user
   * message opens it for editing; submitting forks the session at that point
   * and resubmits. Absent in sub-agent panels, which are read-only.
   */
  edit?: TranscriptEditHooks;
  /**
   * Retry: re-send the most recent user prompt after a turn ended in error —
   * the error card's Retry button. Absent in read-only panels (sub-agents).
   */
  onRetry?: (errorId: number) => void;
  /** Whether a retry can be issued now (seam connected and no turn running). */
  canRetry?: boolean;
  /** Draft /canvas in the composer, as the header's Export does — the end of
   *  turn line's /canvas action. Absent in read-only panels. */
  onCanvas?: () => void;
  /** Open the Provider settings panel — the error card's shortcut when a turn
   *  failed on a bad or missing API key. Absent in read-only panels. */
  onConfigureProvider?: () => void;
  /**
   * Discussion branching: open an anchored sub-discussion about a highlighted
   * span of a message. seq is the highlighted event's position in the log,
   * start/end are rune offsets into the item's rendered text, quote is the
   * selected text. Absent in read-only panels (sub-agents) and when no seq is
   * known (a live, not-yet-replayed item). message is the full text of the
   * containing message, so the branch is scoped to the fragment WITHIN its own
   * message — not the whole thread. */
  onBranch?: (
    seq: number,
    start: number,
    end: number,
    quote: string,
    message: string,
  ) => void;
  /** Resolved branch anchors on THIS session, keyed by the parent event seq —
   *  used to render a "discussed" marker on a previously-branched message. */
  anchors?: BranchAnchorView[];
  /** Reopen a branch's child session in a sibling tab. */
  onOpenBranch?: (child: string, quote: string) => void;
  /** Open the accept dialog for an OPEN branch (owner-only). */
  onResolveBranch?: (anchor: BranchAnchorView) => void;
  /** Discard an OPEN branch directly from the anchor chip, no dialog. */
  onDiscardBranch?: (child: string) => void;
}

export interface TranscriptEditHooks {
  /** Item id currently being edited inline, if any. */
  editingId: number | null;
  /** Whether edit can start now (seam connected). */
  canEdit: boolean;
  onStart: (id: number) => void;
  onCancel: () => void;
  onSubmit: (id: number, text: string) => void;
}

/**
 * The transcript, rendered the way Cursor's agent panel renders it: the user
 * prompt as a quiet card, plain prose answers, tool activity as dim one-line
 * summaries, terminal commands and file edits as bordered cards with tinted
 * output / diff lines. Delegations render as clickable sub-agent tabs.
 */
export function ChatView({
  items,
  working,
  live,
  hooks,
}: {
  items: TranscriptItem[];
  /** The turn is live but nothing is visibly streaming — show the "working"
   *  line so the page reacts the instant a prompt is sent. */
  working?: boolean;
  /** A turn is running (including while it waits on you): its work stays
   *  open and its newest step reads as live. */
  live?: boolean;
  hooks?: TranscriptHooks;
}) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const pinnedRef = useRef(true);

  // Follow the tail while pinned, batched to one scroll per frame: streaming
  // deltas arrive faster than the display refreshes, and setting scrollTop
  // synchronously on each one forces extra layout work for frames nobody sees.
  useEffect(() => {
    const el = scrollRef.current;
    if (!el || !pinnedRef.current) return;
    const id = requestAnimationFrame(() => {
      el.scrollTop = el.scrollHeight;
    });
    return () => cancelAnimationFrame(id);
  }, [items, working]);

  const onScroll = () => {
    const el = scrollRef.current;
    if (!el) return;
    pinnedRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
  };

  return (
    <div
      ref={scrollRef}
      onScroll={onScroll}
      className="chat-motion-arrival min-h-0 min-w-0 flex-1 overflow-y-auto"
    >
      <TranscriptList items={items} working={working} live={live} hooks={hooks} thread />
    </div>
  );
}

/**
 * The bare item column — shared between the main transcript and a sub-agent
 * panel, so a child's chat renders with exactly the parent's vocabulary.
 */
export function TranscriptList({
  items,
  working,
  live = false,
  hooks,
  thread = false,
}: {
  items: TranscriptItem[];
  working?: boolean;
  live?: boolean;
  hooks?: TranscriptHooks;
  /** The chat's reading layout: your message as a right-aligned bubble, one
   *  author line per turn, prose with no box. The Workbench keeps the
   *  compact run log. */
  thread?: boolean;
}) {
  // The heartbeat only shows when nothing is already moving: prose/thinking
  // streaming or a tool spinning carry their own motion, so a second line
  // under them would just be noise.
  const last = items[items.length - 1];
  const liveTail =
    (last?.kind === "assistant" && last.streaming) ||
    (last?.kind === "thinking" && last.streaming) ||
    (last?.kind === "tool" && !last.result);

  // …but a streaming prose/thinking tail that has stopped GROWING is not
  // actually moving: the model has gone on to compose a tool call's arguments
  // (e.g. a canvas's whole HTML body), which stream invisibly — the kernel
  // emits nothing between the last delta and the tool landing. The caret just
  // blinks on frozen text. So once the tail goes quiet, treat it as not-live
  // and let the heartbeat resurface, the way the TUI keeps a "Working" spinner
  // animating through the same gap. A running tool tail (its own spinner) is
  // genuine motion and is left alone.
  const stale = useStaleTail(last, working ?? false);

  // Each user prompt and the items under it form one turn wrapper. The
  // prompt card is sticky WITHIN its wrapper, so the next turn's arrival
  // pushes the previous card off-screen instead of layering on top of it —
  // only one pinned prompt is ever visible.
  const turns = groupTurns(items);

  if (thread) {
    let workingTail = false;
    return (
      <div className="chat-column chat-thread">
        {turns.map((turn, t) => {
          const lead = turn[0].kind === "user" ? 1 : 0;
          const turnLive = live && t === turns.length - 1;
          const rest = turn.slice(lead);
          const ending = turnEnd(rest, !turnLive);
          // A running turn's state rows say what the work list and composer
          // already say; only a wait on a background job is worth a line.
          const blocks = threadBlocks(
            rest.filter(
              (it) =>
                it !== ending?.marker &&
                !(isLiveTurnNotice(it) && !(it === last && it.kind === "notice" && it.turn?.state === "waiting_job")),
            ),
          );
          if (turnLive) workingTail = blocks.at(-1)?.kind === "work";
          return (
            <section key={turn[0].id} className="chat-turn">
              {turn.slice(0, lead).map((item) => (
                <Item key={item.id} item={item} hooks={hooks} thread />
              ))}
              {(blocks.length > 0 || ending) && <TurnAuthor />}
              {blocks.map((block, b) =>
                block.kind === "work" ? (
                  <WorkGroup
                    key={`work-${block.id}`}
                    block={block}
                    turnLive={turnLive}
                    tail={b === blocks.length - 1}
                    hooks={hooks}
                  />
                ) : (
                  <Item key={block.item.id} item={block.item} hooks={hooks} thread />
                ),
              )}
              {ending && <TurnEndLine end={ending.end} hooks={hooks} />}
            </section>
          );
        })}
        {/* A running work list already says it is working. */}
        {working && !workingTail && (!liveTail || stale) && <WorkingIndicator last={last} />}
      </div>
    );
  }

  return (
    <div className="chat-column mx-auto w-full max-w-4xl space-y-3 px-3.5 py-4">
      {turns.map((turn) => (
        <div key={turn[0].id} className="chat-turn space-y-2">
          {turn.map((item) => (
            <Item key={item.id} item={item} hooks={hooks} />
          ))}
        </div>
      ))}
      {working && (!liveTail || stale) && <WorkingIndicator last={last} />}
    </div>
  );
}

type WorkBlock = Extract<ThreadBlock, { kind: "work" }>;

/**
 * A run of quiet tool work as one disclosure line: "✓ Worked through 10 steps
 * 2 lists · 6 reads · 2 commands". Open while its turn runs (the newest step
 * live), folded once the turn is done; either way a click toggles it.
 */
function WorkGroup({
  block,
  turnLive,
  tail,
  hooks,
}: {
  block: WorkBlock;
  turnLive: boolean;
  tail: boolean;
  hooks?: TranscriptHooks;
}) {
  const [userOpen, setUserOpen] = useState<boolean | null>(null);
  const open = userOpen ?? turnLive;
  const working = turnLive && tail;
  const { steps, items } = block;
  const settled = steps.every((s) => s.result);
  const stopped = steps.some((s) => s.interrupted && !s.result);
  const count = steps.length;
  const newest = items[items.length - 1];
  const live = (it: TranscriptItem) =>
    working &&
    it === newest &&
    ((it.kind === "tool" && !it.result && !it.interrupted) || (it.kind === "thinking" && it.streaming));

  return (
    <div className="chat-work" data-working={working || undefined}>
      <button
        type="button"
        className="chat-work-head"
        aria-expanded={open}
        onClick={() => setUserOpen(!open)}
      >
        <ChevronDown size={14} aria-hidden="true" className={`chat-work-chevron ${open ? "" : "-rotate-90"}`} />
        {working ? (
          <span className="chat-work-ember ember" aria-hidden="true" />
        ) : (
          <span className="chat-work-glyph" data-state={stopped ? "stopped" : settled ? "done" : "running"} aria-hidden="true">
            {stopped ? "–" : settled ? "✓" : "…"}
          </span>
        )}
        <span className="chat-work-title">
          {working ? `Working · step ${count}` : `Worked through ${count} ${count === 1 ? "step" : "steps"}`}
        </span>
        <span className="chat-work-counts">{workSummary(steps)}</span>
      </button>
      {open && (
        <ol className="chat-work-rows">
          {items.map((it) =>
            it.kind === "tool" ? (
              <WorkRow key={it.id} item={it} live={live(it)} hooks={hooks} />
            ) : it.kind === "thinking" ? (
              <ThinkingRow key={it.id} item={it} live={live(it)} />
            ) : null,
          )}
        </ol>
      )}
    </div>
  );
}

/** What a step acted on: a path, a command, a URL or a pattern. */
function stepTarget(call: ToolCall): string {
  const a = args(call);
  const browse = [str(a.action), str(a.url) || str(a.selector)].filter(Boolean).join(" ");
  return (
    str(a.path) || str(a.command) || str(a.url) || str(a.pattern) || browse ||
    (call.Name === "plan" && a.node !== undefined ? `#${a.node} ${str(a.status)}`.trim() : "") ||
    argsPreview(call, 120)
  );
}

/**
 * One step in the work list: the tool, what it touched, and the agent's own
 * note for it. Its output stays hidden until you click the row.
 */
const WorkRow = memo(function WorkRow({
  item,
  live,
  hooks,
}: {
  item: ToolTranscriptItem;
  live: boolean;
  hooks?: TranscriptHooks;
}) {
  const [open, setOpen] = useState(false);
  const { call, result } = item;
  const a = args(call);
  const target = stepTarget(call);
  const description = str(a.description);
  const report = call.Name === "bash" ? trimJobReport(result?.Content.trimEnd() ?? "") : null;
  const output = (report ? report.text : result?.Content.trimEnd()) ?? "";
  const jobId = call.Name === "bash"
    ? (result ? (detailsJob(result) ?? report?.job) : jobFromDetails(item.liveDetails))
    : undefined;
  const command = str(a.command);
  const note = item.composing && !result
    ? `preparing${item.composing.bytes > 0 ? ` · ${fmtBytes(item.composing.bytes)}` : ""}`
    : item.interrupted && !result ? "stopped" : "";
  const canOpen = !!result || !!jobId;

  return (
    <li className="chat-work-row" data-live={live || undefined}>
      <button
        type="button"
        className="chat-work-step"
        aria-expanded={canOpen ? open : undefined}
        disabled={!canOpen}
        onClick={() => setOpen(!open)}
        title={target}
      >
        <span className="chat-work-verb">{call.Name}</span>
        <span className="chat-work-target">{target}</span>
        {description && <span className="chat-work-note">{description}</span>}
        {note && <span className="chat-work-note">{note}</span>}
      </button>
      {open && canOpen && (
        <div className="chat-work-output">
          <pre>{output || "(no output)"}</pre>
          {(jobId || call.Name === "ls" || call.Name === "fetch") && (
            <div className="chat-work-actions">
              {jobId && hooks?.onOpenTerminal && (
                <button
                  type="button"
                  className="chat-text-action"
                  title="Open as terminal tab"
                  onClick={() => hooks.onOpenTerminal?.({ kind: "job", job: jobId, command: command || argsPreview(call) })}
                >
                  Open in terminal
                </button>
              )}
              {call.Name === "ls" && result && hooks?.onOpenSurface && (
                <button
                  type="button"
                  className="chat-text-action"
                  onClick={() => hooks.onOpenSurface?.(dirSurface(str(a.path) || "."))}
                >
                  Browse {str(a.path) || "."}
                </button>
              )}
              {call.Name === "fetch" && str(a.url) && (
                <a className="chat-text-action" href={str(a.url)} target="_blank" rel="noreferrer">
                  Open page
                </a>
              )}
            </div>
          )}
        </div>
      )}
    </li>
  );
});

/** The model's reasoning between steps, as a row whose text opens on click. */
const ThinkingRow = memo(function ThinkingRow({
  item,
  live,
}: {
  item: Extract<TranscriptItem, { kind: "thinking" }>;
  live: boolean;
}) {
  const [open, setOpen] = useState(false);
  const text = item.text.trim();
  return (
    <li className="chat-work-row" data-live={live || undefined}>
      <button type="button" className="chat-work-step" aria-expanded={open} onClick={() => setOpen(!open)}>
        <span className="chat-work-verb">think</span>
        <span className="chat-work-target chat-work-prose">{firstLine(text)}</span>
      </button>
      {open && (
        <div className="chat-work-output">
          <p>{text}</p>
        </div>
      )}
    </li>
  );
});

const BUDGET_LABEL = { max_steps: "the step budget", length_limit: "the response length limit" };

/**
 * How the turn ended, as one quiet line under it: "Answered · 10 steps" with
 * Copy and /canvas, "Stopped by you · 4 steps", or a failure in the danger
 * colour with its reason and Retry when the turn can be re-run.
 */
function TurnEndLine({ end, hooks }: { end: TurnEnd; hooks?: TranscriptHooks }) {
  const steps = end.steps > 0 ? ` · ${end.steps} ${end.steps === 1 ? "step" : "steps"}` : "";
  switch (end.kind) {
    case "answered":
      return (
        <div className="chat-turn-end">
          <span className="chat-turn-end-state">Answered{steps}</span>
          {end.answer && <CopyText text={end.answer} label="Copy answer" />}
          {hooks?.onCanvas && (
            <button
              type="button"
              className="chat-text-action"
              title="Put /canvas in the composer to export this session"
              onClick={hooks.onCanvas}
            >
              /canvas
            </button>
          )}
        </div>
      );
    case "stopped":
      return (
        <div className="chat-turn-end">
          <span className="chat-turn-end-state">Stopped by you{steps}</span>
        </div>
      );
    case "budget":
      return (
        <div className="chat-turn-end">
          <span className="chat-turn-end-state">Stopped at {BUDGET_LABEL[end.limit]}{steps}</span>
          <span className="chat-turn-end-advice">Review the work so far before giving a new instruction.</span>
        </div>
      );
    case "cut":
      return (
        <div className="chat-turn-end">
          <span className="chat-turn-end-state">
            {end.state === "crash" ? "Ended without a recorded outcome before restart" : "Interrupted"}
            {end.reason && end.state !== "crash" ? ` (${end.reason})` : ""}
            {steps}
          </span>
          <span className="chat-turn-end-advice">Check any prior tool or job effects before giving a new instruction.</span>
        </div>
      );
    case "failed": {
      const error = end.error;
      const reason = firstLine(end.reason);
      const retry = error?.retryable && hooks?.onRetry ? () => hooks.onRetry?.(error.id) : undefined;
      const provider = error?.category === "provider" && !error.retryable ? hooks?.onConfigureProvider : undefined;
      return (
        <div className="chat-turn-end" data-failed role={error ? "alert" : undefined}>
          <span className="chat-turn-end-state" title={end.reason || undefined}>
            ✕ Failed{steps}{reason && ` · ${reason}`}
          </span>
          {retry && (
            <button
              type="button"
              className="chat-text-action"
              disabled={!hooks?.canRetry}
              title={hooks?.canRetry ? "Resend the last message" : "Reconnecting…"}
              onClick={retry}
            >
              Retry
            </button>
          )}
          {provider && (
            <button type="button" className="chat-text-action" title="Open Provider settings" onClick={provider}>
              Provider settings
            </button>
          )}
        </div>
      );
    }
  }
}

/** Who speaks for the rest of the turn: the bison and "bydlak", once. */
function TurnAuthor() {
  return (
    <div className="chat-turn-author">
      <ChatMark /> <strong>bydlak</strong>
    </div>
  );
}

/** Split the flat item list into turns: every user message starts a new
 *  group (a leading group without one holds any pre-prompt items). */
function groupTurns(items: TranscriptItem[]): TranscriptItem[][] {
  const turns: TranscriptItem[][] = [];
  for (const item of items) {
    if (item.kind === "user" || turns.length === 0) turns.push([item]);
    else turns[turns.length - 1].push(item);
  }
  return turns;
}

/** How long a streaming tail may go without growing before it counts as
 *  stalled — long enough to ignore normal between-token pauses, short enough
 *  that a tool-argument gap doesn't read as a freeze. */
const STALE_TAIL_MS = 1000;

/**
 * Whether the live tail has stopped producing output. While a turn is active
 * and the last item is a streaming assistant/thinking block, arm a timer that
 * fires once its text hasn't grown for STALE_TAIL_MS; every new delta (the
 * text changing) resets it, and a non-streaming tail clears it outright.
 */
function useStaleTail(last: TranscriptItem | undefined, working: boolean): boolean {
  const growing =
    last && (last.kind === "assistant" || last.kind === "thinking") && last.streaming
      ? last.text
      : null;
  const [stale, setStale] = useState(false);

  useEffect(() => {
    setStale(false);
    if (!working || growing === null) return;
    const id = window.setTimeout(() => setStale(true), STALE_TAIL_MS);
    return () => window.clearTimeout(id);
  }, [growing, working]);

  return stale;
}

/**
 * The between-steps heartbeat: the moment a prompt is sent (and again whenever
 * the model is deciding its next move with nothing streaming yet) a spinner
 * line keeps the page alive, the way Cursor never leaves a sent message
 * sitting in silence. The copy leans on what just happened — a fresh prompt is
 * "Planning next moves", a lull mid-turn is "Working".
 */
function WorkingIndicator({ last }: { last?: TranscriptItem }) {
  const label = !last || last.kind === "user" ? "Planning next moves" : "Working";
  return (
    <div className="flex items-center gap-2 py-0.5 text-muted">
      <Loader2 size={13} className="shrink-0 animate-spin text-faint" />
      <span>{label}</span>
    </div>
  );
}

/**
 * One transcript row, memoized: a streaming delta replaces only the growing
 * item in the array, so every other row keeps its identity and bails out
 * here instead of re-rendering the whole transcript per token. Requires the
 * `hooks` object to be referentially stable across deltas (ChatTab builds it
 * with useMemo over refs) — rebuilding it inline would defeat the memo.
 */
const Item = memo(function Item({
  item,
  hooks,
  thread = false,
}: {
  item: TranscriptItem;
  hooks?: TranscriptHooks;
  thread?: boolean;
}) {
  switch (item.kind) {
    case "user":
      return (
        <UserItem
          item={item}
          thread={thread}
          edit={hooks?.edit}
          onOpenSurface={hooks?.onOpenSurface}
          anchors={hooks?.anchors}
          onBranch={hooks?.onBranch}
          onOpenBranch={hooks?.onOpenBranch}
          onResolveBranch={hooks?.onResolveBranch}
          onDiscardBranch={hooks?.onDiscardBranch}
        />
      );

    case "assistant":
      return (
        <div className={`group/msg min-w-0 break-words ${thread ? "chat-prose" : "py-1"}`}>
          {!thread && (
            <div className="mb-1.5 flex items-center gap-2 text-[12px] font-semibold text-bright">
              <ChatMark /> bydlak
            </div>
          )}
          <BranchableText
            seq={item.seq}
            text={item.text}
            anchors={hooks?.anchors}
            onBranch={item.streaming ? undefined : hooks?.onBranch}
            onOpenBranch={hooks?.onOpenBranch}
            onResolveBranch={hooks?.onResolveBranch}
            onDiscardBranch={hooks?.onDiscardBranch}
          >
            <Markdown content={item.text} streaming={item.streaming} />
          </BranchableText>
          {item.images && item.images.length > 0 && (
            <PartImages
              parts={item.images}
              className="max-h-96 max-w-full rounded-md border border-line/60"
              wrap="mt-2 flex flex-wrap gap-2"
            />
          )}
          {item.citations && item.citations.length > 0 && (
            <SourcesStrip citations={item.citations} />
          )}
          {!thread && !item.streaming && item.stopReason && item.stopReason !== "answered" && (
            <div className="mt-1 text-[12px] text-warn">
              stopped: {item.stopReason}
            </div>
          )}
          {!item.streaming && item.text.trim() && (
            <div className="mt-1 flex justify-end opacity-0 group-hover/msg:opacity-100 focus-within:opacity-100 pointer-coarse:opacity-100">
              <CopyButton text={item.text} title="Copy message" />
            </div>
          )}
        </div>
      );

    case "thinking":
      return <ThinkingBlock item={item} />;

    case "tool":
      return <ToolItem item={item} hooks={hooks} />;

    case "subagent": {
      const child = hooks?.children?.[item.session];
      return (
        <SubagentChip
          label={item.label}
          status={child ? childActivity(child) : ""}
          running={child?.turnActive ?? false}
          failed={false}
          onOpen={
            hooks?.onOpenChild
              ? () => hooks.onOpenChild?.(item.session, item.label)
              : undefined
          }
        />
      );
    }

    case "queued":
      // A prompt from another door (a sibling browser
      // window on the same session) renders as the user speaking through it;
      // a same-door prompt queued behind a busy turn keeps the queue
      // acknowledgment. Seam connections tag prompts "web:<n>" — the counter
      // is meaningless to a person, so label the door, not the connection.
      if (item.origin) {
        return (
          <div className="flex justify-end py-1">
            <div className="max-w-[85%] rounded-md border border-line/70 bg-card px-3 py-2">
              <div className="mb-0.5 text-[10.5px] uppercase tracking-wider text-faint select-none">
                {`via ${item.origin?.startsWith("web:") ? "another window" : item.origin}`}
              </div>
              <div className="whitespace-pre-wrap break-words text-bright">{item.text}</div>
              <PartImages
                parts={item.parts}
                wrap="mt-2 flex flex-wrap gap-2"
                className="max-h-48 max-w-full rounded-md border border-line/60 object-contain"
              />
            </div>
          </div>
        );
      }
      return <div className="text-muted">Queued · {item.text}</div>;

    case "interrupted":
      if (thread) return <TurnEndLine end={{ kind: "stopped", steps: 0 }} hooks={hooks} />;
      return <div className="text-muted">Stopped</div>;

    case "notice":
      if (thread) {
        return (
          <div className="chat-notice" role={item.turn ? undefined : "status"}>
            {!item.turn && <Bell size={12} aria-hidden="true" />}
            <span>{item.text}</span>
          </div>
        );
      }
      // The agent's voice between turns (outbox): a scheduled firing or
      // finished background work speaking up, ambient like Cursor's rows.
      return (
        <div className="flex items-start gap-2 rounded-md border border-line/60 bg-card/60 px-3 py-2">
          <Bell size={12} className="mt-1 shrink-0 text-muted" />
          <span className="min-w-0 flex-1 whitespace-pre-wrap break-words text-text">
            {item.text}
          </span>
        </div>
      );

    case "error":
      if (thread) {
        return (
          <TurnEndLine end={{ kind: "failed", steps: 0, reason: item.message, error: item }} hooks={hooks} />
        );
      }
      return (
        <ErrorCard
          message={item.message}
          category={item.category}
          retryable={item.retryable}
          onRetry={hooks?.onRetry ? () => hooks.onRetry?.(item.id) : undefined}
          canRetry={hooks?.canRetry}
          onConfigureProvider={hooks?.onConfigureProvider}
        />
      );

    default: {
      const never: never = item;
      void never;
      return null;
    }
  }
});

/** The host of a citation URL, for a compact source label ("nytimes.com"). */
function citationHost(url: string): string {
  try {
    return new URL(url).hostname.replace(/^www\./, "");
  } catch {
    return url;
  }
}

/**
 * Web-search sources under an assistant message: a row of source chips the
 * provider grounded its answer on (OpenRouter's web_search annotations). The
 * search ran provider-side, so this is the only UI trace of it — there is no
 * tool card. Duplicate URLs collapse to one chip.
 */
function SourcesStrip({ citations }: { citations: Citation[] }) {
  const seen = new Set<string>();
  const unique = citations.filter((c) =>
    c.url && !seen.has(c.url) ? (seen.add(c.url), true) : false,
  );
  if (unique.length === 0) return null;
  return (
    <div className="mt-2 flex flex-wrap items-center gap-1.5">
      <Globe size={11} className="shrink-0 text-faint" />
      {unique.map((c, i) => (
        <a
          key={c.url}
          href={c.url}
          target="_blank"
          rel="noreferrer"
          title={c.title || c.url}
          className="max-w-[16rem] truncate rounded-full border border-line/60 bg-card/60 px-2 py-0.5 text-[11px] text-muted hover:text-bright"
        >
          <span className="text-faint">{i + 1}.</span> {c.title || citationHost(c.url)}
        </a>
      ))}
    </div>
  );
}

/** One reference line the composer spools per attached file (ChatTab's
 *  spoolAttachments — the formats must agree): name for the chip's label,
 *  workspace path for opening the spooled file in a panel. */
const ATTACH_LINE = /^Attached file "([^"]+)": `([^`]+)`$/;

interface AttachedFile {
  name: string;
  path: string;
}

/**
 * Pull the attachment reference lines out of a user message so the card can
 * render them as file chips instead of raw text. Parsing the persisted text
 * (rather than carrying structure) keeps replayed sessions identical to live
 * ones for free. Everything else stays as the typed body.
 */
function splitAttachments(text: string): { body: string; files: AttachedFile[] } {
  if (!text.includes("Attached file ")) return { body: text, files: [] };
  const files: AttachedFile[] = [];
  const rest: string[] = [];
  for (const line of text.split("\n")) {
    const m = ATTACH_LINE.exec(line);
    if (m) files.push({ name: m[1], path: m[2] });
    else rest.push(line);
  }
  return { body: rest.join("\n").trim(), files };
}

export function promptTitle(text: string): string {
  const { body, files } = splitAttachments(text);
  return body.trim().split("\n", 1)[0] || files[0]?.name || "";
}

/** The chips themselves: filename rows that open the spooled file in a
 *  surface panel beside the chat (the same viewer show and diffs use). */
function AttachmentChips({
  files,
  onOpenSurface,
}: {
  files: AttachedFile[];
  onOpenSurface?: (surface: Surface) => void;
}) {
  if (files.length === 0) return null;
  return (
    <div
      className="flex flex-wrap gap-1.5"
      // The card's double-click opens edit mode; a fast double-click on a
      // chip should just open the file, not both.
      onDoubleClick={(e) => e.stopPropagation()}
    >
      {files.map((f) => (
        <button
          key={f.path}
          type="button"
          disabled={!onOpenSurface}
          onClick={() =>
            onOpenSurface?.({ ...fileSurface(f.path), title: f.name })
          }
          title={onOpenSurface ? `Open ${f.path}` : f.path}
          className={`flex items-center gap-1 rounded-md border border-line bg-canvas/60 px-2 py-0.5 text-[11.5px] text-muted transition-colors ${
            onOpenSurface ? "cursor-pointer hover:border-accent/50 hover:text-text" : ""
          }`}
        >
          <FileText size={11} className="shrink-0 text-faint" />
          <span className="max-w-[220px] truncate">{f.name}</span>
        </button>
      ))}
    </div>
  );
}

/**
 * A past prompt. Sticky like Cursor: the card pins to the top of the scroll
 * area while its turn streams beneath it; the next prompt displaces it. The
 * full-bleed canvas wrapper masks content scrolling past behind the card's
 * rounded corners.
 *
 * With edit hooks, double-clicking (or the hover pencil) turns the card into
 * an inline composer — submitting forks the session at this message and
 * resubmits the edited text (Cursor's edit-a-previous-turn). Works mid-turn
 * too: the fork cancels the in-flight turn, like Cursor's checkpoint restore.
 */
/**
 * A prompt's text, clamped so a wall of text can't dominate the viewport. The
 * user card is sticky — it pins to the top while its turn streams beneath it —
 * so a very long prompt would otherwise paper over the agent's work below.
 * Past the height cap we clamp with a fade and a "Show more" toggle; short
 * prompts render untouched (no measuring artifact, no toggle).
 */
function CollapsiblePromptBody({ body }: { body: string }) {
  const ref = useRef<HTMLDivElement>(null);
  const [overflows, setOverflows] = useState(false);
  const [expanded, setExpanded] = useState(false);

  // Re-measure on text change (an inline edit can grow or shrink the prompt).
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    setOverflows(el.scrollHeight > PROMPT_COLLAPSED_MAX_PX + 8);
  }, [body]);

  const clamped = overflows && !expanded;
  return (
    <div className="space-y-1">
      <div className="relative">
        <div
          ref={ref}
          className="overflow-hidden whitespace-pre-wrap break-words"
          style={clamped ? { maxHeight: PROMPT_COLLAPSED_MAX_PX } : undefined}
        >
          {body}
        </div>
        {clamped && (
          <div className="pointer-events-none absolute inset-x-0 bottom-0 h-10 bg-gradient-to-t from-card to-transparent" />
        )}
      </div>
      {overflows && (
        <button
          type="button"
          onClick={(e) => {
            e.stopPropagation();
            setExpanded((v) => !v);
          }}
          className="flex cursor-pointer items-center gap-1 text-[12px] text-muted transition-colors hover:text-text"
        >
          {expanded ? "Show less" : "Show more"}
          <ChevronDown
            size={12}
            className={`text-faint transition-transform ${expanded ? "rotate-180" : ""}`}
          />
        </button>
      )}
    </div>
  );
}

/** Height cap for a collapsed prompt card, in px (~10 lines of prose). */
const PROMPT_COLLAPSED_MAX_PX = 220;

/**
 * Wraps a message's prose so the user can highlight any span and open an
 * anchored sub-discussion about it (discussion branching). On a mouse-up that
 * leaves a non-empty selection inside this block, a floating "Discuss" button
 * appears at the selection; clicking it fires onBranch with the rune offsets of
 * the selection within the block's text and the selected text itself.
 *
 * When this message already has resolved/open branch anchors (matched by seq),
 * a quiet strip beneath it lists them: each chip reopens the child discussion,
 * and an accepted one shows its merged conclusion on hover.
 *
 * Branching is disabled (children render plainly) when onBranch is absent —
 * read-only panels, live streaming messages, and items with no known seq.
 */
function BranchableText({
  seq,
  text,
  anchors,
  onBranch,
  onOpenBranch,
  onResolveBranch,
  onDiscardBranch,
  children,
}: {
  seq?: number;
  text: string;
  anchors?: BranchAnchorView[];
  onBranch?: (
    seq: number,
    start: number,
    end: number,
    quote: string,
    message: string,
  ) => void;
  onOpenBranch?: (child: string, quote: string) => void;
  onResolveBranch?: (anchor: BranchAnchorView) => void;
  onDiscardBranch?: (child: string) => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [sel, setSel] = useState<{ x: number; y: number; quote: string } | null>(
    null,
  );
  // A message is branchable as soon as it can take a highlight — we no longer
  // require a known seq up front. Freshly-streamed items have no seq until a
  // replay assigns one, so gating on seq hid the Discuss button until a refresh.
  // When seq is unknown we pass -1; ChatTab.onBranch resolves the real seq from
  // the persisted log at branch time (the same way resubmitEdit does for edits).
  const branchable = onBranch !== undefined;
  const mine = (anchors ?? []).filter(
    (a) => a.seq === seq && a.status !== "discarded",
  );

  const clear = () => setSel(null);

  const onMouseUp = () => {
    if (!branchable) return;
    const s = window.getSelection();
    if (!s || s.isCollapsed || s.rangeCount === 0) {
      clear();
      return;
    }
    const root = ref.current;
    if (!root) return;
    const range = s.getRangeAt(0);
    // The selection must lie inside THIS message's prose, not span others.
    if (!root.contains(range.commonAncestorContainer)) {
      clear();
      return;
    }
    const quote = s.toString().trim();
    if (!quote) {
      clear();
      return;
    }
    const rect = range.getBoundingClientRect();
    const host = root.getBoundingClientRect();
    setSel({
      x: rect.left - host.left + rect.width / 2,
      y: rect.top - host.top,
      quote,
    });
  };

  const doBranch = () => {
    if (!sel) return;
    // Best-effort rune offsets of the quote within the block text; the Quote
    // itself is the display source of truth (the kernel freezes it on the log).
    // The full block text is the containing message — the branch's scope.
    const idx = text.indexOf(sel.quote);
    const start = idx >= 0 ? idx : 0;
    const end = idx >= 0 ? idx + sel.quote.length : sel.quote.length;
    // seq -1 means "unknown" (a freshly-streamed message not yet replayed);
    // ChatTab resolves the real log seq from the message text at branch time.
    onBranch?.(seq ?? -1, start, end, sel.quote, text);
    window.getSelection()?.removeAllRanges();
    clear();
  };

  return (
    <div className="relative" ref={ref} onMouseUp={branchable ? onMouseUp : undefined}>
      {children}
      {sel && (
        <div
          className="absolute z-20 -translate-x-1/2 -translate-y-full pb-1"
          style={{ left: sel.x, top: sel.y }}
        >
          <button
            type="button"
            onMouseDown={(e) => e.preventDefault()}
            onClick={doBranch}
            className="flex cursor-pointer items-center gap-1 rounded-md border border-line bg-card px-2 py-1 text-[12px] font-medium text-bright shadow-md hover:bg-hover"
          >
            <GitBranch size={12} className="text-accent" />
            Discuss
          </button>
        </div>
      )}
      {mine.length > 0 && (
        <div className="mt-1 flex flex-wrap items-center gap-1.5">
          {mine.map((a) => (
            <span key={a.child} className="flex max-w-full items-center">
              <button
                type="button"
                onClick={() => onOpenBranch?.(a.child, a.quote)}
                title={
                  a.status === "accepted"
                    ? `Discussed · merged: ${a.summary ?? ""}`
                    : "Open sub-discussion"
                }
                className={`flex max-w-full cursor-pointer items-center gap-1 rounded border px-1.5 py-0.5 text-[11px] ${
                  a.status === "accepted"
                    ? "border-accent/40 bg-accent/10 text-accent"
                    : "border-line/70 bg-panel text-muted hover:text-text"
                }`}
              >
                {a.status === "accepted" ? (
                  <Check size={11} />
                ) : (
                  <MessageSquareQuote size={11} />
                )}
                <span className="truncate">
                  {a.status === "accepted" ? "discussed" : "discussing"}: “
                  {a.quote.length > 32 ? a.quote.slice(0, 32) + "…" : a.quote}”
                </span>
              </button>
              {a.status === "open" && onResolveBranch && (
                <button
                  type="button"
                  onClick={() => onResolveBranch(a)}
                  title="Bring this discussion back to the main thread"
                  className="ml-1 cursor-pointer rounded border border-accent/40 bg-accent/10 px-1.5 py-0.5 text-[11px] text-accent hover:bg-accent/20"
                >
                  Accept…
                </button>
              )}
              {a.status === "open" && onDiscardBranch && (
                <button
                  type="button"
                  onClick={() => onDiscardBranch(a.child)}
                  title="Discard this side-discussion (nothing is merged back)"
                  className="ml-1 cursor-pointer rounded border border-line/70 bg-panel px-1.5 py-0.5 text-[11px] text-muted hover:border-red/40 hover:text-red"
                >
                  Discard
                </button>
              )}
            </span>
          ))}
        </div>
      )}
    </div>
  );
}

function UserItem({
  item,
  thread,
  edit,
  onOpenSurface,
  anchors,
  onBranch,
  onOpenBranch,
  onResolveBranch,
  onDiscardBranch,
}: {
  item: Extract<TranscriptItem, { kind: "user" }>;
  thread?: boolean;
  edit?: TranscriptEditHooks;
  onOpenSurface?: (surface: Surface) => void;
  anchors?: BranchAnchorView[];
  onBranch?: (
    seq: number,
    start: number,
    end: number,
    quote: string,
    message: string,
  ) => void;
  onOpenBranch?: (child: string, quote: string) => void;
  onResolveBranch?: (anchor: BranchAnchorView) => void;
  onDiscardBranch?: (child: string) => void;
}) {
  const editing = edit?.editingId === item.id;
  const { body, files } = splitAttachments(item.text);
  const prose = body && (
    <BranchableText
      seq={item.seq}
      text={body}
      anchors={anchors}
      onBranch={onBranch}
      onOpenBranch={onOpenBranch}
      onResolveBranch={onResolveBranch}
      onDiscardBranch={onDiscardBranch}
    >
      <CollapsiblePromptBody body={body} />
    </BranchableText>
  );
  if (thread) {
    // No time is recorded per message, so the line under the bubble carries
    // only who spoke and what you can do with it.
    return (
      <div className="chat-user">
        {editing && edit ? (
          <UserEditCard item={item} edit={edit} />
        ) : (
          <>
            <div
              onDoubleClick={edit?.canEdit ? () => edit.onStart(item.id) : undefined}
              title={edit?.canEdit ? "Double-click to edit and resubmit from here" : undefined}
              className="chat-user-bubble"
            >
              <AttachmentChips files={files} onOpenSurface={onOpenSurface} />
              {prose}
              <UserAttachments parts={item.parts} />
            </div>
            <div className="chat-user-meta">
              <span>You</span>
              {edit?.canEdit && (
                <button type="button" onClick={() => edit.onStart(item.id)} className="chat-text-action">
                  Edit and resubmit
                </button>
              )}
              <CopyText text={item.text} label="Copy message" />
            </div>
          </>
        )}
      </div>
    );
  }
  return (
    <div className="sticky top-0 z-10 -mx-3.5 bg-canvas px-3.5 pt-1 pb-1">
      {editing && edit ? (
        <UserEditCard item={item} edit={edit} />
      ) : (
        <div
          onDoubleClick={
            edit?.canEdit ? () => edit.onStart(item.id) : undefined
          }
          title={edit?.canEdit ? "Double-click to edit and resubmit from here" : undefined}
          className="relative min-w-0 space-y-1.5 rounded-lg border border-line bg-card px-3 py-2 text-bright"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-[12px] font-semibold">You</span>
            {edit?.canEdit && (
              <button
                type="button"
                onClick={() => edit.onStart(item.id)}
                className="chat-quiet-action"
              >
                <Pencil size={12} /> Edit and resubmit
              </button>
            )}
          </div>
          <AttachmentChips files={files} onOpenSurface={onOpenSurface} />
          {prose}
          <UserAttachments parts={item.parts} />
        </div>
      )}
    </div>
  );
}

/** A text action that copies, then says "Copied" (or that the browser
 *  blocked it) for a moment. */
function CopyText({ text, label }: { text: string; label: string }) {
  const { state, copy, reset } = useClipboard();
  useEffect(() => {
    if (state === "idle") return;
    const id = window.setTimeout(reset, 1500);
    return () => window.clearTimeout(id);
  }, [state, reset]);
  return (
    <button type="button" className="chat-text-action" aria-label={label} onClick={() => void copy(text)}>
      {state === "ok" ? "Copied" : state === "blocked" ? "Copy blocked" : "Copy"}
    </button>
  );
}

/** The user card in edit mode: Enter resubmits (forking here), Esc cancels. */
function UserEditCard({
  item,
  edit,
}: {
  item: Extract<TranscriptItem, { kind: "user" }>;
  edit: TranscriptEditHooks;
}) {
  const [draft, setDraft] = useState(item.text);
  const taRef = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    const ta = taRef.current;
    if (!ta) return;
    ta.focus();
    ta.setSelectionRange(ta.value.length, ta.value.length);
  }, []);

  // Autosize to content so the whole message stays visible while editing.
  useAutosize(taRef, draft);

  const submit = () => {
    if (draft.trim()) edit.onSubmit(item.id, draft);
  };

  return (
    <div className="rounded-lg border border-accent/50 bg-card px-3 py-2 text-bright ring-1 ring-accent/30">
      <textarea
        ref={taRef}
        value={draft}
        onChange={(e) => setDraft(e.target.value)}
        aria-label="Edit message"
        onKeyDown={(e) => {
          if (e.nativeEvent.isComposing) return;
          if (e.key === "Enter" && !e.shiftKey) {
            e.preventDefault();
            submit();
          }
          if (e.key === "Escape") {
            e.preventDefault();
            edit.onCancel();
          }
        }}
        rows={1}
        className="block w-full resize-none bg-transparent leading-relaxed text-bright outline-none"
      />
      <UserAttachments parts={item.parts} />
      <div className="mt-1.5 flex items-center justify-between">
        <span className="text-[11px] text-faint select-none">
          resubmits from here — the turns below are discarded
        </span>
        <span className="flex items-center gap-1.5">
          <button
            type="button"
            onClick={edit.onCancel}
            title="Cancel (esc)"
            className="cursor-pointer rounded-md border border-line px-2 py-0.5 text-[12px] text-muted transition-colors hover:text-text"
          >
            Cancel
          </button>
          <button
            type="button"
            onClick={submit}
            disabled={!draft.trim()}
            title="Resubmit (enter)"
            className="cursor-pointer rounded-md bg-btn px-2 py-0.5 text-[12px] font-medium text-canvas transition-opacity hover:opacity-90 disabled:cursor-default disabled:opacity-30"
          >
            Send
          </button>
        </span>
      </div>
    </div>
  );
}

function UserAttachments({ parts }: { parts?: ContentBlock[] }) {
  return (
    <PartImages
      parts={parts}
      wrap="mt-2 flex flex-wrap gap-2"
      className="max-h-48 max-w-full rounded-md border border-line/60 object-contain"
    />
  );
}

/**
 * The model's reasoning as Cursor renders it: a quiet `Thinking ⌄` header
 * over dim prose, collapsible once you've
 * read enough. Always expanded while streaming so thought scrolls live.
 */
function ThinkingBlock({
  item,
}: {
  item: Extract<TranscriptItem, { kind: "thinking" }>;
}) {
  const [collapsed, setCollapsed] = useState(false);
  const open = item.streaming || !collapsed;

  return (
    <div className="py-0.5">
      <button
        type="button"
        onClick={() => setCollapsed(!collapsed)}
        className="flex cursor-pointer items-center gap-1 text-muted transition-colors hover:text-text"
      >
        <span>Thinking</span>
        <ChevronDown
          size={13}
          className={`text-faint transition-transform ${open ? "" : "-rotate-90"}`}
        />
      </button>
      {open && (
        <div className="mt-1 whitespace-pre-wrap break-words text-muted">
          {item.text.trim()}
        </div>
      )}
    </div>
  );
}

type ToolTranscriptItem = Extract<TranscriptItem, { kind: "tool" }>;

/** Route each tool to its Cursor-style rendering. */
function ToolItem({ item, hooks }: { item: ToolTranscriptItem; hooks?: TranscriptHooks }) {
  // The turn died (stop or error) before this call's result arrived: no
  // result is coming, so render a settled "stopped" row, never a spinner.
  if (item.interrupted && !item.result) return <StoppedToolRow item={item} />;
  // Still streaming its arguments in: a write/edit grows its diff card live
  // (the file body appearing line by line, Cursor-style); everything else
  // shows the lightweight composing row until the finished call lands.
  if (item.composing && !item.result) {
    if (item.call.Name === "write" || item.call.Name === "edit") {
      return <DiffCard item={item} hooks={hooks} />;
    }
    return <ComposingRow item={item} />;
  }
  switch (item.call.Name) {
    case "bash":
      return <TerminalCard item={item} hooks={hooks} />;
    case "edit":
    case "write":
      return <DiffCard item={item} hooks={hooks} />;
    case "plan":
      return <PlanItem item={item} hooks={hooks} />;
    case "delegate":
      return <DelegateChip item={item} hooks={hooks} />;
    case "show":
      return <ShowChip item={item} hooks={hooks} />;
    case "remember":
      return <MemoryCard item={item} />;
    case "ask":
      return <AskCard item={item} />;
    case "fetch":
      return <FetchRow item={item} />;
    case "search_code":
      return <SearchCodeRow item={item} hooks={hooks} />;
    case "outline":
    case "find_symbol":
      return <SymbolRow item={item} />;
    case "grep":
    case "find":
      return <GrepRow item={item} hooks={hooks} />;
    case "ls": {
      // The listed directory opens as a browser tab — same reference the
      // Files button and show-on-a-folder use.
      const path = str(args(item.call).path) || ".";
      const open =
        item.result && !item.result.IsError && hooks?.onOpenSurface
          ? () => hooks.onOpenSurface?.(dirSurface(path))
          : undefined;
      return <SummaryRow item={item} onArg={open} argTitle={`Browse ${path}`} />;
    }
    default:
      return <SummaryRow item={item} />;
  }
}

/** A present-tense label for a call whose arguments are still streaming in. */
function composingVerb(name: string): string {
  switch (name) {
    case "write":
      return "Writing";
    case "edit":
      return "Editing";
    default:
      return "Preparing";
  }
}

/** Bytes as a short human size — the streamed argument length, a stand-in for
 *  the artifact's size while it's still being composed. */
function fmtBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

/** What a cut-off call was doing, for its settled "stopped" row. */
function stoppedLabel(call: ToolCall): { verb: string; arg: string } {
  switch (call.Name) {
    case "bash":
      return { verb: "Running", arg: str(args(call).command) };
    case "write":
    case "edit":
      return { verb: composingVerb(call.Name), arg: basename(str(args(call).path)) };
    default:
      return summary(call);
  }
}

/**
 * A call the turn abandoned (interrupted mid-stream or mid-run): the quiet
 * settled row that replaces its spinner — what it was doing, then "stopped".
 */
function StoppedToolRow({ item }: { item: ToolTranscriptItem }) {
  const { verb, arg } = stoppedLabel(item.call);
  return (
    <div className="flex min-w-0 items-center gap-1.5 text-muted">
      <X size={12} className="shrink-0 text-faint" />
      <span className="shrink-0">{verb}</span>
      {arg && (
        <span className="truncate font-mono text-[11.5px] text-muted/80">{arg}</span>
      )}
      <span className="shrink-0 text-faint">— stopped</span>
    </div>
  );
}

/**
 * A tool call whose arguments are still streaming — the live "composing" card
 * that fills the gap a big call (a canvas's whole HTML body) would otherwise
 * leave silent: a spinner, a present-tense verb, and the bytes so far ticking
 * up. It becomes the call's real card (diff, terminal, …) the moment the
 * finished call lands.
 */
function ComposingRow({ item }: { item: ToolTranscriptItem }) {
  const bytes = item.composing?.bytes ?? 0;
  return (
    <div className="flex min-w-0 items-center gap-1.5 text-muted">
      <Loader2 size={12} className="shrink-0 animate-spin text-faint" />
      <span className="shrink-0">{composingVerb(item.call.Name)}</span>
      {bytes > 0 && (
        <span className="shrink-0 font-mono text-[11px] text-faint">{fmtBytes(bytes)}</span>
      )}
    </div>
  );
}

/* ------------------------------------------------------------------ */
/* Ask: the question form in the transcript. While it runs the live    */
/* panel above the composer collects answers; this row is the durable  */
/* record — each prompt with the answer the user gave.                 */
/* ------------------------------------------------------------------ */

type AskQuestionArg = {
  id?: string;
  prompt?: string;
  options?: { id?: string; label?: string }[];
};

type AskAnswer = {
  question_id?: string;
  selected_ids?: string[];
  other_text?: string;
};

type AskDetails = {
  answers?: AskAnswer[];
  details?: string;
  skipped?: boolean;
};

function askDetails(item: ToolTranscriptItem): AskDetails {
  const d = item.result?.Details;
  return typeof d === "object" && d !== null ? (d as AskDetails) : {};
}

/** The labels the user chose for one question, "their own words" included. */
function askAnswerText(q: AskQuestionArg, answers: AskAnswer[]): string {
  const a = answers.find((x) => x.question_id === q.id);
  if (!a) return "";
  const labels = (a.selected_ids ?? []).map(
    (id) => q.options?.find((o) => o.id === id)?.label ?? id,
  );
  if (a.other_text) labels.push(a.other_text);
  return labels.join(", ");
}

function AskCard({ item }: { item: ToolTranscriptItem }) {
  const running = !item.result;
  const failed = item.result?.IsError ?? false;
  const a = args(item.call);
  const qs = Array.isArray(a.questions) ? (a.questions as AskQuestionArg[]) : [];
  const d = askDetails(item);

  return (
    <div className="rounded-md border border-line/60 bg-card/60 px-3 py-2">
      <div className="flex items-center gap-1.5">
        <CircleHelp size={12} className="shrink-0 text-muted" />
        <span className="text-[11px] font-medium uppercase tracking-wider text-faint">
          Questions
        </span>
        <span className="flex-1" />
        {running && (
          <Loader2 size={12} className="shrink-0 animate-spin text-faint" />
        )}
        {failed && <X size={12} className="shrink-0 text-red" />}
        {!running && !failed && d.skipped && (
          <span className="text-[11px] text-faint">skipped</span>
        )}
        {!running && !failed && !d.skipped && (
          <span className="flex items-center gap-1 text-[11px] text-faint">
            <Check size={12} className="shrink-0 text-green" />
            answered
          </span>
        )}
      </div>
      <div className="mt-1 space-y-1.5">
        {qs.map((q, i) => {
          const answer = askAnswerText(q, d.answers ?? []);
          return (
            <div key={q.id ?? i} className="min-w-0 text-[12.5px] leading-relaxed">
              <div className="break-words text-text">{q.prompt}</div>
              {answer && (
                <div className="break-words text-muted">↳ {answer}</div>
              )}
            </div>
          );
        })}
        {d.details && (
          <div className="break-words text-[12.5px] italic leading-relaxed text-muted">
            “{d.details}”
          </div>
        )}
      </div>
      {failed && item.result && (
        <div className="mt-1 truncate text-[11.5px] text-red/80">
          {item.result.Content.slice(0, ERROR_PREVIEW_MAX)}
        </div>
      )}
    </div>
  );
}

/**
 * A remember call as Cursor renders a saved memory: a quiet bordered card
 * with a caption row (icon + "Memory" + state) over the fact itself, instead
 * of a raw `remember fact=…` args dump.
 */
function MemoryCard({ item }: { item: ToolTranscriptItem }) {
  const running = !item.result;
  const failed = item.result?.IsError ?? false;
  const fact = str(args(item.call).fact);

  return (
    <div className="rounded-md border border-line/60 bg-card/60 px-3 py-2">
      <div className="flex items-center gap-1.5">
        <Brain size={12} className="shrink-0 text-muted" />
        <span className="text-[11px] font-medium uppercase tracking-wider text-faint">
          Memory
        </span>
        <span className="flex-1" />
        {running && (
          <Loader2 size={12} className="shrink-0 animate-spin text-faint" />
        )}
        {failed && <X size={12} className="shrink-0 text-red" />}
        {!running && !failed && (
          <span className="flex items-center gap-1 text-[11px] text-faint">
            <Check size={12} className="shrink-0 text-green" />
            saved
          </span>
        )}
      </div>
      <div className="mt-1 whitespace-pre-wrap break-words text-[12.5px] leading-relaxed text-text">
        {fact}
      </div>
      {failed && item.result && (
        <div className="mt-1 truncate text-[11.5px] text-red/80">
          {item.result.Content.slice(0, ERROR_PREVIEW_MAX)}
        </div>
      )}
    </div>
  );
}

/**
 * A show call: the agent opened a file in a panel beside the chat. The row
 * stays clickable forever — on a resumed session it is what re-opens the
 * surface (the reference rides the result's Details through replay).
 */
function ShowChip({ item, hooks }: { item: ToolTranscriptItem; hooks?: TranscriptHooks }) {
  const running = !item.result;
  const failed = item.result?.IsError ?? false;
  const surface = item.result && !failed ? detailsSurface(item.result) : undefined;
  const a = args(item.call);
  const label = surface?.title || str(a.title) || basename(str(a.path));

  if (failed) {
    return (
      <div className="text-muted">
        <div className="flex min-w-0 items-center gap-1.5">
          <X size={12} className="shrink-0 text-red" />
          <span className="shrink-0">Present</span>
          <span className="truncate font-mono text-[11.5px] text-muted/80">
            {str(a.path)}
          </span>
        </div>
        {item.result && (
          <div className="truncate pl-[18px] text-[11.5px] text-red/80">
            {item.result.Content.slice(0, ERROR_PREVIEW_MAX)}
          </div>
        )}
      </div>
    );
  }

  const open = surface && hooks?.onOpenSurface
    ? () => hooks.onOpenSurface?.(surface)
    : undefined;
  return (
    <button
      type="button"
      onClick={open}
      disabled={!open}
      title={open ? "Open in a panel" : undefined}
      className={`-mx-2 flex w-[calc(100%+1rem)] min-w-0 items-center gap-2 rounded-md px-2 py-1 text-left transition-colors ${
        open ? "cursor-pointer hover:bg-card" : "cursor-default"
      }`}
    >
      {running ? (
        <Loader2 size={13} className="shrink-0 animate-spin text-faint" />
      ) : (
        <AppWindow size={13} className="shrink-0 text-muted" />
      )}
      <span className="min-w-0 truncate text-text">{label}</span>
      {/* The path earns its spot only when it says more than the label —
          "demo.md demo.md" told the user nothing twice. */}
      {(surface?.path ?? str(a.path)) !== label && (
        <span className="min-w-0 truncate font-mono text-[11px] text-faint">
          {surface?.path ?? str(a.path)}
        </span>
      )}
    </button>
  );
}

/**
 * A delegation as Cursor renders a sub-agent: a quiet two-line row — icon,
 * task title, muted backend label — over a dim live-activity line (the
 * child's latest action while it runs, its final word once it's done).
 * Clicking opens the child's own chat.
 */
function DelegateChip({ item, hooks }: { item: ToolTranscriptItem; hooks?: TranscriptHooks }) {
  const a = args(item.call);
  const label = str(a.instruction).split("\n")[0] || "Sub-agent task";
  const sid = item.childSession;
  const child = sid ? hooks?.children?.[sid] : undefined;
  const running = !item.result;
  const failed = item.result?.IsError ?? false;
  const status = running
    ? (child && childActivity(child)) || "Starting"
    : firstLine(item.result?.Content ?? "");
  return (
    <SubagentChip
      label={label}
      meta={str(a.backend)}
      status={status}
      running={running}
      failed={failed}
      onOpen={
        sid && hooks?.onOpenChild
          ? () => hooks.onOpenChild?.(sid, label)
          : undefined
      }
    />
  );
}

/**
 * The child's latest visible action as one dim line — what Cursor shows
 * under a running sub-agent ("Testing message edit functionality").
 */
function childActivity(child: ChatState): string {
  for (let i = child.items.length - 1; i >= 0; i--) {
    const it = child.items[i];
    switch (it.kind) {
      case "tool": {
        if (it.call.Name === "bash") {
          const a = args(it.call);
          return str(a.description) || str(a.command) || "Running a command";
        }
        const { verb, arg } = summary(it.call);
        return arg ? `${verb} ${arg}` : verb;
      }
      case "thinking":
        return "Thinking";
      case "assistant": {
        const line = firstLine(it.text);
        if (line) return line;
        continue;
      }
      case "user":
      case "queued":
      case "interrupted":
      case "error":
      case "notice":
      case "subagent":
        continue;
      default: {
        const never: never = it;
        void never;
        continue;
      }
    }
  }
  return "";
}

function firstLine(text: string): string {
  return text.trim().split("\n")[0] ?? "";
}

/** The TUI's braille spinner frames (internal/transcript/format.go). */
const BRAILLE_FRAMES = ["⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"];
const BRAILLE_TICK_MS = 80;

/** The animated braille spinner the TUI uses for in-flight activity. */
function BrailleSpinner() {
  const [frame, setFrame] = useState(0);
  useEffect(() => {
    const id = window.setInterval(
      () => setFrame((f) => (f + 1) % BRAILLE_FRAMES.length),
      BRAILLE_TICK_MS,
    );
    return () => window.clearInterval(id);
  }, []);
  return <>{BRAILLE_FRAMES[frame]}</>;
}

/** The row itself: `[spinner] title  backend` over a dim status line. */
function SubagentChip({
  label,
  meta,
  status,
  running,
  failed,
  onOpen,
}: {
  label: string;
  meta?: string;
  status?: string;
  running: boolean;
  failed: boolean;
  onOpen?: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onOpen}
      disabled={!onOpen}
      title={onOpen ? "Open sub-agent" : "Sub-agent transcript unavailable"}
      className={`-mx-2 block w-[calc(100%+1rem)] rounded-md px-2 py-1 text-left transition-colors ${
        onOpen ? "cursor-pointer hover:bg-card" : "cursor-default"
      }`}
    >
      <span className="flex min-w-0 items-center gap-2">
        <span className="w-[13px] shrink-0 text-center font-mono text-[13px] leading-none text-muted">
          {running ? <BrailleSpinner /> : "⠿"}
        </span>
        <span className="min-w-0 truncate text-text">{label}</span>
        {meta && (
          <span className="shrink-0 text-[11.5px] text-faint">{meta}</span>
        )}
        {failed && <X size={12} className="ml-auto shrink-0 text-red" />}
      </span>
      {status && (
        <span
          className={`mt-0.5 block truncate pl-[21px] text-[12px] ${
            failed ? "text-red/80" : "text-faint"
          }`}
        >
          {status}
        </span>
      )}
    </button>
  );
}

const ERROR_PREVIEW_MAX = 400;

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function basename(p: string): string {
  return p.split("/").pop() || p;
}

function args(call: ToolCall): Record<string, unknown> {
  return typeof call.Args === "object" && call.Args !== null
    ? (call.Args as Record<string, unknown>)
    : {};
}

/** Past-tense one-liners, the way Cursor narrates tool use. */
function summary(call: ToolCall): { verb: string; arg: string } {
  const a = args(call);
  switch (call.Name) {
    case "read":
      return { verb: "Read", arg: basename(str(a.path)) };
    case "ls":
      return { verb: "Listed", arg: str(a.path) || "." };
    case "find":
      return { verb: "Searched files", arg: str(a.pattern) };
    case "grep":
      return { verb: "Grepped", arg: str(a.pattern) };
    case "fetch":
      return { verb: "Fetched page", arg: str(a.url) };
    case "search_code":
      return { verb: "Searched code", arg: str(a.query) };
    case "outline":
      return { verb: "Outlined", arg: str(a.path) || "." };
    case "find_symbol":
      return { verb: "Found symbol", arg: str(a.name) };
    case "await":
      return { verb: "Waited on job", arg: str(a.id) };
    case "jobs":
      return { verb: "Listed jobs", arg: "" };
    case "undo":
      return { verb: "Undid edit", arg: basename(str(a.path)) };
    default:
      return { verb: call.Name, arg: argsPreview(call, 80) };
  }
}

/** One dim line per quiet tool call, e.g. `Read web/src/App.tsx`. With
 * `onArg`, the argument is a door (ls rows open the browser there). */
function SummaryRow({
  item,
  onArg,
  argTitle,
}: {
  item: ToolTranscriptItem;
  onArg?: () => void;
  argTitle?: string;
}) {
  const running = !item.result;
  const failed = item.result?.IsError ?? false;
  const { verb, arg } = summary(item.call);

  return (
    <div className="chat-tool-summary text-muted">
      <div className="flex min-w-0 items-center gap-1.5">
        {running && (
          <Loader2 size={12} className="shrink-0 animate-spin text-faint" aria-label="Running" />
        )}
        {failed && <X size={12} className="shrink-0 text-red" aria-label="Failed" />}
        {!running && !failed && <Check size={12} className="chat-tool-success shrink-0 text-green" aria-label="Completed" />}
        <span className="shrink-0">{verb}</span>
        {arg && (onArg ? (
          <button
            type="button"
            onClick={onArg}
            title={argTitle}
            className="cursor-pointer truncate font-mono text-[11.5px] text-muted/80 hover:text-accent hover:underline"
          >
            {arg}
          </button>
        ) : (
          <span className="truncate font-mono text-[11.5px] text-muted/80">
            {arg}
          </span>
        ))}
      </div>
      {failed && item.result && (
        <div className="truncate pl-[18px] text-[11.5px] text-red/80">
          {item.result.Content.slice(0, ERROR_PREVIEW_MAX)}
        </div>
      )}
    </div>
  );
}

/* ------------------------------------------------------------------ */
/* Code intelligence: search_code hits with why each was returned, the */
/* symbol tools' listings, and automatic help riding on grep and find  */
/* — marked apart from the tool's own output (R23, R25).               */
/* ------------------------------------------------------------------ */

/** Ranked hits, each with its reason; a hit's path opens the file. */
function HitList({ hits, hooks }: { hits: IndexHit[]; hooks?: TranscriptHooks }) {
  return (
    <ol className="chat-search-hits">
      {hits.map((hit, i) => (
        <li key={`${hit.path}:${hit.start}-${hit.end}`} className="min-w-0">
          <span className="text-faint">{i + 1}. </span>
          {hooks?.onOpenSurface ? (
            <button type="button" className="cursor-pointer font-mono text-accent hover:underline" title={`Open ${hit.path}`}
              onClick={() => hooks.onOpenSurface?.(fileSurface(hit.path))}>
              {hit.path}:{hit.start}-{hit.end}
            </button>
          ) : <span className="font-mono">{hit.path}:{hit.start}-{hit.end}</span>}
          {hit.label && <span className="text-muted"> {hit.label}</span>}
          <div className="pl-4 text-[11px] text-faint" data-why="">{whyText(hit)}</div>
        </li>
      ))}
    </ol>
  );
}

/** A search_code call: the summary line, then its hits with reasons. */
function SearchCodeRow({ item, hooks }: { item: ToolTranscriptItem; hooks?: TranscriptHooks }) {
  const [open, setOpen] = useState(false);
  const result = item.result;
  const view = useMemo(() => (result && !result.IsError ? searchCallView(result) : null), [result]);
  return (
    <div>
      <SummaryRow item={item} />
      {view && (
        <div className="pl-[18px] text-[11.5px] text-faint">
          {view.hits.length > 0 ? (
            <button type="button" className="cursor-pointer hover:text-muted" aria-expanded={open} onClick={() => setOpen(!open)}>
              {view.hits.length} hit{view.hits.length === 1 ? "" : "s"}{view.header ? ` · ${view.header.replace(/^\[|\]$/g, "")}` : ""} {open ? "▾" : "▸"}
            </button>
          ) : <span>{view.abstained ? "no confident match" : view.note || "no hits"}</span>}
          {view.excluded > 0 && <span> · {view.excluded} hidden by agent-ignore files</span>}
        </div>
      )}
      {view && open && <HitList hits={view.hits} hooks={hooks} />}
    </div>
  );
}

/** outline and find_symbol: the summary line and, on demand, the listing. */
function SymbolRow({ item }: { item: ToolTranscriptItem }) {
  const [open, setOpen] = useState(false);
  const lines = item.result && !item.result.IsError ? symbolLines(item.result.Content) : [];
  return (
    <div>
      <SummaryRow item={item} />
      {lines.length > 0 && (
        <button type="button" className="cursor-pointer pl-[18px] text-[11.5px] text-faint hover:text-muted" aria-expanded={open} onClick={() => setOpen(!open)}>
          {lines.length} line{lines.length === 1 ? "" : "s"} {open ? "▾" : "▸"}
        </button>
      )}
      {open && <pre className="chat-search-hits max-h-56 overflow-auto font-mono text-[11px] whitespace-pre text-muted">{lines.join("\n")}</pre>}
    </div>
  );
}

/** grep and find: the usual summary line; an automatic-help attachment
 *  shows beneath it in its own marked box, never as grep output. */
function GrepRow({ item, hooks }: { item: ToolTranscriptItem; hooks?: TranscriptHooks }) {
  const result = item.result;
  const assist = useMemo(() => (result ? splitAssist(result).assist : undefined), [result]);
  return (
    <div>
      <SummaryRow item={item} />
      {assist && (
        <div className="chat-assist" data-assist="" aria-label="Automatic help">
          <div>
            <span className="chat-assist-tag">automatic help</span>{" "}
            <span className="text-muted">search_code for “{assist.query}” · not part of the {assist.tool || item.call.Name} output · ~{assist.tokens} tokens</span>
          </div>
          <HitList hits={assist.parsed} hooks={hooks} />
        </div>
      )}
    </div>
  );
}

/** A fetch call the way Cursor narrates it: `Fetched page <url>` in one
 * quiet line — the URL in the same prose face (no mono), a shade dimmer,
 * and a live link to the page itself. */
function FetchRow({ item }: { item: ToolTranscriptItem }) {
  const running = !item.result;
  const failed = item.result?.IsError ?? false;
  const url = str(args(item.call).url);

  return (
    <div className="text-muted">
      <div className="flex min-w-0 items-center gap-1.5">
        {running && (
          <Loader2 size={12} className="shrink-0 animate-spin text-faint" />
        )}
        {failed && <X size={12} className="shrink-0 text-red" />}
        <span className="shrink-0">
          {running ? "Fetching page" : "Fetched page"}
        </span>
        {url && (
          <a
            href={url}
            target="_blank"
            rel="noreferrer"
            title={url}
            className="truncate text-faint hover:text-accent hover:underline"
          >
            {url}
          </a>
        )}
      </div>
      {failed && item.result && (
        <div className="truncate pl-[18px] text-[11.5px] text-red/80">
          {item.result.Content.slice(0, ERROR_PREVIEW_MAX)}
        </div>
      )}
    </div>
  );
}

const TERMINAL_TAIL_LINES = 12;

const BACKGROUNDED_REPORT =
  /\s*Command is (?:still )?running in the background as job ([\w.-]+)[\s\S]*$/;

/**
 * Trim the kernel's backgrounding boilerplate ("Command is running in the
 * background as job… await… kill…") to a short badge; the model needs those
 * instructions, the user just needs to know it kept running.
 */
function trimJobReport(output: string): { text: string; job?: string } {
  const m = output.match(BACKGROUNDED_REPORT);
  if (!m) return { text: output };
  const rest = output.slice(0, m.index).trimEnd();
  return { text: rest === "(no output yet)" ? "" : rest, job: m[1] };
}

/** How often a card's "running in background" badge re-checks the job. */
const JOB_BADGE_POLL_MS = 2000;

/**
 * A bash call as Cursor's terminal card: `[icon] Description command` in the
 * header (the description is the tool's display-only arg), dim output below.
 * Expandable into a terminal tab — every command is a journaled job, and the
 * job id rides the result's Details — where the full output tails live.
 */
function TerminalCard({ item, hooks }: { item: ToolTranscriptItem; hooks?: TranscriptHooks }) {
  const [open, setOpen] = useState(true);
  const [stopped, setStopped] = useState(false);
  const running = !item.result;
  const failed = item.result?.IsError ?? false;
  const a = args(item.call);
  const command = str(a.command) || argsPreview(item.call);
  const description = str(a.description);
  const { text: output, job } = trimJobReport(item.result?.Content.trimEnd() ?? "");
  const tail = output.split("\n").slice(-TERMINAL_TAIL_LINES).join("\n");

  // The job behind this card: Details when the result carries it, else the
  // backgrounded-report text (older transcripts). Errors carry no Details.
  // While the command is still running its result hasn't landed, so the id
  // comes from the live tool_details event instead — that's what lets a
  // running command open as a live terminal tab, not only a finished one.
  const jobId = item.result
    ? (detailsJob(item.result) ?? job)
    : jobFromDetails(item.liveDetails);
  const expand =
    jobId && hooks?.onOpenTerminal
      ? (e: React.MouseEvent) => {
          e.stopPropagation();
          hooks.onOpenTerminal?.({ kind: "job", job: jobId, command });
        }
      : undefined;

  const stopJob = async (e: React.MouseEvent) => {
    e.stopPropagation();
    if (!job) return;
    try {
      const res = await fetch(`/api/jobs/${encodeURIComponent(job)}/kill`, {
        method: "POST",
      });
      if (res.ok) setStopped(true);
    } catch {
      // Gateway unreachable; the badge keeps spinning, retry is a click away.
    }
  };

  // The "running in background" report is a snapshot of the moment the tool
  // returned — the job usually outlives it. Poll the job's live status while
  // the badge claims it's running, so the spinner stops when the job does
  // instead of spinning forever over an exited process.
  const [done, setDone] = useState<{ status: string; exitCode: number } | null>(
    null,
  );
  const live = !!job && !stopped && !done;
  // The header waves while the task is active — both the synchronous tool
  // call and a backgrounded job that outlives it (the result has landed but
  // the process is still running), matching every other live step.
  const active = running || live;
  useEffect(() => {
    if (!job || !live) return;
    let stop = false;
    const check = () => {
      fetchJobTail(job, 0)
        .then((t) => {
          if (!stop && t.status !== "running") {
            setDone({ status: t.status, exitCode: t.exit_code });
          }
        })
        .catch((e: unknown) => {
          // A job the gateway no longer knows can't still be running; a
          // network blip keeps polling.
          if (!stop && e instanceof HttpError && e.status === 404) {
            setDone({ status: "ended", exitCode: 0 });
          }
        });
    };
    check();
    const id = window.setInterval(check, JOB_BADGE_POLL_MS);
    return () => {
      stop = true;
      window.clearInterval(id);
    };
  }, [job, live]);

  return (
    <div className="overflow-hidden rounded-lg border border-line/80">
      <button
        type="button"
        onClick={() => setOpen(!open)}
        className="flex w-full cursor-pointer items-center gap-2 px-3 py-1.5 text-left"
      >
        <SquareTerminal size={13} className="shrink-0 text-muted" />
        <span className="min-w-0 flex-1 truncate">
          {description && (
            <span className="text-muted">
              {description}{" "}
            </span>
          )}
          <span
            className="font-mono text-[11.5px] text-faint"
          >
            {command}
          </span>
        </span>
        {active && (
          <Loader2 size={12} className="shrink-0 animate-spin text-faint" />
        )}
        {failed && <X size={12} className="shrink-0 text-red" />}
        {expand && (
          <span
            onClick={expand}
            title="Open as terminal tab"
            className="flex size-5 shrink-0 cursor-pointer items-center justify-center rounded text-faint transition-colors hover:bg-hover hover:text-text"
          >
            <Maximize2 size={11} />
          </span>
        )}
      </button>
      {open && (tail || job) && (
        <div className="border-t border-line/60">
          {tail && (
            <pre className="max-h-44 overflow-y-auto whitespace-pre-wrap break-words px-3 py-2 font-mono text-[11.5px] leading-relaxed text-muted/80">
              {tail}
            </pre>
          )}
          {job && (
            <div className="flex items-center gap-1.5 px-3 pb-2 pt-1 text-[11.5px] text-faint">
              {stopped ? (
                <>
                  <X size={11} />
                  stopped · {job}
                </>
              ) : done ? (
                done.status === "exited" ? (
                  <>
                    <Check size={11} />
                    finished · exit {done.exitCode} · {job}
                  </>
                ) : (
                  <>
                    <X size={11} />
                    {done.status} · {job}
                  </>
                )
              ) : (
                <>
                  <Loader2 size={11} className="animate-spin" />
                  running in background · {job}
                  <button
                    type="button"
                    onClick={stopJob}
                    title={`Stop ${job}`}
                    className="ml-1 flex size-4 cursor-pointer items-center justify-center rounded text-faint transition-colors hover:bg-hover hover:text-red"
                  >
                    <X size={11} />
                  </button>
                </>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

/* ------------------------------------------------------------------ */
/* Plan: op:add renders as Cursor's to-do card (one row per node, with */
/* its trigger); op:update is one quiet status line; op:show is dim.   */
/* ------------------------------------------------------------------ */

type PlanNodeArg = {
  goal?: string;
  when?: { after?: string; every?: string; onDeps?: boolean };
  do?: { shell?: string; notify?: string; ask?: boolean };
};

function planWhen(n: PlanNodeArg): string {
  if (n.when?.every) return `every ${n.when.every}`;
  if (n.when?.after) return `in ${n.when.after}`;
  if (n.when?.onDeps) return "on deps";
  return "";
}

/** The action a node performs, revealed when its row is expanded. */
function planAction(n: PlanNodeArg): { text: string; mono: boolean } | null {
  if (n.do?.shell) return { text: n.do.shell, mono: true };
  if (n.do?.notify) return { text: n.do.notify, mono: false };
  if (n.do?.ask) return { text: "Asks you before continuing.", mono: false };
  return null;
}

function PlanNodeIcon({ node }: { node: PlanNodeArg }) {
  if (node.do?.notify) return <Bell size={12} className="text-muted" />;
  if (node.do?.shell) return <SquareTerminal size={12} className="text-muted" />;
  if (node.do?.ask) return <CircleHelp size={12} className="text-muted" />;
  if (node.when?.every) return <Repeat size={12} className="text-muted" />;
  if (node.when?.after) return <Clock size={12} className="text-muted" />;
  return <Circle size={11} className="text-faint" />;
}

const PLAN_STATUS_ICON: Record<string, ReactNode> = {
  done: <Check size={12} className="text-green" />,
  failed: <X size={12} className="text-red" />,
  cancelled: <X size={12} className="text-faint" />,
  blocked: <CircleHelp size={12} className="text-warn" />,
  active: <Circle size={11} className="text-accent" />,
  pending: <Circle size={11} className="text-faint" />,
};

/** The first node id the plan tool's ack assigned ("Added #5, #6." → 5), so a
 * card can open the plan panel rooted at one of its own nodes. */
function planFirstNode(item: ToolTranscriptItem): number | undefined {
  const first = item.result?.Content.split("\n", 1)[0] ?? "";
  const m = first.match(/#(\d+)/);
  return m ? Number(m[1]) : undefined;
}

function PlanItem({ item, hooks }: { item: ToolTranscriptItem; hooks?: TranscriptHooks }) {
  const running = !item.result;
  const failed = item.result?.IsError ?? false;
  const a = args(item.call);

  if (failed) {
    return (
      <div className="flex min-w-0 items-center gap-1.5 text-muted">
        <X size={12} className="shrink-0 text-red" />
        <span>Plan update failed</span>
      </div>
    );
  }

  if (a.op === "add" && Array.isArray(a.nodes) && a.nodes.length > 0) {
    const node = planFirstNode(item);
    const onOpen =
      node !== undefined && hooks?.onOpenPlan
        ? () => hooks.onOpenPlan?.(node)
        : undefined;
    return (
      <PlanAddCard
        nodes={a.nodes as PlanNodeArg[]}
        running={running}
        onOpen={onOpen}
      />
    );
  }

  if (a.op === "update") {
    const status = String(a.status ?? "");
    const icon = status
      ? (PLAN_STATUS_ICON[status] ?? <Circle size={11} className="text-faint" />)
      : <Repeat size={12} className="text-muted" />;
    const verb = status ? `Marked plan #${a.node} ${status}` : `Plan #${a.node} recurred`;
    const outcome = str(a.outcome);
    return (
      <div className="flex min-w-0 items-center gap-1.5 text-muted">
        {running ? (
          <Loader2 size={12} className="shrink-0 animate-spin text-faint" />
        ) : (
          <span className="shrink-0">{icon}</span>
        )}
        <span className="shrink-0">{verb}</span>
        {outcome && <span className="truncate text-faint">— {outcome}</span>}
      </div>
    );
  }

  return (
    <div className="flex min-w-0 items-center gap-1.5 text-muted">
      {running && <Loader2 size={12} className="shrink-0 animate-spin text-faint" />}
      <span>Reviewed plan</span>
    </div>
  );
}

/** The "Updated plan" to-do card: each step expands to reveal its action, and
 * the header opens the plan's goal tree and code in a panel — the same
 * click-to-panel as terminals and sub-agents. */
function PlanAddCard({
  nodes,
  running,
  onOpen,
}: {
  nodes: PlanNodeArg[];
  running: boolean;
  onOpen?: () => void;
}) {
  const [open, setOpen] = useState<Set<number>>(new Set());
  const toggle = (i: number) =>
    setOpen((prev) => {
      const next = new Set(prev);
      if (next.has(i)) next.delete(i);
      else next.add(i);
      return next;
    });

  return (
    <div className="overflow-hidden rounded-lg border border-line/80">
      <button
        type="button"
        onClick={onOpen}
        disabled={!onOpen}
        title={onOpen ? "Open plan panel" : undefined}
        className={`flex w-full items-center gap-2 px-3 py-1.5 text-left text-muted ${
          onOpen ? "cursor-pointer hover:text-text" : "cursor-default"
        }`}
      >
        <ListTodo size={13} className="shrink-0" />
        <span>Updated plan</span>
        {running && (
          <Loader2 size={12} className="ml-auto shrink-0 animate-spin text-faint" />
        )}
        {onOpen && (
          <Maximize2
            size={11}
            className={`shrink-0 text-faint ${running ? "" : "ml-auto"}`}
          />
        )}
      </button>
      <div className="space-y-0.5 border-t border-line/60 px-3 py-2">
        {nodes.map((n, i) => {
          const detail = planAction(n);
          const isOpen = open.has(i);
          return (
            <div key={i} className="min-w-0">
              <button
                type="button"
                onClick={detail ? () => toggle(i) : undefined}
                aria-expanded={detail ? isOpen : undefined}
                className={`flex w-full min-w-0 items-start gap-2 rounded text-left ${
                  detail ? "cursor-pointer hover:text-text" : "cursor-default"
                }`}
              >
                <span className="mt-1 shrink-0">
                  <PlanNodeIcon node={n} />
                </span>
                <span className="min-w-0 flex-1 break-words text-text/90">
                  {n.goal}
                  {planWhen(n) && <span className="text-faint"> · {planWhen(n)}</span>}
                </span>
                {detail && (
                  <ChevronDown
                    size={12}
                    className={`mt-1 shrink-0 text-faint transition-transform ${
                      isOpen ? "" : "-rotate-90"
                    }`}
                  />
                )}
              </button>
              {detail && isOpen && (
                <div className="mb-1 ml-[22px] mt-1 break-words rounded border border-line/60 bg-card px-2 py-1 text-faint">
                  {detail.mono ? (
                    <code className="whitespace-pre-wrap font-mono text-[11.5px]">
                      {detail.text}
                    </code>
                  ) : (
                    detail.text
                  )}
                </div>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}

const DIFF_MAX_LINES = 40;

const JSON_ESCAPES: Record<string, string> = {
  n: "\n",
  t: "\t",
  r: "\r",
  b: "\b",
  f: "\f",
  '"': '"',
  "\\": "\\",
  "/": "/",
};

/**
 * Decode the value of a top-level string field out of JSON that is still
 * streaming in — e.g. `{"path":"x.go","content":"package main\nfunc ma` yields
 * the `content` written so far. Tolerant by design: a dangling backslash or a
 * half-arrived `\u` escape at the very tail just stops decoding there, so the
 * preview never throws on a fragment cut mid-escape. Returns "" until the field
 * (and its opening quote) have appeared.
 */
function partialJsonString(src: string, key: string): string {
  const k = src.indexOf(`"${key}"`);
  if (k < 0) return "";
  let i = k + key.length + 2;
  while (i < src.length && src[i] !== ":") i++;
  i++;
  while (i < src.length && (src[i] === " " || src[i] === "\n" || src[i] === "\t" || src[i] === "\r"))
    i++;
  if (src[i] !== '"') return "";
  i++;
  let out = "";
  while (i < src.length) {
    const c = src[i];
    if (c === '"') break;
    if (c !== "\\") {
      out += c;
      i++;
      continue;
    }
    const n = src[i + 1];
    if (n === undefined) break; // dangling backslash at the stream's tail
    if (n === "u") {
      const hex = src.slice(i + 2, i + 6);
      if (hex.length < 4) break; // half-arrived unicode escape
      out += String.fromCharCode(parseInt(hex, 16));
      i += 6;
      continue;
    }
    out += JSON_ESCAPES[n] ?? n;
    i += 2;
  }
  return out;
}

/** The file path of a write/edit, from the finished call's Args or — while it's
 *  still composing — the partial argument JSON. */
function diffPath(item: ToolTranscriptItem): string {
  return str(args(item.call).path) || partialJsonString(item.composing?.args ?? "", "path");
}

function diffLines(item: ToolTranscriptItem): DiffLine[] {
  // Still composing: the finished call's Args aren't in hand yet, so read the
  // body straight from the streamed argument JSON. This is what makes a write
  // (its `content`) or an edit (its `new_string`) appear line by line, live.
  if (item.composing && !item.result) {
    const key = item.call.Name === "edit" ? "new_string" : "content";
    const body = partialJsonString(item.composing.args, key);
    return additionLines(body);
  }
  const content = str(args(item.call).content);
  if (!item.result) return item.call.Name === "write" ? additionLines(content) : [];
  if (item.result.IsError) return [];
  return settledDiffLines(item.call.Name, item.result.Details, content);
}

const DIFF_LINE_BG: Record<DiffLine["kind"], string> = {
  add: "bg-add-bg",
  del: "bg-del-bg",
  ctx: "",
  gap: "",
};

/** An edit/write call as Cursor's diff card: filename + counts, tinted lines.
 * The filename opens the file in a panel beside the chat (like Cursor's
 * click-through from a diff to the editor); the rest of the header toggles
 * the diff. */
function DiffCard({ item, hooks }: { item: ToolTranscriptItem; hooks?: TranscriptHooks }) {
  const [open, setOpen] = useState(true);
  const [showAll, setShowAll] = useState(false);
  const running = !item.result;
  const failed = item.result?.IsError ?? false;
  const path = diffPath(item);
  const name = basename(path);
  const lines = diffLines(item);
  const adds = lines.filter((l) => l.kind === "add").length;
  const dels = lines.filter((l) => l.kind === "del").length;
  // While composing, the body grows top-down — follow its tail so the newest
  // lines stay in view, the way an editor scrolls as code is typed in.
  const streaming = running && lines.length > 0;
  const bodyRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (streaming && bodyRef.current) bodyRef.current.scrollTop = bodyRef.current.scrollHeight;
  }, [streaming, lines.length]);

  const openFile =
    path && hooks?.onOpenSurface
      ? (e: React.MouseEvent) => {
          e.stopPropagation();
          hooks.onOpenSurface?.(fileSurface(path));
        }
      : undefined;

  const shown = showAll
    ? lines
    : streaming ? lines.slice(-DIFF_MAX_LINES) : lines.slice(0, DIFF_MAX_LINES);
  const lastShown = shown.length - 1;

  return (
    <div className="overflow-hidden rounded-md border border-line/80">
      <button
        type="button"
        onClick={() => setOpen(!open)}
        className="flex w-full cursor-pointer items-center gap-2 bg-card px-3 py-1.5 text-left"
      >
        <span className="size-1.5 shrink-0 rounded-full bg-accent" />
        <span
          onClick={openFile}
          title={openFile ? `Open ${path}` : undefined}
          className={`min-w-0 truncate text-[12px] text-text${
            openFile ? " hover:text-accent hover:underline" : ""
          }`}
        >
          {name || composingVerb(item.call.Name)}
        </span>
        {!running && !failed && (
          <span className="shrink-0 font-mono text-[11px]">
            {adds > 0 && <span className="text-green">+{adds}</span>}{" "}
            {dels > 0 && <span className="text-red">-{dels}</span>}
          </span>
        )}
        <span className="flex-1" />
        {running && (
          <Loader2 size={12} className="shrink-0 animate-spin text-faint" />
        )}
        {failed && <X size={12} className="shrink-0 text-red" />}
      </button>
      {open && !failed && shown.length > 0 && (
        <div
          ref={bodyRef}
          className="chat-diff max-h-56 overflow-y-auto py-1 font-mono leading-[1.5]"
        >
          {streaming && lines.length > shown.length && (
            <div className="px-3 text-faint select-none">⋯</div>
          )}
          {shown.map((l, i) =>
            l.kind === "gap" ? (
              <div key={i} className="px-3 text-faint select-none">
                ⋯
              </div>
            ) : (
              <div
                key={i}
                className={`whitespace-pre px-3 ${DIFF_LINE_BG[l.kind]} ${
                  l.kind === "ctx" ? "text-faint" : "text-text/90"
                }`}
              >
                {l.text ? <Highlight text={l.text} /> : " "}
                {streaming && i === lastShown && (
                  <span className="ml-px inline-block h-[1em] w-[0.5em] translate-y-[0.15em] bg-muted/70" />
                )}
              </div>
            ),
          )}
          {!streaming && lines.length > shown.length && (
            <button type="button" className="px-3 text-accent hover:underline" onClick={() => setShowAll(true)}>
              Show {lines.length - shown.length} more lines
            </button>
          )}
        </div>
      )}
      {failed && item.result && (
        <div className="truncate px-3 py-1.5 font-mono text-[11.5px] text-red/80">
          {item.result.Content.slice(0, ERROR_PREVIEW_MAX)}
        </div>
      )}
    </div>
  );
}
