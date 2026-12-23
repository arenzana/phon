// SPDX-License-Identifier: AGPL-3.0-or-later
import type { Chapter } from '../../api';

/** One piece of the progress bar, in source seconds. */
export interface Segment { start: number; end: number; skip: boolean; chapter: Chapter | null }

/** One segment per chapter (each runs to the next chapter's start); one segment without chapters. */
export function segments(chapters: Chapter[], length: number): Segment[] {
  const cs = [...chapters].sort((a, b) => a.start - b.start);
  const total = Math.max(length, ...cs.map((c) => Math.max(c.start, c.end)), 0);
  if (!cs.length || total <= 0) return [{ start: 0, end: total, skip: false, chapter: null }];
  const out: Segment[] = [];
  if (cs[0].start > 1) out.push({ start: 0, end: cs[0].start, skip: false, chapter: null });
  cs.forEach((c, i) => {
    const end = i + 1 < cs.length ? cs[i + 1].start : total;
    if (end > c.start) out.push({ start: c.start, end, skip: c.skip, chapter: c });
  });
  return out.length ? out : [{ start: 0, end: total, skip: false, chapter: null }];
}

/** The gap from the bottom of the timeline's wave graphic to the bottom safe
 *  area (the home indicator; the screen edge where there is none), in CSS px.
 *  Same value as the native app's Phone.waveToSafeArea. */
export const WAVE_TO_SAFE_AREA = 24;
/** On a short screen, when a two-line title or a status line would otherwise
 *  reach the controls, the gap shrinks just enough, down to this floor; the
 *  artwork and title never move (Isma, option B). Same rule as native. */
export const WAVE_TO_SAFE_AREA_MIN = 4;
/** The wave is a 44 px band centred on the 7.2 px bar. */
const WAVE = 44, BAR = 7.2, HALF = (WAVE - BAR) / 2;

/** The phone timeline at the bottom of the player (thumb reach), in CSS px at
 *  the default interface size, as the native app. The hit area runs from
 *  `above` over the bar to `below` under it (25.2 px) and `side` past either
 *  end; the bar's bottom edge sits `clear` above the bottom safe area, which
 *  puts the wave's bottom WAVE_TO_SAFE_AREA above it, so the hit area never
 *  reaches the home-indicator swipe. */
export const PHONE_TIMELINE = { bar: BAR, above: 14, below: 4, side: 14, clear: WAVE_TO_SAFE_AREA + HALF } as const;

/** The chapter row's arrows get 44 px taps in a 32 px row: 6 px reach past
 *  its bottom edge. */
export const ARROW_REACH = (44 - 32) / 2;
/** From the chapter row's bottom edge to the bar: the arrows' reach plus the
 *  timeline's upward hit area, so the two meet without overlapping (was 6).
 *  That leaves the wave's top 20 - 18.4 = 1.6 px under the row's edge and about
 *  12 px under the text and arrows (their ink ends ~10.5 px above the edge):
 *  Isma's ~10 px clear gap. Same value as native. */
export const CHAPTER_TO_BAR = ARROW_REACH + PHONE_TIMELINE.above;
/** How much of CHAPTER_TO_BAR is new in this layout (3.3 had 6). */
export const CHAPTER_EXTRA = CHAPTER_TO_BAR - 6;

/** The phone controls' height above the bottom safe area (--p-ctl): 6 + 79.35
 *  (buttons) + 20 + 32 (compact chapter row) + CHAPTER_TO_BAR + the bar + `clear`. */
export const PHONE_CONTROLS = 6 + 79.35 + 20 + 32 + CHAPTER_TO_BAR + BAR + PHONE_TIMELINE.clear;
/** The same for a given wave gap and chapter extra (see bottomLayout). */
export const controlsFor = (gap: number, extra = CHAPTER_EXTRA) => PHONE_CONTROLS - WAVE_TO_SAFE_AREA + gap - CHAPTER_EXTRA + extra;
/** The bar's clearance above the safe area for a given wave gap. */
export const clearFor = (gap: number) => gap + HALF;

/** A pointer-down at `y` starts a scrub only on the bar or in its hit area
 *  (`above` over its top edge to `below` under its bottom edge). A drag that
 *  starts lower, such as the swipe up from the home indicator, is left alone. */
export function startsScrub(y: number, top: number, bottom: number, above: number, below: number): boolean {
  return y >= top - above && y <= bottom + below;
}

/** Where time `t` sits on the bar, 0…1 of `width`, through the segments as
 *  they are laid out (`boxes`: each segment's left edge and width, relative to
 *  the bar; gaps between chapters are fixed width). The waveform's playhead
 *  uses it so it meets the fill on episodes with many short chapters. Without
 *  boxes (not laid out yet): linear in time. */
export function headFraction(t: number, segs: Segment[], boxes: { left: number; width: number }[], width: number): number {
  const total = segs.length ? segs[segs.length - 1].end : 0;
  if (width <= 0 || boxes.length !== segs.length || !segs.length) return total > 0 ? Math.max(0, Math.min(1, t / total)) : 0;
  for (let i = 0; i < segs.length; i++) {
    const s = segs[i], b = boxes[i];
    if (t < s.start) return b.left / width; // in a gap before this segment
    if (t <= s.end) return (b.left + ((t - s.start) / Math.max(1e-9, s.end - s.start)) * b.width) / width;
  }
  const l = boxes[boxes.length - 1];
  return Math.min(1, (l.left + l.width) / width);
}

/** Chapter length as the list shows it: to its end, or to the next chapter. */
export function chapterLength(chapters: Chapter[], i: number, length: number): number {
  const c = chapters[i];
  const end = c.end > c.start ? c.end : i + 1 < chapters.length ? chapters[i + 1].start : length;
  return Math.max(0, end - c.start);
}

/** The bottom of the artwork's box above the safe area: where layout 3.3 put it
 *  (its controls height). The artwork, title and share row stay exactly in 3.3's
 *  place; the larger bottom gap comes out of the space between the title row
 *  and the controls (Isma, 2026-12-23). */
export const PHONE_ART_FLOOR = 172.55;

/** 3.3's wave gap (its bar sat 22 px up): 3.6. */
const GAP_WAS = 22 - HALF;

/** The bottom spacing that keeps the title row clear of the controls. `room` is
 *  the space between the bottom of the title row (status line included) and
 *  the artwork box's 3.3 floor, where 3.3's controls began. The controls rise
 *  by (gap - 3.6) + extra, which may not exceed `room`. With room to spare:
 *  gap 24 and the full chapter extra. Short of it, the wave gap gives way
 *  first (down to 4), then the chapter spacing. The art and title never move. */
export function bottomLayout(room: number): { gap: number; extra: number } {
  const r = Math.max(0, room);
  const gap = Math.min(WAVE_TO_SAFE_AREA, Math.max(WAVE_TO_SAFE_AREA_MIN, GAP_WAS + r - CHAPTER_EXTRA));
  const extra = Math.max(0, Math.min(CHAPTER_EXTRA, r - (gap - GAP_WAS)));
  return { gap, extra };
}
