import { fetchSpeech } from "./api";
import { getSettings } from "./settings";

const CLIP_SECONDS = 1.2;
const CLIP_VOLUME = 0.35;
let audioCtx: AudioContext | null = null;
let recording: Promise<AudioBuffer> | undefined;

function loadRecording(ctx: AudioContext): Promise<AudioBuffer> {
  return recording ??= fetch("/sounds/zubr.mp3").then(async (response) => {
    if (!response.ok) throw new Error("Completion sound unavailable");
    return ctx.decodeAudioData(await response.arrayBuffer());
  }).catch((error) => {
    recording = undefined;
    throw error;
  });
}

async function playCompletionSound(): Promise<void> {
  if (!getSettings().completionSound) return;
  try {
    const ctx = audioCtx ??= new AudioContext();
    if (ctx.state !== "running") await ctx.resume();
    const buffer = await loadRecording(ctx);
    if (!getSettings().completionSound || buffer.duration < CLIP_SECONDS) return;

    const offset = Math.random() * (buffer.duration - CLIP_SECONDS);
    const start = ctx.currentTime;
    const end = start + CLIP_SECONDS;
    const source = ctx.createBufferSource();
    source.buffer = buffer;
    const gain = ctx.createGain();
    gain.gain.setValueAtTime(0, start);
    gain.gain.linearRampToValueAtTime(CLIP_VOLUME, start + 0.12);
    gain.gain.setValueAtTime(CLIP_VOLUME, end - 0.2);
    gain.gain.linearRampToValueAtTime(0, end);
    source.connect(gain).connect(ctx.destination);
    source.start(start, offset, CLIP_SECONDS);
  } catch { /* Desktop notifications still work without audio. */ }
}

// Unlock on a gesture, including the click that enables completion sounds.
function unlockAudio() {
  if (!getSettings().completionSound || !("AudioContext" in window)) return;
  try {
    const ctx = audioCtx ??= new AudioContext();
    if (ctx.state !== "running") void ctx.resume().catch(() => {});
  } catch { /* Audio may be unavailable. */ }
}
window.addEventListener("click", unlockAudio);
window.addEventListener("keydown", unlockAudio);

export function notifyBackground(body: string): void {
  void playCompletionSound();
  desktopNotification("Bydlak", body);
}

/** Ask for notification permission; resolves true if granted. */
export async function ensureNotifyPermission(): Promise<boolean> {
  if (!("Notification" in window)) return false;
  if (Notification.permission === "granted") return true;
  if (Notification.permission === "denied") return false;
  return (await Notification.requestPermission()) === "granted";
}

/* ------------------------------------------------------------------ */
/* Spoken responses — the agent's reply read aloud on completion. One   */
/* utterance at a time: a new turn ending cuts off the previous one.    */
/* ------------------------------------------------------------------ */

/** How much of a reply gets spoken. A spoken summary substitutes for a
 *  glance at the screen, not for reading the whole answer. */
const SPEAK_MAX_CHARS = 600;

let speaking: { audio: HTMLAudioElement; url: string } | null = null;

/**
 * The speakable prose of a markdown reply: code blocks and images dropped,
 * link/emphasis/heading markup unwrapped, clamped to a few sentences.
 * Empty when the reply has no prose worth speaking.
 */
export function speakableText(markdown: string): string {
  let t = markdown
    .replace(/```[\s\S]*?```/g, " ") // fenced code (incl. charts)
    .replace(/!\[[^\]]*\]\([^)]*\)/g, " ") // images
    .replace(/\[([^\]]+)\]\([^)]*\)/g, "$1") // links -> text
    .replace(/`([^`]*)`/g, "$1") // inline code -> content
    .replace(/^#{1,6}\s+/gm, "") // headings
    .replace(/(\*\*|__|\*|_|~~)/g, "") // emphasis markers
    .replace(/^\s*[-*+]\s+/gm, "") // list bullets
    .replace(/\s+/g, " ")
    .trim();
  if (t.length > SPEAK_MAX_CHARS) {
    const cut = t.slice(0, SPEAK_MAX_CHARS);
    const sentence = Math.max(cut.lastIndexOf(". "), cut.lastIndexOf("! "), cut.lastIndexOf("? "));
    t = sentence > SPEAK_MAX_CHARS / 3 ? cut.slice(0, sentence + 1) : cut;
  }
  return t;
}

/** Speak text via the gateway's TTS; resolves true once playback starts. */
async function speak(text: string): Promise<boolean> {
  const blob = await fetchSpeech(text);
  if (speaking) {
    // A newer turn ended: cut the previous utterance and release its blob.
    speaking.audio.pause();
    URL.revokeObjectURL(speaking.url);
  }
  const url = URL.createObjectURL(blob);
  const audio = new Audio(url);
  audio.onended = () => URL.revokeObjectURL(url);
  speaking = { audio, url };
  await audio.play();
  return true;
}

/**
 * Spoken prose replaces the completion sound for this turn. If speech
 * fails to play, fall back to the completion sound when enabled.
 */
export function notifyRunComplete(title: string | null, finalText?: string): void {
  const settings = getSettings();
  const utterance = settings.speakResponses ? speakableText(finalText ?? "") : "";

  if (utterance) {
    void speak(utterance).catch(playCompletionSound);
  } else {
    void playCompletionSound();
  }

  desktopNotification(title || "Agent", "Finished responding");
}

function desktopNotification(title: string, body: string) {
  if (
    getSettings().systemNotifications &&
    !document.hasFocus() &&
    "Notification" in window &&
    Notification.permission === "granted"
  ) {
    try { new Notification(title, { body }); } catch { /* Unsupported on some mobile browsers. */ }
  }
}
