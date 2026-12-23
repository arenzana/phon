// SPDX-License-Identifier: AGPL-3.0-or-later
// Bleep swearing at playback (0.1.9): the server no longer renders it, so the
// player treats each `profanity` word span of the analysis (already padded
// 80 ms either side and merged with the person's own bleep_words, per user,
// by the server) as it plays:
//
//   mute:  the element is muted for the span, on every platform, including
//          iOS in the background.
//   bleep: muted, plus a 1 kHz sine 6 dB under the playing audio's loudness,
//          with 10 ms fades, from a separate AudioContext (the element itself
//          is never routed through Web Audio). Only where Web Audio is usable
//          (desktop, Android); on iOS, where audio in an AudioContext stops when
//          the screen locks, bleep is mute only.
//
// Positions are original seconds, as everywhere. This module is pure, apart
// from the tone, so the planner is testable.
import type { Span } from './skips';

/** Spans closer than this join (api.md: 20 ms). */
export const JOIN_GAP = 0.02;
/** The tone's fades, seconds. */
export const FADE = 0.01;
/** The tone sits this far under the measured loudness, dB. */
export const UNDER_DB = 6;
/** The tone's frequency, Hz. */
export const TONE_HZ = 1000;

export type WordSpan = { kind?: string; start?: number; end?: number };
export type Mode = 'off' | 'mute' | 'bleep';

/** The profanity spans of an analysis' word_spans, sorted, joined when closer than JOIN_GAP. */
export function profanitySpans(ws: WordSpan[] | null | undefined, gap = JOIN_GAP): Span[] {
  const all: Span[] = [];
  for (const w of ws ?? []) {
    if (w?.kind !== 'profanity') continue;
    const a = Number(w.start), b = Number(w.end);
    if (Number.isFinite(a) && Number.isFinite(b) && b > a) all.push([Math.max(0, a), b]);
  }
  all.sort((x, y) => x[0] - y[0]);
  const out: Span[] = [];
  for (const [a, b] of all) {
    const last = out[out.length - 1];
    if (last && a - last[1] < gap) last[1] = Math.max(last[1], b);
    else out.push([a, b]);
  }
  return out;
}

/** The span t is inside, else null. */
export function spanAt(t: number, spans: Span[]): Span | null {
  for (const s of spans) {
    if (s[0] > t) break;
    if (t < s[1]) return s;
  }
  return null;
}

/** The next span starting after t, else null (for the look-ahead timer). */
export function nextStart(t: number, spans: Span[]): Span | null {
  for (const s of spans) if (s[0] > t) return s;
  return null;
}

export function modeOf(v: unknown): Mode {
  return v === 'mute' || v === 'bleep' ? v : 'off';
}

/** What to do inside a span: mute always (unless off); the tone only for bleep where Web Audio is usable. */
export function treatment(mode: Mode, toneCapable: boolean): { mute: boolean; tone: boolean } {
  if (mode === 'off') return { mute: false, tone: false };
  return { mute: true, tone: mode === 'bleep' && toneCapable };
}

/** Whether this browser can play the tone: Web Audio exists and it is not iOS/iPadOS. */
export function toneCapableFor(ua: string, maxTouchPoints: number, hasAudioContext: boolean): boolean {
  const iOS = /iP(hone|ad|od)/.test(ua) || (ua.includes('Macintosh') && maxTouchPoints > 1);
  return hasAudioContext && !iOS;
}

/**
 * The sine's peak amplitude for a loudness in LUFS. A full-scale 1 kHz sine
 * measures about −3.01 LUFS (K-weighting is ~0 dB at 1 kHz), so amplitude
 * 10^((L + 3.01) / 20). Capped at 0.5.
 */
export function toneAmplitude(lufs: number): number {
  const l = Number.isFinite(lufs) ? lufs : -16;
  return Math.min(0.5, Math.pow(10, (l - UNDER_DB + 3.01) / 20));
}

// ---- the tone (desktop, Android) ----
let ctx: AudioContext | null = null, osc: OscillatorNode | null = null, gain: GainNode | null = null;

const AC = (): typeof AudioContext | undefined => (globalThis as any).AudioContext ?? (globalThis as any).webkitAudioContext;

export const toneCapable = () =>
  typeof navigator !== 'undefined' && toneCapableFor(navigator.userAgent, navigator.maxTouchPoints ?? 0, !!AC());

/** Call inside the tap that starts playback, so the context may run. Harmless where the tone is not offered. */
export function prepareTone() {
  if (ctx || !toneCapable()) return;
  try {
    const C = AC()!;
    ctx = new C();
    gain = ctx.createGain();
    gain.gain.value = 0;
    gain.connect(ctx.destination);
    osc = ctx.createOscillator();
    osc.frequency.value = TONE_HZ;
    osc.connect(gain);
    osc.start();
    void ctx.resume().catch(() => {});
  } catch { ctx = null; osc = null; gain = null; }
}

/** Fades the tone in at amplitude amp (on) or out (off), over FADE. */
export function tone(on: boolean, amp = 0) {
  if (!ctx || !gain) return;
  if (on && ctx.state === 'suspended') void ctx.resume().catch(() => {});
  const now = ctx.currentTime, g = gain.gain;
  g.cancelScheduledValues(now);
  g.setValueAtTime(g.value, now);
  g.linearRampToValueAtTime(on ? amp : 0, now + FADE);
}
