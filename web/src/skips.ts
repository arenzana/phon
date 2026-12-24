// SPDX-License-Identifier: AGPL-3.0-or-later
// The skip planner: what playback jumps over, in original-file seconds.
//
// Two things are skipped: chapters marked to skip (ads, sponsor reads,
// anything unticked) and, with Skip silences on, the server's silence map
// (AudioStatus.silences: each span is exactly what to skip, already shrunk by
// the kept edges). Both become one sorted list of spans, merged where they
// touch, so a silence next to a skipped ad costs one jump, not two. The
// player only ever moves currentTime: speed is untouched, and positions stay
// in original time.

export type Span = [number, number];

/** Spans closer than this merge: the gap is the kept edge of a silence (0.25 s) or less. */
export const MERGE_GAP = 0.3;
/** A jump fires this much before a span starts (the chapter skips' old tolerance; a silence span starts in silence anyway). */
export const LEAD = 0.05;

/** Skip silences' rule (server render.SilenceMap, version 2; the native app uses the same numbers):
 * only pauses of at least SILENCE_MIN are shortened, each to SILENCE_KEEP (half at each edge). */
export const SILENCE_MAP_V = 2;
export const SILENCE_MIN = 0.8;
export const SILENCE_KEEP = 0.5;
/** What version 1 maps kept at each edge (0.30 s per silence); used to turn them back into whole silences. */
const V1_EDGE = 0.15;

const ms = (v: number) => Math.round(v * 1000) / 1000;

/** Whole silences to the spans skipped: touching or overlapping silences merged, those of at least
 * SILENCE_MIN shrunk by SILENCE_KEEP/2 at each edge, rounded to the millisecond. */
export function gentleSpans(whole: Span[]): Span[] {
  const sorted = whole.filter(([a, b]) => b > a).map(([a, b]): Span => [Math.max(0, a), b]).sort((x, y) => x[0] - y[0] || x[1] - y[1]);
  const merged: Span[] = [];
  for (const [a, b] of sorted) {
    const last = merged[merged.length - 1];
    if (last && a <= last[1]) last[1] = Math.max(last[1], b);
    else merged.push([a, b]);
  }
  const edge = SILENCE_KEEP / 2, out: Span[] = [];
  for (const [a, b] of merged) {
    if (b - a < SILENCE_MIN - 1e-9) continue;
    const s = ms(a + edge), e = ms(b - edge);
    if (e > s) out.push([s, e]);
  }
  return out;
}

/** The silence map, when it is one this client understands. Version 2 is used as it is; a version 1
 * map (cached by a download before 0.1.11) is widened back to whole silences and rebuilt with the
 * gentler rule, so offline playback skips the same places. */
export function silenceMap(st: { silences?: unknown; silences_v?: number } | null | undefined): Span[] {
  if (!st || (st.silences_v !== 1 && st.silences_v !== SILENCE_MAP_V) || !Array.isArray(st.silences)) return [];
  const out: Span[] = [];
  for (const s of st.silences) {
    if (!Array.isArray(s) || s.length < 2) continue;
    const a = Number(s[0]), b = Number(s[1]);
    if (Number.isFinite(a) && Number.isFinite(b) && b > a) out.push([a, b]);
  }
  return st.silences_v === 1 ? gentleSpans(out.map(([a, b]): Span => [a - V1_EDGE, b + V1_EDGE])) : out;
}

/** Chapter skips and silences (when skipping them) as one sorted, merged list. */
export function plan(chapters: { start: number; end: number }[], silences: Span[]): Span[] {
  const all: Span[] = [...chapters.filter((c) => c.end > c.start).map((c): Span => [c.start, c.end]), ...silences.filter(([a, b]) => b > a)];
  all.sort((x, y) => x[0] - y[0]);
  const out: Span[] = [];
  for (const [a, b] of all) {
    const last = out[out.length - 1];
    if (last && a - last[1] <= MERGE_GAP) last[1] = Math.max(last[1], b);
    else out.push([a, b]);
  }
  return out;
}

/** Where playback at t should be: past the span it is in (or about to enter), else t. */
export function skipTarget(t: number, spans: Span[], lead = LEAD): number {
  for (const [a, b] of spans) {
    if (a - lead > t) break;
    if (t < b) return b;
  }
  return t;
}

/** The next span that starts after t, for the look-ahead; null when none is left. */
export function nextSpan(t: number, spans: Span[]): Span | null {
  for (const s of spans) if (s[1] > t) return s;
  return null;
}

/** Seconds of the spans still ahead of pos (the part of one pos is inside counts from pos). */
export function skippedAhead(pos: number, spans: Span[]): number {
  let n = 0;
  for (const [a, b] of spans) if (b > pos) n += b - Math.max(a, pos);
  return n;
}

/** Listening time left from pos, without the skipped spans, at speed r. */
export function timeLeft(length: number, pos: number, spans: Span[], r = 1): number {
  const left = Math.max(0, length - pos) - skippedAhead(pos, spans.map(([a, b]): Span => [a, Math.min(b, length)]).filter(([a, b]) => b > a));
  return Math.max(0, left) / (r || 1);
}
