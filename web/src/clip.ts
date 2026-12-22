// SPDX-License-Identifier: AGPL-3.0-or-later
// Clip sharing, the time math (design canvas ClipEditor):
// 30 s starting 4 s before the press, 5 s to 1:30, ±5 s nudges, handles that
// snap to transcript sentences when there is a transcript. Pure functions,
// times in source seconds (the original's timeline, as position() and
// transcripts).

import { secs } from './i18n/fmt';

export const MIN = 5, MAX = 90, LENGTH = 30, LEAD = 4, NUDGE = 5;
/** How far a default edge may move to reach a sentence boundary. */
const DEFAULT_START_REACH = 8, DEFAULT_END_REACH = 6;
/** How close a dragged handle must be to a boundary to snap to it. */
export const SNAP = 1.5;

export interface Clip { start: number; end: number }
export interface Word { word: string; start: number; end: number }
export interface Segment { start: number; end: number; text: string; speaker?: string; speaker_id?: string; words?: Word[] }
export interface Sentence { start: number; end: number; text: string; speaker: string }

const round = (t: number) => Math.round(t * 10) / 10;
const TERMINAL = /[.?!…]["'”’)\]]*$/;

/** Sentences from a transcript: from word timings when there are words (a
 *  break after a word ending in . ? ! …), else from the segments' text, split
 *  at the same marks with times shared out by length. A change of speaker
 *  also ends a sentence. */
export function sentences(segs: Segment[]): Sentence[] {
  const out: Sentence[] = [];
  let cur: Sentence | null = null;
  const push = (start: number, end: number, text: string, speaker: string, terminal: boolean) => {
    text = text.trim();
    if (!text) return;
    if (cur && cur.speaker !== speaker) { out.push(cur); cur = null; }
    if (!cur) cur = { start, end, text, speaker };
    else { cur.end = end; cur.text += ' ' + text; }
    if (terminal) { out.push(cur); cur = null; }
  };
  for (const s of segs) {
    const who = s.speaker ?? '';
    if (s.words?.length) {
      for (const w of s.words) push(w.start, w.end, w.word, who, TERMINAL.test(w.word.trim()));
      continue;
    }
    const text = (s.text ?? '').trim();
    if (!text) continue;
    // Pieces ending at a sentence mark; the last piece may run on into the next segment.
    const pieces = text.match(/[^.?!…]+(?:[.?!…]+["'”’)\]]*|$)/g)?.map((p) => p.trim()).filter(Boolean) ?? [text];
    const total = pieces.reduce((n, p) => n + p.length, 0) || 1;
    let t = s.start;
    for (const p of pieces) {
      const d = (s.end - s.start) * (p.length / total);
      push(t, t + d, p, who, TERMINAL.test(p));
      t += d;
    }
  }
  if (cur) out.push(cur);
  return out;
}

const clampLen = (c: Clip, duration: number): Clip => {
  let { start, end } = c;
  start = Math.max(0, start);
  end = Math.min(duration, end);
  if (end - start > MAX) end = start + MAX;
  if (end - start < MIN) {
    end = Math.min(duration, start + MIN);
    start = Math.max(0, end - MIN);
  }
  return { start: round(start), end: round(end) };
};

const valid = (start: number, end: number, duration: number) =>
  start >= 0 && end <= duration + 0.01 && end - start >= MIN - 0.01 && end - start <= MAX + 0.01;

/** The clip a press at `at` starts with: 30 s from 4 s before, the start on
 *  the start of the sentence being spoken then and the end on a sentence end
 *  near 30 s later, when those are close enough and keep 5 s to 1:30. */
export function defaultClip(at: number, duration: number, sents: Sentence[] = []): Clip {
  if (duration <= MIN) return { start: 0, end: round(Math.max(0, duration)) };
  // Near the end the clip keeps its 30 s by starting earlier.
  let start = Math.min(Math.max(0, at - LEAD), Math.max(0, duration - LENGTH));
  const spoken = [...sents].reverse().find((s) => s.start <= start + 0.01);
  if (spoken && start - spoken.start <= DEFAULT_START_REACH) start = spoken.start;
  let end = Math.min(duration, start + LENGTH);
  let best: number | null = null;
  for (const s of sents) {
    if (Math.abs(s.end - end) > DEFAULT_END_REACH || !valid(start, s.end, duration)) continue;
    if (best === null || Math.abs(s.end - end) < Math.abs(best - end)) best = s.end;
  }
  if (best !== null) end = best;
  return clampLen({ start, end }, duration);
}

export type Edge = 'start' | 'end';

/** Whether a ±5 s nudge of an edge stays within 5 s to 1:30 and the episode. */
export function canNudge(c: Clip, edge: Edge, delta: number, duration: number): boolean {
  const start = edge === 'start' ? c.start + delta : c.start, end = edge === 'end' ? c.end + delta : c.end;
  const len = end - start;
  if (len < MIN - 0.01 || len > MAX + 0.01) return false;
  if (edge === 'start' ? (delta < 0 ? c.start <= 0 : false) : (delta > 0 ? c.end >= duration : false)) return false;
  return true;
}

/** Moves an edge by delta (±5 s); stops at the episode's ends. Unchanged when it would break 5 s to 1:30. */
export function nudge(c: Clip, edge: Edge, delta: number, duration: number): Clip {
  if (!canNudge(c, edge, delta, duration)) return c;
  if (edge === 'start') return { start: round(Math.max(0, c.start + delta)), end: c.end };
  return { start: c.start, end: round(Math.min(duration, c.end + delta)) };
}

/** A handle dragged to t: kept within 5 s to 1:30 and the episode, then onto
 *  the nearest sentence start (start handle) or end (end handle) within 1.5 s. */
export function dragTo(c: Clip, edge: Edge, t: number, duration: number, sents: Sentence[] = []): Clip {
  let v = t;
  if (edge === 'start') v = Math.min(Math.max(v, 0, c.end - MAX), c.end - MIN);
  else v = Math.max(Math.min(v, duration, c.start + MAX), c.start + MIN);
  let best: number | null = null;
  for (const s of sents) {
    const b = edge === 'start' ? s.start : s.end;
    if (Math.abs(b - v) > SNAP) continue;
    if (!(edge === 'start' ? valid(b, c.end, duration) : valid(c.start, b, duration))) continue;
    if (best === null || Math.abs(b - v) < Math.abs(best - v)) best = b;
  }
  if (best !== null) v = best;
  return edge === 'start' ? { start: round(v), end: c.end } : { start: c.start, end: round(v) };
}

/** The sentences the clip's text shows (as the design: starting at most 3 s before it, before its end). */
export const inClip = (c: Clip, sents: Sentence[]) => sents.filter((s) => s.start >= c.start - 3 && s.start < c.end);

/** m:ss with total minutes (62:03), as the file name and the editor's labels. */
export function mmss(t: number): string {
  const s = Math.max(0, Math.round(t));
  return Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0');
}
/** A length: "30s" under a minute (the duration style), else m:ss. */
export const lengthLabel = (t: number) => (Math.round(t) < 60 ? secs(Math.round(t)) : mmss(t));
/** "<Episode title>, <mm:ss>": the shared file's name, without the extension. */
export const clipName = (title: string, start: number) => `${title}, ${mmss(start)}`;

/** The zoomed window the editor shows around a clip (as the design: 1.7× the clip, 150 s at least). */
export function zoom(c: Clip, duration: number): { from: number; to: number } {
  const win = Math.max(150, (c.end - c.start) * 1.7), mid = (c.start + c.end) / 2;
  let from = mid - win / 2, to = mid + win / 2;
  if (duration > 0 && win < duration) {
    if (from < 0) { to -= from; from = 0; }
    if (to > duration) { from -= to - duration; to = duration; }
  }
  return { from, to };
}

/** The estimated render progress (0..95) after `elapsed` seconds: the server sends none. */
export function estimate(elapsed: number, len: number, audioOnly: boolean): number {
  const expected = audioOnly ? 1 + 0.1 * len : 2 + 0.4 * len;
  return Math.min(95, 95 * (1 - Math.exp((-2.2 * elapsed) / expected)));
}
